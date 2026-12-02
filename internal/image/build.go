package image

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/desktop"
	"github.com/vipulgupta2048/microwave/internal/guest"
	"github.com/vipulgupta2048/microwave/internal/qemu"
	"github.com/vipulgupta2048/microwave/internal/qmp"
	"github.com/vipulgupta2048/microwave/internal/sshx"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

const (
	// The Windows ISO's EFI loader waits for "Press any key to boot from CD".
	bootKeyDuration = 30 * time.Second
	frameInterval   = 60 * time.Second
)

// killOnExit builds a context that is cancelled by SIGINT, SIGTERM or SIGHUP.
// Together with foregroundVM (killed by its context and by a defer, which also
// runs on panic) QEMU never outlives a build that returns or is interrupted.
func killOnExit(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
}

// foregroundVM is a QEMU process the build owns for its whole run.
type foregroundVM struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

// startForeground launches QEMU with its output in a log file. The process
// is bound to ctx: cancelling ctx kills it.
func startForeground(ctx context.Context, args []string) (*foregroundVM, error) {
	paths := config.Paths()
	if err := os.MkdirAll(paths.Run, 0o700); err != nil {
		return nil, fmt.Errorf("create run dir: %w", err)
	}
	if err := os.MkdirAll(paths.Logs, 0o755); err != nil {
		return nil, fmt.Errorf("create logs dir: %w", err)
	}
	logFile, err := os.Create(filepath.Join(paths.Logs, "qemu-build.log"))
	if err != nil {
		return nil, fmt.Errorf("create qemu log: %w", err)
	}
	cmd := exec.CommandContext(ctx, qemu.Binary, args...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start %s: %w", qemu.Binary, err)
	}
	machine := &foregroundVM{cmd: cmd, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		logFile.Close()
		close(machine.exited)
	}()
	return machine, nil
}

func (m *foregroundVM) alive() bool {
	select {
	case <-m.exited:
		return false
	default:
		return true
	}
}

// kill stops QEMU hard and waits for it; safe to call repeatedly.
func (m *foregroundVM) kill() {
	if m.alive() {
		_ = m.cmd.Process.Kill()
	}
	select {
	case <-m.exited:
	case <-time.After(10 * time.Second):
	}
}

