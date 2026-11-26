package vm

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/qemu"
	"github.com/vipulgupta2048/microwave/internal/qmp"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// ReadImageMeta reads image.json, written when the warm state was built.
func ReadImageMeta() (*ImageMeta, error) {
	path := config.Paths().ImageMeta
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var meta ImageMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &meta, nil
}

// requireWarmImage fails with the fix when setup has not been run.
func requireWarmImage() (*ImageMeta, error) {
	p := config.Paths()
	var missing []string
	for _, path := range []string{p.BaseDisk, p.WarmDisk, p.WarmVars, p.WarmState} {
		if _, err := os.Stat(path); err != nil {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no warm image (%s); run: %s setup", strings.Join(missing, ", "), brand.Name)
	}
	return ReadImageMeta()
}

// clockScript sets the guest clock from the host. The restored guest clock
// is frozen at the snapshot moment. It is a cmd line, not Set-Date: cmd
// starts in ~0.1 s where PowerShell takes ~1.7 s, and this runs on every
// up. The guest is en-US and its time zone is UTC (autounattend.xml), so
// `date MM-DD-YYYY` and `time HH:MM:SS.cc` take host UTC as is. sshd hands
// admins an elevated token, which both commands need.
func clockScript(now time.Time) string {
	utc := now.UTC()
	return fmt.Sprintf("date %s & time %s.%02d", utc.Format("01-02-2006"), utc.Format("15:04:05"), utc.Nanosecond()/10_000_000)
}

// newVNCPassword is 8 random base64url characters (VNC truncates longer
// passwords anyway).
func newVNCPassword() (string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("random vnc password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)[:8], nil
}

// qemuAlive is the liveness probe for the SSH wait.
func qemuAlive() bool {
	info := readPidFile()
	return info != nil && pidAlive(info.QEMUPid)
}

// Running reports whether the VM is up and ready: QEMU is alive and Up has
// written the ready file. A VM that is still restoring is not running yet.
// Up holds the VM mutex until then, so callers that check under the mutex
// (Ensure, up, vnc, reset) never mistake a half-started VM for a usable one.
func Running() bool {
	if !qemuAlive() {
		return false
	}
	_, err := os.Stat(config.Paths().ReadyFile)
	return err == nil
}

// stepTimer reports phases with cumulative elapsed time.
type stepTimer struct {
	start   time.Time
	onPhase func(Phase, time.Duration)
}

func (s stepTimer) ms() int64 { return time.Since(s.start).Milliseconds() }

func (s stepTimer) done(phase Phase) {
	if s.onPhase != nil {
		s.onPhase(phase, time.Since(s.start))
	}
}

// prepareRun creates the throwaway overlay and the per-run firmware vars.
func prepareRun(ctx context.Context, cold bool) (overlay, vars string, err error) {
	if err := config.EnsureHome(); err != nil {
		return "", "", err
	}
	p := config.Paths()
	if err := os.MkdirAll(p.Run, 0o700); err != nil {
		return "", "", fmt.Errorf("create %s: %w", p.Run, err)
	}
	if err := os.Chmod(p.Run, 0o700); err != nil {
		return "", "", fmt.Errorf("chmod %s: %w", p.Run, err)
	}
	if err := os.MkdirAll(p.Logs, 0o700); err != nil {
		return "", "", fmt.Errorf("create %s: %w", p.Logs, err)
	}
	overlay = filepath.Join(p.Run, "overlay.qcow2")
	vars = filepath.Join(p.Run, "vars.fd")
	backing, varsSource := p.WarmDisk, p.WarmVars
	if cold {
		backing, varsSource = p.BaseDisk, p.BaseVars
	}
	out, err := exec.CommandContext(ctx, "qemu-img", "create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", backing, overlay).CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("qemu-img create overlay: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := copyFile(varsSource, vars, 0o600); err != nil {
		return "", "", err
	}
	return overlay, vars, nil
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return fmt.Errorf("open %s: %w", from, err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("create %s: %w", to, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy %s: %w", from, err)
	}
	return out.Close()
}

// spawnSupervisor starts `<this binary> __supervise <plan>` detached in its
// own session with stdio on supervisor.log, so it outlives this process.
func spawnSupervisor(args []string, cleanup []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find own executable: %w", err)
	}
	plan, err := json.Marshal(supervisorPlan{Args: args, Cleanup: cleanup})
	if err != nil {
		return fmt.Errorf("encode supervisor plan: %w", err)
	}
	logFile, err := os.OpenFile(config.Paths().SupervisorLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open supervisor log: %w", err)
	}
	defer logFile.Close()
	cmd := exec.Command(exe, superviseCommand, string(plan))
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start supervisor: %w", err)
	}
	// Reap it if it exits while we are still alive (an MCP server is
	// long-lived); otherwise it would stay a zombie.
	go func() { _ = cmd.Wait() }()
	return nil
}

// setVNCPassword picks a password, sets it over QMP and stores it 0600.
// It never appears in argv.
func setVNCPassword(ctx context.Context, client *qmp.Client) (string, error) {
	password, err := newVNCPassword()
	if err != nil {
		return "", err
	}
	if _, err := client.Execute(ctx, "change-vnc-password", map[string]string{"password": password}); err != nil {
		return "", fmt.Errorf("set vnc password: %w", err)
	}
	path := config.Paths().VNCPassword
	if err := os.WriteFile(path, []byte(password), 0o600); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return password, nil
}

// Up starts the VM from the warm state (or cold-boots it) and returns once
// SSH works. On failure it tears down whatever it started.
func Up(ctx context.Context, o UpOptions) (ready Ready, err error) {
	timer := stepTimer{start: time.Now(), onPhase: o.OnPhase}
	meta, err := requireWarmImage()
	if err != nil {
		return Ready{}, err
	}
	if err := config.AssertHostMemory(meta.MemMB); err != nil {
		return Ready{}, err
	}
	cfg := config.VM()
	stale, err := CleanupStale(ctx)
	if err != nil {
		return Ready{}, err
	}
	if err := config.AssertPortFree(cfg.SSHPort); err != nil {
		return Ready{}, err
	}
	defer func() {
		if err != nil {
			_, _ = CleanupStale(context.WithoutCancel(ctx))
		}
	}()
	ready.StaleKilled = stale

	overlay, vars, err := prepareRun(ctx, o.Cold)
	if err != nil {
		return Ready{}, err
	}
	ready.PrepareMs = timer.ms()
	timer.done(PhasePrepare)

	mode := qemu.ModeRestore
	if o.Cold {
		mode = qemu.ModeBoot
	}
	p := config.Paths()
	args, err := qemu.Args(qemu.Options{
		Mode: mode, Disk: overlay, Vars: vars, QMPSocket: p.QMPSocket, SerialLog: p.SerialLog,
		MemMB: meta.MemMB, SSHPort: cfg.SSHPort, Incoming: p.WarmState, VNC: o.VNC, Offline: o.Offline,
	})
	if err != nil {
		return Ready{}, fmt.Errorf("build qemu args: %w", err)
	}
	if err := spawnSupervisor(args, []string{overlay, vars}); err != nil {
		return Ready{}, err
	}
	sshx.TouchActivity()

	if err := bringUp(ctx, o, meta, &ready, timer); err != nil {
		return Ready{}, fmt.Errorf("%w (see %s)", err, p.SupervisorLog)
	}
	if o.VNC {
		ready.VNCPort = 5900 + cfg.VNCDisplay
	}
	ready.SSHPort = cfg.SSHPort
	ready.TotalMs = timer.ms()
	timer.done(PhaseReady)
	if err := writeReadyFile(ready); err != nil {
		return Ready{}, err
	}
	return ready, nil
}

// bringUp runs the phases after the supervisor is spawned: QMP, VNC
// password, restore, SSH, clock.
func bringUp(ctx context.Context, o UpOptions, meta *ImageMeta, ready *Ready, timer stepTimer) error {
	client, err := qmp.Dial(ctx, config.Paths().QMPSocket, 15*time.Second)
	if err != nil {
		return fmt.Errorf("connect to qemu: %w", err)
	}
	defer client.Close()
	ready.QMPMs = timer.ms()
	if o.VNC {
		if ready.VNCPassword, err = setVNCPassword(ctx, client); err != nil {
			return err
		}
	}
	if !o.Cold {
		if err := qmp.WaitRunning(ctx, client, 30*time.Second); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}
	ready.RestoreMs = timer.ms()
	timer.done(PhaseRestore)

	// A cold boot needs minutes to reach sshd; a restore only seconds.
	sshWait := 60 * time.Second
	if o.Cold {
		sshWait = 300 * time.Second
	}
	if _, err := sshx.WaitReady(ctx, sshWait, qemuAlive, 100*time.Millisecond); err != nil {
		return fmt.Errorf("wait for ssh: %w", err)
	}
	ready.SSHReadyMs = timer.ms()
	ready.SSHMaster = sshx.StartMaster(ctx)
	timer.done(PhaseSSH)

	if !o.Cold {
		if brand.LegacyGuest {
			adoptCmdDefaultShell(ctx)
		}
		res := sshx.Run(ctx, clockScript(time.Now()), sshx.Opts{Timeout: 15 * time.Second})
		ready.ClockSynced = res.Code == 0
		timer.done(PhaseClock)
	}
	return nil
}

func writeReadyFile(ready Ready) error {
	data, err := json.MarshalIndent(ready, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ready: %w", err)
	}
	path := config.Paths().ReadyFile
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// Down stops the supervisor (which quits QEMU gracefully), then cleans up
// whatever is left. It does not check for other users: refusing is the
// CLI's job. Leftover lists QEMU pids that survived.
func Down(ctx context.Context) (DownResult, error) {
	start := time.Now()
	if info := readPidFile(); info != nil && pidAlive(info.SupervisorPid) && isSupervisorCommand(commandOf(info.SupervisorPid)) {
		_ = syscall.Kill(info.SupervisorPid, syscall.SIGTERM)
		waitGone(ctx, info.SupervisorPid, 10*time.Second, 25*time.Millisecond)
	}
	_, err := CleanupStale(ctx)
	_ = lock.SetKeep(false)
	return DownResult{TeardownMs: time.Since(start).Milliseconds(), Leftover: FindOurQEMUPids()}, err
}

// Status is the VM, lock and image state; it never fails (missing pieces
// are just empty).
func Status() StatusInfo {
	info := readPidFile()
	status := StatusInfo{Users: lock.List(), Keep: lock.Keep()}
	if info != nil && pidAlive(info.QEMUPid) {
		status.Running = true
		status.QEMUPid, status.SupervisorPid, status.StartedAt = info.QEMUPid, info.SupervisorPid, info.StartedAt
		status.Ready = readReadyFile()
	}
	for _, pid := range FindOurQEMUPids() {
		if pid != status.QEMUPid {
			status.StrayQEMU = append(status.StrayQEMU, pid)
		}
	}
	if meta, err := ReadImageMeta(); err == nil {
		status.Image = meta
	}
	return status
}

func readReadyFile() *Ready {
	data, err := os.ReadFile(config.Paths().ReadyFile)
	if err != nil {
		return nil
	}
	var ready Ready
	if json.Unmarshal(data, &ready) != nil {
		return nil
	}
	return &ready
}

// leaseWait is how long Ensure waits for a conflicting user.
const leaseWait = 20 * time.Minute

// Ensure takes a lease of mode m and starts the VM when it is not running
// (started is nil when it already was). The auto-started VM stays up until
// it is idle or `down` runs, so release only drops the lease: it never
// stops the VM. The start runs under the VM mutex and Running() means
// ready, so concurrent callers see either no VM or a finished one.
//
// Acquire asked for the keep marker before the VM existed; when the start
// fails, nothing is up to keep, so the marker is cleared again (otherwise
// the next `down` and status would report a VM that was never left up).
func Ensure(ctx context.Context, purpose string, m lock.Mode, o UpOptions) (release func() error, started *Ready, err error) {
	lease, err := lock.Acquire(ctx, lock.AcquireOpts{Purpose: purpose, Mode: m, Keep: true, Wait: leaseWait})
	if err != nil {
		return nil, nil, err
	}
	drop := func() error { return lease(nil) }
	err = lock.WithMutex(ctx, leaseWait, func() error {
		if Running() {
			return nil
		}
		ready, upErr := Up(ctx, o)
		if upErr != nil {
			return errors.Join(upErr, lock.SetKeep(false))
		}
		started = &ready
		return lock.SetKeep(true)
	})
	if err != nil {
		return nil, nil, errors.Join(err, drop())
	}
	return drop, started, nil
}

// adoptCmdDefaultShell switches a legacy dev image's sshd DefaultShell to
// cmd (new images are built that way) and restarts the shared connection,
// which keeps the shell it was opened with. TEMPORARY: see brand.LegacyGuest.
func adoptCmdDefaultShell(ctx context.Context) {
	sshx.PowerShell(ctx, `New-ItemProperty -Path 'HKLM:\SOFTWARE\OpenSSH' -Name DefaultShell -Value 'C:\Windows\System32\cmd.exe' -PropertyType String -Force | Out-Null`, sshx.Opts{Timeout: 20 * time.Second})
	sshx.StopMasters()
	sshx.StartMaster(ctx)
}
