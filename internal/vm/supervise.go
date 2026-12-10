package vm

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/qemu"
	"github.com/vipulgupta2048/microwave/internal/qmp"
	"github.com/vipulgupta2048/microwave/internal/share"
)

const (
	watchdogTick = 15 * time.Second
	// maxLifetime caps a VM nobody remembered to stop.
	maxLifetime = 4 * time.Hour
	// gracefulQuit is how long QEMU gets to exit after a QMP quit.
	gracefulQuit = 4 * time.Second
)

// supervisorPlan is the JSON argument of `__supervise`.
type supervisorPlan struct {
	Args    []string `json:"args"`
	Cleanup []string `json:"cleanup"`
	// Shares are served over WebDAV for as long as the supervisor lives.
	Shares []share.Spec `json:"shares,omitempty"`
}

// verdict is what the watchdog does on a tick.
type verdict struct {
	Stop   bool
	Touch  bool
	Reason string
}

// judge decides one watchdog tick. The lifetime cap wins; active (an SSH
// session beyond the long-lived mux master, or a live lease) counts as
// activity and refreshes the activity file; otherwise the VM stops once idle
// past idleLimit. A limit <= 0 disables the idle stop.
func judge(now, startedAt, lastActivity time.Time, idleLimit time.Duration, active bool) verdict {
	if now.Sub(startedAt) > maxLifetime {
		return verdict{Stop: true, Reason: "lifetime cap"}
	}
	if active {
		return verdict{Touch: true}
	}
	if idleLimit > 0 && now.Sub(lastActivity) > idleLimit {
		return verdict{Stop: true, Reason: fmt.Sprintf("idle for %s", idleLimit)}
	}
	return verdict{}
}

// establishedBeyondMaster reads `lsof ... -sTCP:ESTABLISHED` output. The
// header and the long-lived multiplexing master are not activity; any
// further connection (an interactive SSH session) is.
func establishedBeyondMaster(output string) bool {
	return len(strings.Split(strings.TrimSpace(output), "\n")) > 2
}

func hasOpenSSHConnection(qemuPid, sshPort int) bool {
	out, err := exec.Command("lsof", "-nP", "-a", "-p", strconv.Itoa(qemuPid),
		"-iTCP:"+strconv.Itoa(sshPort), "-sTCP:ESTABLISHED").Output()
	if err != nil {
		return false
	}
	return establishedBeyondMaster(string(out))
}

// hasActiveLease reports a live lease that is not just waiting its turn.
// Every mux call shares one TCP connection to the guest, so a long exec or
// an open shell is invisible to hasOpenSSHConnection: the lease is the
// only sign that someone is mid-call. Waiting leases are not use.
func hasActiveLease(holders []lock.Holder) bool {
	for _, holder := range holders {
		if !holder.Waiting {
			return true
		}
	}
	return false
}

func lastActivity(startedAt time.Time) time.Time {
	info, err := os.Stat(config.Paths().ActivityFile)
	if err != nil {
		return startedAt
	}
	return info.ModTime()
}

type supervisor struct {
	cmd       *exec.Cmd
	startedAt time.Time
	exited    chan struct{}
	stopOnce  sync.Once
}

func logf(format string, args ...any) {
	fmt.Printf("[%s] %s\n", time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf(format, args...))
}

// Supervise is the body of the hidden `__supervise` subcommand. It owns
// QEMU as its child, the pidfile and the idle watchdog, and tears
// everything down on SIGTERM/SIGINT/SIGHUP, idle timeout, lifetime cap or
// QEMU exit. It returns the process exit code.
//
// If the supervisor itself dies, QEMU must not outlive it. Linux has
// Pdeathsig; darwin doesn't, so: signals are caught, a deferred kill covers
// panics and early returns, and the goroutine waiting on QEMU is the only
// thing that ends the process. A SIGKILLed supervisor can't be caught at
// all: the next up/down/status finds the stray QEMU by command line.
//
// The signal handler is installed before QEMU starts and before the pidfile
// is written: a SIGTERM from `down` in that window would otherwise take the
// default action and kill the supervisor, leaving QEMU running.
func Supervise(planJSON string) int {
	var plan supervisorPlan
	if err := json.Unmarshal([]byte(planJSON), &plan); err != nil || len(plan.Args) == 0 {
		fmt.Fprintln(os.Stderr, "supervisor: missing qemu args")
		return 2
	}
	p := config.Paths()
	if err := os.MkdirAll(p.Run, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "supervisor: %v\n", err)
		return 2
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(signals)
	// The share server lives and dies with the supervisor, so `down`, the
	// idle stop and a QEMU exit all stop it too. It is up before QEMU, so
	// share.json exists by the time `up` can reach the guest.
	if len(plan.Shares) > 0 {
		server, err := serveShares(plan.Shares)
		if err != nil {
			fmt.Fprintf(os.Stderr, "supervisor: %v\n", err)
			return 2
		}
		defer server.Close()
	}
	cmd := exec.Command(qemu.Binary, plan.Args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "supervisor: start qemu: %v\n", err)
		return 2
	}
	s := &supervisor{cmd: cmd, startedAt: time.Now(), exited: make(chan struct{})}
	defer s.killQEMU()
	defer func() {
		if r := recover(); r != nil {
			logf("panic: %v", r)
			s.killQEMU()
		}
	}()

	if err := s.writePidFile(); err != nil {
		logf("%v", err)
		return 2
	}
	logf("qemu pid %d", cmd.Process.Pid)

	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(s.exited)
	}()
	go s.watchdog()
	for {
		select {
		case sig := <-signals:
			go s.stop(sig.String())
		case <-s.exited:
			logf("qemu exited: %v", waitErr)
			s.finish(plan.Cleanup)
			if waitErr != nil {
				return 1
			}
			return 0
		}
	}
}

