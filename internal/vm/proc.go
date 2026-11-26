package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/qemu"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// superviseCommand is the hidden subcommand that runs the supervisor.
const superviseCommand = "__supervise"

// pidInfo is the pidfile the supervisor writes once QEMU is spawned.
type pidInfo struct {
	SupervisorPid int    `json:"supervisorPid"`
	QEMUPid       int    `json:"qemuPid"`
	StartedAt     int64  `json:"startedAt"`
	RunDir        string `json:"runDir"`
}

func pidAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func readPidFile() *pidInfo {
	data, err := os.ReadFile(config.Paths().PidFile)
	if err != nil {
		return nil
	}
	var info pidInfo
	if json.Unmarshal(data, &info) != nil {
		return nil
	}
	return &info
}

func commandOf(pid int) string {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// isSupervisorCommand tells our supervisor from a process that reused its
// pid.
func isSupervisorCommand(command string) bool {
	return strings.Contains(command, superviseCommand)
}

// parsePids reads one pid per line, skipping junk, `self` and pids <= 1.
func parsePids(output string, self int) []int {
	var pids []int
	for _, field := range strings.Fields(output) {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		pids = append(pids, pid)
	}
	return pids
}

// qemuPattern is the pgrep -f (extended regex) pattern for QEMU processes
// started from our Home. It is anchored on both sides: the command line
// must start with the qemu binary (so `tail -f qemu-system-aarch64.log
// <home>/...` or an editor with both words in its argv do not match), and
// Home must be followed by "/" (so /x/microwave does not match /x/microwave2).
func qemuPattern(home string) string {
	return "^([^ ]*/)?" + regexp.QuoteMeta(qemu.Binary) + " .*" + regexp.QuoteMeta(home+"/")
}

// isQEMUCommand reports whether ps's `comm` (the executable path) is the
// qemu binary: the second check behind the pattern, since pgrep -f only
// sees arguments.
func isQEMUCommand(comm string) bool {
	return filepath.Base(strings.TrimSpace(comm)) == qemu.Binary
}

func executableOf(pid int) string {
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// FindOurQEMUPids lists every qemu-system-aarch64 started from our Home,
// whoever owns it. Only processes whose executable really is the qemu
// binary count, because these pids get killed.
func FindOurQEMUPids() []int {
	out, err := exec.Command("pgrep", "-f", qemuPattern(config.Home())).Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, pid := range parsePids(string(out), os.Getpid()) {
		if isQEMUCommand(executableOf(pid)) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// killPid sends SIGTERM, escalates to SIGKILL after grace, and waits for
// the process to be gone (bounded: a zombie of someone else's must not hang
// us).
func killPid(ctx context.Context, pid int, grace time.Duration) {
	if !pidAlive(pid) {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if waitGone(ctx, pid, grace, 50*time.Millisecond) {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	waitGone(ctx, pid, 5*time.Second, 20*time.Millisecond)
}

func waitGone(ctx context.Context, pid int, limit, poll time.Duration) bool {
	deadline := time.Now().Add(limit)
	for pidAlive(pid) {
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(poll)
	}
	return true
}

// CleanupStale tears down a VM left by a crash: the supervisor first
// (identified by "__supervise" in its command line, so a recycled pid is
// never killed), then any stray QEMU of ours. It returns the pids killed
// and removes the run dir.
func CleanupStale(ctx context.Context) ([]int, error) {
	var killed []int
	info := readPidFile()
	if info != nil && pidAlive(info.SupervisorPid) && isSupervisorCommand(commandOf(info.SupervisorPid)) {
		killPid(ctx, info.SupervisorPid, 8*time.Second)
		killed = append(killed, info.SupervisorPid)
	}
	for _, pid := range FindOurQEMUPids() {
		killPid(ctx, pid, 2*time.Second)
		killed = append(killed, pid)
	}
	// A stale mux master hangs every call after the guest is gone.
	sshx.StopMasters()
	run := config.Paths().Run
	if err := os.RemoveAll(run); err != nil {
		return killed, fmt.Errorf("remove %s: %w", run, err)
	}
	return killed, nil
}