// waitExit reports whether QEMU exited within d.
func (m *foregroundVM) waitExit(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-m.exited:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

// qmpDo sends one command over its own short connection: QMP takes one
// client at a time, so the build never holds a connection and a screendump
// (from `screenshot`, or the build's own) can attach while it runs.
func qmpDo(ctx context.Context, command string, args any) error {
	_, err := qmp.Once(ctx, config.Paths().QMPSocket, command, args)
	return err
}

// probeQMP waits for the socket, then drops the connection again.
func probeQMP(ctx context.Context) error {
	client, err := qmp.Dial(ctx, config.Paths().QMPSocket, 15*time.Second)
	if err != nil {
		return fmt.Errorf("connect to qmp: %w", err)
	}
	return client.Close()
}

// pressKeysDuringBoot hits "any key" for the CD prompt. Arrow keys count as
// "any key" there but are harmless once Setup's UI is up (Enter would press
// its Cancel button).
func pressKeysDuringBoot(ctx context.Context, duration time.Duration) error {
	deadline := time.Now().Add(duration)
	for time.Now().Before(deadline) {
		_ = qmpDo(ctx, "send-key", map[string]any{"keys": []map[string]string{{"type": "qcode", "data": "up"}}})
		if err := sleep(ctx, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func screendump(ctx context.Context, name string) string {
	target := filepath.Join(config.Paths().Logs, name+".png")
	_ = os.MkdirAll(filepath.Dir(target), 0o755)
	_ = qmpDo(ctx, "screendump", map[string]any{"filename": target, "format": "png"})
	return target
}

// streamFrames dumps the screen every minute until ctx is done. It is how a
// long unattended install stays watchable.
func streamFrames(ctx context.Context, step string, p Progress) {
	started := time.Now()
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			frame := screendump(ctx, "build-progress")
			p.emit(Event{
				Step:   step,
				Detail: fmt.Sprintf("installing... %d min", int(time.Since(started).Minutes())),
				Frame:  frame,
			})
		}
	}
}

func runTool(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func randomString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// writeSecrets stores the autologon password at 0600. It only feeds AutoLogon;
// sshd is key-only.
func writeSecrets(password string) error {
	paths := config.Paths()
	if err := os.MkdirAll(paths.Keys, 0o700); err != nil {
		return fmt.Errorf("create keys dir: %w", err)
	}
	data, err := json.Marshal(map[string]string{"autologonPassword": password})
	if err != nil {
		return fmt.Errorf("encode secrets: %w", err)
	}
	if err := os.WriteFile(paths.Secrets, data, 0o600); err != nil {
		return fmt.Errorf("write secrets: %w", err)
	}
	return os.Chmod(paths.Secrets, 0o600)
}

// prepareHost is the shared preflight: no stale QEMU, memory headroom, free
// SSH port, and a QMP socket path nobody listens on.
func prepareHost(ctx context.Context, memMB int) error {
	vmConfig := config.VM()
	if _, err := vm.CleanupStale(ctx); err != nil {
		return fmt.Errorf("clean up stale guest: %w", err)
	}
	if err := config.AssertHostMemory(memMB); err != nil {
		return err
	}
	if err := config.AssertPortFree(vmConfig.SSHPort); err != nil {
		return err
	}
	_ = os.Remove(config.Paths().QMPSocket)
	return nil
}

// InstallBase runs the unattended Windows install into base.qcow2 (20-40
// min). It installs into .partial files; the existing base is replaced only
// once the new one is complete, so an interrupted install never destroys it.
func InstallBase(ctx context.Context, isoPath string, p Progress) (err error) {
	ctx, stop := killOnExit(ctx)
	defer stop()
	ctx, unguard := guardDisk(ctx)
	defer unguard()
	defer func() { err = diskCause(ctx, err) }()
	paths := config.Paths()
	vmConfig := config.VM()
	if err := prepareHost(ctx, vmConfig.BuildMemMB); err != nil {
		return err
	}
	if err := config.EnsureHome(); err != nil {
		return err
	}
	if err := os.MkdirAll(paths.Image, 0o755); err != nil {
		return fmt.Errorf("create image dir: %w", err)
	}
	password, err := randomString(18)
	if err != nil {
		return err
	}
	if err := writeSecrets(password); err != nil {
		return err
	}
	p.emit(Event{Step: "provision", Detail: "building the provisioning ISO"})
	provISO, err := buildProvisioningISO(ctx, password)
	if err != nil {
		return err
	}
	defer os.Remove(provISO)

	disk := paths.BaseDisk + ".partial"
	vars := paths.BaseVars + ".partial"
	_ = os.Remove(disk)
	_ = os.Remove(vars)
	if err := runTool(ctx, "qemu-img", "create", "-q", "-f", "qcow2", disk, fmt.Sprintf("%dG", vmConfig.DiskGB)); err != nil {
		return err
	}
	if err := copyFile(config.FirmwareVarsTemplate(), vars); err != nil {
		return err
	}
	if err := os.Chmod(vars, 0o600); err != nil {
		return fmt.Errorf("chmod vars: %w", err)
	}
	// A fresh guest has a fresh host key.
	_ = os.Remove(paths.KnownHosts)

	vnc := config.Env("BUILD_VNC") == "1"
	args, err := qemu.Args(qemu.Options{
		Mode:      qemu.ModeInstall,
		Disk:      disk,
		Vars:      vars,
		QMPSocket: paths.QMPSocket,
		SerialLog: paths.SerialLog,
		MemMB:     vmConfig.BuildMemMB,
		SSHPort:   vmConfig.SSHPort,
		ISOs:      []string{isoPath, provISO},
		VNC:       vnc,
	})
	if err != nil {
		return fmt.Errorf("build qemu args: %w", err)
	}
	machine, err := startForeground(ctx, args)
	if err != nil {
		return err
	}
	defer machine.kill()
	if err := probeQMP(ctx); err != nil {
		return err
	}
	if vnc {
		if err := announceVNC(ctx, p); err != nil {
			return err
		}
	}
	p.emit(Event{Step: "install", Detail: "booting installer"})
	if err := pressKeysDuringBoot(ctx, bootKeyDuration); err != nil {
		return err
	}

	frameCtx, stopFrames := context.WithCancel(ctx)
	var frames sync.WaitGroup
	frames.Add(1)
	go func() {
		defer frames.Done()
		streamFrames(frameCtx, "install", p)
	}()
	waitErr := waitForInstall(ctx, machine, p)
	stopFrames()
	frames.Wait()
	if waitErr != nil {
		return waitErr
	}

	verified, err := sshx.PowerShellOK(ctx, verifyScript, sshx.Opts{Timeout: time.Minute})
	if err != nil {
		return fmt.Errorf("verify base image: %w", err)
	}
	p.emit(Event{Step: "install", Detail: verified})
	// Hand freed blocks back so the qcow2 stays small.
	sshx.PowerShell(ctx, "Optimize-Volume -DriveLetter C -ReTrim | Out-Null", sshx.Opts{Timeout: 10 * time.Minute})
	sshx.PowerShell(ctx, "Stop-Computer -Force", sshx.Opts{Timeout: 10 * time.Second})
	if !machine.waitExit(ctx, config.Scaled(3*time.Minute)) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("guest did not power off")
	}
	return publishBase(disk, vars, p)
}

// publishBase swaps the finished .partial files in and makes them read-only.
func publishBase(disk, vars string, p Progress) error {
	paths := config.Paths()
	for _, pair := range [][2]string{{disk, paths.BaseDisk}, {vars, paths.BaseVars}} {
		if err := replaceReadOnly(pair[0], pair[1]); err != nil {
			return err
		}
	}
	info, err := os.Stat(paths.BaseDisk)
	if err != nil {
		return fmt.Errorf("stat base disk: %w", err)
	}
	p.emit(Event{Step: "install", Detail: fmt.Sprintf("base image ready: %s (%d GiB on disk)", paths.BaseDisk, info.Size()>>30), Done: info.Size(), Total: info.Size()})
	return nil
}

func replaceReadOnly(partial, final string) error {
	if exists(final) {
		_ = os.Chmod(final, 0o600)
		if err := os.Remove(final); err != nil {
			return fmt.Errorf("remove old %s: %w", final, err)
		}
	}
	if err := os.Rename(partial, final); err != nil {
		return fmt.Errorf("rename %s: %w", partial, err)
	}
	return os.Chmod(final, 0o444)
}

// announceVNC protects the build VNC with a random password and reports it.
func announceVNC(ctx context.Context, p Progress) error {
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("random: %w", err)
	}
	password := hex.EncodeToString(raw) // VNC passwords are 8 characters at most
	if err := qmpDo(ctx, "change-vnc-password", map[string]any{"password": password}); err != nil {
		return fmt.Errorf("set vnc password: %w", err)
	}
	p.emit(Event{Step: "install", Detail: fmt.Sprintf("VNC on 127.0.0.1:%d password %s", 5900+config.VM().VNCDisplay, password)})
	return nil
}

// waitForInstall waits for SSH (the install takes up to 90 min) and then for
// setup.ps1 to finish.
//
// WaitReady scales its timeout by config.Scaled itself; scaling the value
// passed in as well would apply the factor twice.
func waitForInstall(ctx context.Context, machine *foregroundVM, p Progress) error {
	if _, err := sshx.WaitReady(ctx, 90*time.Minute, machine.alive, 5*time.Second); err != nil {
		return fmt.Errorf("wait for ssh: %w", err)
	}
	p.emit(Event{Step: "install", Detail: "ssh up; waiting for setup.ps1"})
	return waitForSetupDone(ctx, machine)
}

func waitForSetupDone(ctx context.Context, machine *foregroundVM) error {
	deadline := time.Now().Add(config.Scaled(time.Hour))
	for time.Now().Before(deadline) {
		result := sshx.PowerShell(ctx, `Test-Path 'C:\box\setup.done'`, sshx.Opts{Timeout: 15 * time.Second})
		if strings.Contains(result.Stdout, "True") {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !machine.alive() {
			return errors.New("VM exited during setup")
		}
		if err := sleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
	return errors.New("setup.ps1 did not finish")
}

// verifyScript fails the build when the base image misses a promise: key-only
// ssh, Git for Windows (Git Bash), PowerShell 7. Node.js is not part of it.
const verifyScript = `
$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')
$cfg = Get-Content C:\ProgramData\ssh\sshd_config -Raw
if ($cfg -notmatch '(?m)^PasswordAuthentication no') { throw 'password auth not disabled' }
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { throw 'git missing' }
if (-not (Test-Path 'C:\Program Files\Git\bin\bash.exe')) { throw 'git bash missing' }
"git $(git --version)"
"pwsh $(& 'C:\Program Files\PowerShell\7\pwsh.exe' -NoProfile -Command '$PSVersionTable.PSVersion.ToString()')"
"sshd $((Get-Service sshd).StartType)"
"build $([Environment]::OSVersion.Version) $env:PROCESSOR_ARCHITECTURE"
`

// BuildWarm boots the base image once, finishes the guest (WSL, quiet
// policies, desktop agent), lets it settle and saves the running state.
func BuildWarm(ctx context.Context, p Progress) (meta *vm.ImageMeta, err error) {
	ctx, stop := killOnExit(ctx)
	defer stop()
	ctx, unguard := guardDisk(ctx)
	defer unguard()
	defer func() { err = diskCause(ctx, err) }()
	paths := config.Paths()
	vmConfig := config.VM()
	if err := prepareHost(ctx, vmConfig.MemMB); err != nil {
		return nil, err
	}
	if err := resetWarmFiles(ctx); err != nil {
		return nil, err
	}
	args, err := qemu.Args(qemu.Options{
		Mode:      qemu.ModeBoot,
		Disk:      paths.WarmDisk,
		Vars:      paths.WarmVars,
		QMPSocket: paths.QMPSocket,
		SerialLog: paths.SerialLog,
		MemMB:     vmConfig.MemMB,
		SSHPort:   vmConfig.SSHPort,
	})
	if err != nil {
		return nil, fmt.Errorf("build qemu args: %w", err)
	}
	machine, err := startForeground(ctx, args)
	if err != nil {
		return nil, err
	}
	defer machine.kill()
	if err := probeQMP(ctx); err != nil {
		return nil, err
	}
	p.emit(Event{Step: "warm", Detail: "cold boot"})
	bootStart := time.Now()
	if _, err := sshx.WaitReady(ctx, 10*time.Minute, machine.alive, 500*time.Millisecond); err != nil {
		return nil, fmt.Errorf("wait for ssh after cold boot: %w", err)
	}
	coldBootMs := time.Since(bootStart).Milliseconds()
	p.emit(Event{Step: "warm", Detail: fmt.Sprintf("cold boot to SSH: %d ms", coldBootMs)})

	// WSL before quiet.ps1: enabling a Windows feature needs the servicing
	// stack that quiet.ps1 turns off (it hung with them disabled).
	if err := setupWSL(ctx, machine, p); err != nil {
		return nil, err
	}
	if err := finishGuest(ctx, p); err != nil {
		return nil, err
	}
	if err := waitForIdleGuest(ctx, p); err != nil {
		return nil, err
	}
	screendump(ctx, "warm-desktop")
	return saveState(ctx, machine, coldBootMs, p)
}

// resetWarmFiles drops the previous warm image and overlays a fresh disk
// and firmware vars on the read-only base.
func resetWarmFiles(ctx context.Context) error {
	paths := config.Paths()
	for _, file := range []string{paths.WarmDisk, paths.WarmVars, paths.WarmState} {
		if exists(file) {
			_ = os.Chmod(file, 0o600)
		}
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", file, err)
		}
	}
	if err := runTool(ctx, "qemu-img", "create", "-q", "-f", "qcow2", "-F", "qcow2", "-b", paths.BaseDisk, paths.WarmDisk); err != nil {
		return err
	}
	if err := copyFile(paths.BaseVars, paths.WarmVars); err != nil {
		return err
	}
	return os.Chmod(paths.WarmVars, 0o600)
}

var wslMSIResult = regexp.MustCompile(`msi=(0|3010)\b`)

// wslFiles are the downloads uploaded for the WSL step.
var wslFiles = []string{wslRootfs, wslMSI}

const (
	wslRootfs = "ubuntu-noble-wsl-arm64.rootfs.tar.gz"
	wslMSI    = "wsl.3.0.5.0.arm64.msi"
)

// setupWSL installs the WSL feature, the WSL package and an Ubuntu 24.04
// ARM64 rootfs (official Canonical) as WSL1. WSL1 because WSL2 needs nested
// virtualization, which HVF guests don't get.
func setupWSL(ctx context.Context, machine *foregroundVM, p Progress) error {
	feature, err := sshx.PowerShellOK(ctx,
		"$r = Enable-WindowsOptionalFeature -Online -FeatureName Microsoft-Windows-Subsystem-Linux -All -NoRestart; 'restart=' + $r.RestartNeeded",
		sshx.Opts{Timeout: 20 * time.Minute})
	if err != nil {
		return fmt.Errorf("enable wsl feature: %w", err)
	}
	p.emit(Event{Step: "wsl", Detail: "wsl feature: " + strings.TrimSpace(feature)})
	if strings.Contains(strings.ToLower(feature), "restart=true") {
		if err := rebootGuest(ctx, machine); err != nil {
			return err
		}
		p.emit(Event{Step: "wsl", Detail: "rebooted for WSL"})
	}
	if _, err := sshx.PowerShellOK(ctx, `New-Item -ItemType Directory -Force -Path 'C:\box\wsl' | Out-Null`, sshx.Opts{}); err != nil {
		return fmt.Errorf("create wsl dir: %w", err)
	}
	locals := make([]string, len(wslFiles))
	for i, name := range wslFiles {
		locals[i] = filepath.Join(config.Paths().Downloads, name)
	}
	p.emit(Event{Step: "wsl", Detail: "uploading rootfs and package"})
	if err := sshx.CopyTo(ctx, locals, "C:/box/wsl/", 15*time.Minute); err != nil {
		return fmt.Errorf("upload wsl files: %w", err)
	}
	msi, err := sshx.PowerShellOK(ctx,
		fmt.Sprintf(`$p = Start-Process msiexec.exe -ArgumentList '/i','C:\box\wsl\%s','/qn','/norestart' -Wait -PassThru; 'msi=' + $p.ExitCode`, wslMSI),
		sshx.Opts{Timeout: 10 * time.Minute})
	if err != nil {
		return fmt.Errorf("install wsl package: %w", err)
	}
	p.emit(Event{Step: "wsl", Detail: "wsl package: " + strings.TrimSpace(msi)})
	if !wslMSIResult.MatchString(msi) {
		return fmt.Errorf("WSL package install failed: %s", strings.TrimSpace(msi))
	}
	distro := config.WSLDistro
	imported, err := sshx.PowerShellOK(ctx, strings.Join([]string{
		fmt.Sprintf(`wsl.exe --import %s C:\box\wsl\%s C:\box\wsl\%s --version 1 2>&1 | Out-String`, distro, distro, wslRootfs),
		fmt.Sprintf(`wsl.exe --set-default %s 2>&1 | Out-Null`, distro),
		fmt.Sprintf(`wsl.exe -d %s -u root -- bash -lc 'echo wsl-ok $(uname -m)' 2>&1 | Out-String`, distro),
		`Remove-Item -Force 'C:\box\wsl\*.tar.*', 'C:\box\wsl\*.msi'`,
	}, "\n"), sshx.Opts{Timeout: 15 * time.Minute})
	if err != nil {
		return fmt.Errorf("import wsl distro: %w", err)
	}
	text := strings.ReplaceAll(imported, "\x00", "")
	if !strings.Contains(text, "wsl-ok") {
		return fmt.Errorf("WSL setup failed: %s", strings.TrimSpace(text))
	}
	p.emit(Event{Step: "wsl", Detail: "wsl ready: " + distro})
	return nil
}

// rebootGuest restarts Windows and waits for SSH again.
func rebootGuest(ctx context.Context, machine *foregroundVM) error {
	sshx.PowerShell(ctx, "Restart-Computer -Force", sshx.Opts{Timeout: 15 * time.Second})
	if err := sleep(ctx, config.Scaled(20*time.Second)); err != nil {
		return err
	}
	// The multiplexing master still points at the pre-reboot connection:
	// every call through it would hang until its timeout.
	sshx.StopMasters()
	if _, err := sshx.WaitReady(ctx, 10*time.Minute, machine.alive, 2*time.Second); err != nil {
		return fmt.Errorf("wait for ssh after reboot: %w", err)
	}
	return nil
}

// finishGuest ships the current desktop agent and the quiet policies, then
// warms every path a run touches.
func finishGuest(ctx context.Context, p Progress) error {
	agent, err := guest.Files.ReadFile("desktop-agent.ps1")
	if err != nil {
		return fmt.Errorf("read embedded desktop agent: %w", err)
	}
	// Ship the current desktop agent (quiet.ps1 restarts it), so agent changes
	// need only a warm rebuild, not a reinstall.
	if err := sshx.UploadText(ctx, brand.GuestDir+`\desktop-agent.ps1`, agent); err != nil {
		return fmt.Errorf("upload desktop agent: %w", err)
	}
	quiet, err := guest.Files.ReadFile("quiet.ps1")
	if err != nil {
		return fmt.Errorf("read embedded quiet.ps1: %w", err)
	}
	// Nothing may update, notify or steal focus during a run (guest/quiet.ps1).
	out, err := sshx.PowerShellOK(ctx, string(quiet), sshx.Opts{Timeout: 2 * time.Minute})
	if err != nil {
		return fmt.Errorf("run quiet.ps1: %w", err)
	}
	p.emit(Event{Step: "warm", Detail: strings.TrimSpace(out)})
	// The saved state must have the desktop agent running (windows, clipboard).
	if err := desktop.EnsureAgent(ctx); err != nil {
		return fmt.Errorf("ensure desktop agent: %w", err)
	}
	p.emit(Event{Step: "warm", Detail: "desktop agent running"})
	// Warm the paths every run touches, so the snapshot has them cached.
	sshx.PowerShell(ctx,
		`& 'C:\Program Files\PowerShell\7\pwsh.exe' -NoProfile -Command 0; git --version | Out-Null; wsl.exe -e true | Out-Null`,
		sshx.Opts{Timeout: 2 * time.Minute})
	return nil
}

// waitForIdleGuest waits until guest CPU stays under 10% for a few samples
// (max 3 min), so the snapshot is of an idle desktop after post-logon churn.
func waitForIdleGuest(ctx context.Context, p Progress) error {
	deadline := time.Now().Add(config.Scaled(3 * time.Minute))
	calm := 0
	for time.Now().Before(deadline) && calm < 3 {
		// Win32_Processor.LoadPercentage is empty on Windows ARM; the perf
		// counter works on both.
		result := sshx.PowerShell(ctx,
			`[int](Get-Counter '\Processor(_Total)\% Processor Time' -SampleInterval 2 -MaxSamples 1).CounterSamples[0].CookedValue`,
			sshx.Opts{Timeout: 20 * time.Second})
		load := strings.TrimSpace(result.Stdout)
		if isCalm(load) {
			calm++
		} else {
			calm = 0
		}
		p.emit(Event{Step: "warm", Detail: fmt.Sprintf("guest cpu %s%%", load)})
		if err := sleep(ctx, 3*time.Second); err != nil {
			return err
		}
	}
	return nil
}

// isCalm reports whether a CPU sample ("7") is a number under 10.
func isCalm(sample string) bool {
	var load int
	if _, err := fmt.Sscanf(sample, "%d", &load); err != nil {
		return false
	}
	return load < 10
}

// saveState stops the guest, migrates its RAM to warm.state, quits QEMU and
// writes image.json.
func saveState(ctx context.Context, machine *foregroundVM, coldBootMs int64, p Progress) (*vm.ImageMeta, error) {
	paths := config.Paths()
	vmConfig := config.VM()
	client, err := qmp.Dial(ctx, paths.QMPSocket, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to qmp for save: %w", err)
	}
	defer client.Close()
	p.emit(Event{Step: "save", Detail: "saving running state"})
	saveStart := time.Now()
	if _, err := client.Execute(ctx, "stop", nil); err != nil {
		return nil, fmt.Errorf("stop guest: %w", err)
	}
	if _, err := client.Execute(ctx, "migrate", map[string]any{"uri": "file:" + paths.WarmState}); err != nil {
		return nil, fmt.Errorf("start migration: %w", err)
	}
	if err := qmp.WaitForMigration(ctx, client, config.Scaled(5*time.Minute)); err != nil {
		return nil, fmt.Errorf("save state: %w", err)
	}
	_, _ = client.Execute(ctx, "quit", nil)
	if !machine.waitExit(ctx, config.Scaled(30*time.Second)) {
		machine.kill()
	}
	saveMs := time.Since(saveStart).Milliseconds()
	for _, file := range []string{paths.WarmDisk, paths.WarmVars, paths.WarmState} {
		if err := os.Chmod(file, 0o444); err != nil {
			return nil, fmt.Errorf("chmod %s: %w", file, err)
		}
	}
	state, err := os.Stat(paths.WarmState)
	if err != nil {
		return nil, fmt.Errorf("stat warm state: %w", err)
	}
	version, err := qemuVersionLine()
	if err != nil {
		return nil, err
	}
	meta := &vm.ImageMeta{
		MemMB:      vmConfig.MemMB,
		CPUs:       vmConfig.CPUs,
		QEMU:       version,
		ColdBootMs: coldBootMs,
		SaveMs:     saveMs,
		StateBytes: state.Size(),
		BuiltAt:    time.Now().UTC().Format(time.RFC3339),
		Version:    brand.Version,
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode image meta: %w", err)
	}
	if err := os.WriteFile(paths.ImageMeta, data, 0o644); err != nil {
		return nil, fmt.Errorf("write image meta: %w", err)
	}
	p.emit(Event{Step: "save", Detail: fmt.Sprintf("warm state saved: %d MB in %d ms", state.Size()>>20, saveMs), Done: state.Size(), Total: state.Size()})
	return meta, nil
}

func qemuVersionLine() (string, error) {
	out, err := exec.Command(qemu.Binary, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("%s --version: %w", qemu.Binary, err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return line, nil
}

// minBuildFreeBytes is the floor the build keeps free on the host volume.
// QEMU pauses a guest whose image write hits a full disk, and macOS itself
// degrades near zero, so the build stops early instead.
const minBuildFreeBytes = 4 << 30

// ErrDiskLow is the cause when the build stops to keep the host usable.
var ErrDiskLow = errors.New("the host disk is almost full")

// guardDisk cancels ctx with ErrDiskLow once free space on Home's volume
// drops under minBuildFreeBytes (checked every 10 s).
func guardDisk(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if free, err := freeBytes(config.Home()); err == nil && free < minBuildFreeBytes {
					cancel(fmt.Errorf("%w (%.1f GB left); stopped the build", ErrDiskLow, float64(free)/(1<<30)))
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// diskCause replaces a cancellation error with the disk guard's reason.
func diskCause(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, ErrDiskLow) {
		return cause
	}
	return err
}