func (s *supervisor) writePidFile() error {
	p := config.Paths()
	data, err := json.Marshal(pidInfo{
		SupervisorPid: os.Getpid(), QEMUPid: s.cmd.Process.Pid,
		StartedAt: s.startedAt.UnixMilli(), RunDir: p.Run,
	})
	if err != nil {
		return fmt.Errorf("encode pidfile: %w", err)
	}
	if err := os.WriteFile(p.PidFile, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", p.PidFile, err)
	}
	return nil
}

func (s *supervisor) qemuAlive() bool {
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

func (s *supervisor) killQEMU() {
	if s.qemuAlive() {
		_ = s.cmd.Process.Kill()
	}
}

// stop quits QEMU. Disks are throwaway overlays, so a QMP quit (not an ACPI
// shutdown) is the graceful path: it closes files cleanly and exits
// immediately. Runs once.
func (s *supervisor) stop(reason string) {
	s.stopOnce.Do(func() {
		logf("stopping: %s", reason)
		ctx, cancel := context.WithTimeout(context.Background(), gracefulQuit)
		defer cancel()
		_, _ = qmp.Once(ctx, config.Paths().QMPSocket, "quit", nil)
		select {
		case <-s.exited:
		case <-time.After(gracefulQuit):
			logf("graceful quit timed out; SIGKILL")
			s.killQEMU()
		}
	})
}

// watchdog stops the VM when it is idle past the limit or too old. A panic
// here would crash the whole process and orphan QEMU (darwin has no
// Pdeathsig), so it is recovered and QEMU is killed instead; the main loop
// then sees QEMU exit and cleans up.
func (s *supervisor) watchdog() {
	defer func() {
		if r := recover(); r != nil {
			logf("watchdog panic: %v", r)
			s.killQEMU()
		}
	}()
	cfg := config.VM()
	idleLimit := time.Duration(cfg.IdleMinutes) * time.Minute
	ticker := time.NewTicker(watchdogTick)
	defer ticker.Stop()
	for {
		select {
		case <-s.exited:
			return
		case <-ticker.C:
		}
		active := hasOpenSSHConnection(s.cmd.Process.Pid, cfg.SSHPort) || hasActiveLease(lock.List())
		v := judge(time.Now(), s.startedAt, lastActivity(s.startedAt), idleLimit, active)
		if v.Touch {
			_ = os.WriteFile(config.Paths().ActivityFile, []byte(strconv.FormatInt(time.Now().UnixMilli(), 10)), 0o600)
		}
		if v.Stop {
			s.stop(v.Reason)
			return
		}
	}
}

// finish removes the throwaway disks and every run-state file.
func (s *supervisor) finish(cleanup []string) {
	p := config.Paths()
	for _, path := range cleanup {
		_ = os.RemoveAll(path)
	}
	for _, path := range []string{p.ShareState, p.PidFile, p.ReadyFile, p.QMPSocket, p.ActivityFile, p.VNCPassword, p.KeepMarker} {
		_ = os.Remove(path)
	}
	logf("cleaned up")
}

// serveShares starts the WebDAV server and publishes its port and secret
// paths in run/share.json (0600) for `up` and `status`.
func serveShares(specs []share.Spec) (*share.Server, error) {
	server, err := share.New(specs)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(server.State())
	if err != nil {
		server.Close()
		return nil, fmt.Errorf("encode share state: %w", err)
	}
	path := config.Paths().ShareState
	if err := os.WriteFile(path, data, 0o600); err != nil {
		server.Close()
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	go func() {
		if err := server.Serve(); err != nil {
			logf("share server: %v", err)
		}
	}()
	logf("sharing %d folder(s) on 127.0.0.1:%d", len(specs), server.State().Port)
	return server, nil
}
