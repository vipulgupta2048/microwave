package sshx

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
)

// Opts tunes one ssh call.
type Opts struct {
	// Timeout defaults to 30s. The default and internal timeouts are scaled
	// by config.Scaled (slow hosts); see NoScale.
	Timeout time.Duration
	// NoScale makes Timeout final: config.Scaled is not applied. Set it for
	// a timeout the user chose (exec --timeout), which must mean what it
	// says, while built-in timeouts stay scaled for Low Power Mode.
	NoScale bool
	// ConnectTimeout defaults to 5s.
	ConnectTimeout time.Duration
	// Input is the stdin payload (Windows sshd may never send EOF: use end markers).
	Input string
	// Stdout and Stderr, when set, stream instead of buffering.
	Stdout, Stderr io.Writer
	// NoMux never uses the multiplexing master.
	NoMux bool
	// TTY runs ssh -t (interactive).
	TTY bool
}

// Result is the outcome of Run.
type Result struct {
	Code           int
	Stdout, Stderr string
	// TimedOut is true only when this call's own Timeout expired; a
	// cancelled or expired parent context is not a timeout (the caller
	// sees it on its own ctx).
	TimedOut bool
	// StderrTail is the last bytes of stderr, kept even when Stderr is
	// streamed to a writer, so a failure can still be explained.
	StderrTail string
	// Transport is true when ssh itself failed (exit 255 with no stderr or
	// a connection error) rather than the guest command: see
	// IsTransportFailure.
	Transport bool
}

// killGrace is how long Wait may block on pipes after the process is killed.
const killGrace = 2 * time.Second

func (o Opts) timeout() time.Duration {
	switch {
	case o.Timeout <= 0:
		return config.Scaled(30 * time.Second)
	case o.NoScale:
		return o.Timeout
	}
	return config.Scaled(o.Timeout)
}

func (o Opts) connectTimeout() time.Duration {
	if o.ConnectTimeout <= 0 {
		return 5 * time.Second
	}
	return o.ConnectTimeout
}

// TouchActivity records "now" so the idle watchdog sees SSH use.
func TouchActivity() {
	p := config.Paths()
	// The run dir may not exist yet during build.
	_ = os.WriteFile(p.ActivityFile, []byte(strconv.FormatInt(time.Now().UnixMilli(), 10)), 0o600)
}

// activityTick is how often a running call refreshes the activity file. A
// variable so tests can shorten it.
var activityTick = 30 * time.Second

// holdActivity touches the activity file now and every activityTick until
// the returned stop is called. All calls share one TCP connection (the
// multiplexing master), so a long exec or an open shell looks idle to the
// watchdog's connection probe: touching while the call runs is what keeps
// the VM from being stopped under it.
func holdActivity() (stop func()) {
	TouchActivity()
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(activityTick)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				TouchActivity()
			}
		}
	}()
	return func() { close(done) }
}

// errTailLimit is how much of stderr's end Result.StderrTail keeps.
const errTailLimit = 4096

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - t.limit; extra > 0 {
		t.buf = t.buf[extra:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }

// sshFailed is the exit status ssh itself uses for any connection error.
const sshFailed = 255

// transportMarkers are what ssh (LogLevel=ERROR) prints when the connection
// or the shared master fails.
var transportMarkers = []string{
	"ssh: connect to host", "ssh_exchange_identification", "kex_exchange_identification",
	"Connection refused", "Connection reset", "Connection closed", "Connection timed out",
	"Broken pipe", "Timeout, server", "Control socket", "mux_client", "Permission denied",
	"Could not resolve", "No route to host",
}

// IsTransportFailure tells a failed ssh from a failed guest command. ssh
// exits 255 on its own errors, but a guest command may exit 255 too, so
// 255 counts as transport only when stderr is empty or reads like an ssh
// connection error. A guest that exits 255 in silence is therefore
// reported as a transport failure: the ambiguity cannot be resolved here.
func IsTransportFailure(code int, stderrTail string) bool {
	if code != sshFailed {
		return false
	}
	text := strings.TrimSpace(stderrTail)
	if text == "" {
		return true
	}
	for _, marker := range transportMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// Run runs a command line in the guest's DefaultShell.
func Run(ctx context.Context, command string, o Opts) Result {
	defer holdActivity()()
	args := BaseArgs(o.connectTimeout(), !o.NoMux)
	if o.TTY {
		args = append(args, "-t")
	}
	args = append(args, target(), command)

	runCtx, cancel := context.WithTimeout(ctx, o.timeout())
	defer cancel()
	cmd := exec.CommandContext(runCtx, "ssh", args...)
	// With multiplexing the master can hold this client's stdout/stderr, so
	// after a kill the pipes may never close: WaitDelay settles Wait anyway.
	cmd.WaitDelay = killGrace
	// Windows sshd may never deliver EOF on stdin, so payloads end with an
	// explicit marker the reader stops at (see UploadText).
	cmd.Stdin = strings.NewReader(o.Input)
	var outBuf, errBuf bytes.Buffer
	tail := &tailBuffer{limit: errTailLimit}
	var errSink io.Writer = &errBuf
	cmd.Stdout = &outBuf
	if o.Stdout != nil {
		cmd.Stdout = o.Stdout
	}
	if o.Stderr != nil {
		errSink = o.Stderr
	}
	cmd.Stderr = io.MultiWriter(errSink, tail)
	err := cmd.Run()
	res := Result{Code: exitCode(err), Stdout: outBuf.String(), Stderr: errBuf.String(), StderrTail: tail.String()}
	// Our own deadline only: when the parent ctx expired too, runCtx
	// inherits its error, and that is the caller's deadline, not ours.
	res.TimedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	if res.TimedOut {
		res.Code = -1
	}
	res.Transport = !res.TimedOut && IsTransportFailure(res.Code, res.StderrTail)
	return res
}

// PowerShell runs a PowerShell script whatever the DefaultShell is; stderr
// comes back as plain text.
func PowerShell(ctx context.Context, script string, o Opts) Result {
	script = "$ProgressPreference='SilentlyContinue';" + script
	line := fmt.Sprintf("%s -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand %s",
		powershell, EncodePowerShell(script))
	if len(line) > cmdLineLimit {
		staged, err := stageScript(ctx, script)
		if err != nil {
			return Result{Code: -1, Stderr: err.Error()}
		}
		line = fmt.Sprintf("%s -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File %s", powershell, staged)
	}
	res := Run(ctx, line, o)
	res.Stderr = DecodeCLIXML(res.Stderr)
	return res
}

// PowerShellOK fails unless the script exits 0 and returns its stdout.
func PowerShellOK(ctx context.Context, script string, o Opts) (string, error) {
	res := PowerShell(ctx, script, o)
	if res.Code == 0 && !res.TimedOut {
		return res.Stdout, nil
	}
	reason := fmt.Sprintf("exit %d", res.Code)
	if res.TimedOut {
		reason = "timed out"
	}
	detail := res.Stderr
	if detail == "" {
		detail = res.Stdout
	}
	return "", fmt.Errorf("guest PowerShell %s: %s", reason, strings.TrimSpace(detail))
}

// Interactive runs ssh -t with stdio inherited; the mux master may be used.
// An empty command opens the guest's login shell.
func Interactive(ctx context.Context, command string) (int, error) {
	defer holdActivity()()
	args := append(BaseArgs(5*time.Second, true), "-t", target())
	if command != "" {
		args = append(args, command)
	}
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err == nil || errors.As(err, &exitErr) {
		return exitCode(err), nil
	}
	return -1, fmt.Errorf("ssh: %w", err)
}

// EnsureKey creates the dedicated keypair if missing and returns the public
// key path.
func EnsureKey() (string, error) {
	p := config.Paths()
	if err := os.MkdirAll(p.Keys, 0o700); err != nil {
		return "", fmt.Errorf("create keys dir: %w", err)
	}
	if err := os.Chmod(p.Keys, 0o700); err != nil {
		return "", fmt.Errorf("chmod keys dir: %w", err)
	}
	pub := p.SSHKey + ".pub"
	if _, err := os.Stat(p.SSHKey); err == nil {
		return pub, nil
	}
	out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", keyComment, "-f", p.SSHKey).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("ssh-keygen: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return pub, nil
}

// StartMaster starts the one multiplexing master for this VM, detached
// (-f -N), so later calls skip Windows sshd's 2-4 s handshake. Best effort:
// calls fall back to direct connections if it is missing.
func StartMaster(ctx context.Context) bool {
	args := BaseArgs(5*time.Second, true)
	for i, a := range args {
		if a == "ControlMaster=no" {
			args[i] = "ControlMaster=yes"
		}
	}
	args = append(args, "-o", "ControlPersist=yes", "-N", "-f", target())
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "ssh", args...)
	cmd.WaitDelay = killGrace
	return cmd.Run() == nil
}

// StopMasters kills multiplexing masters left for this VM (by their
// ControlPath). Also needed after a guest reboot: a stale master hangs.
func StopMasters() {
	// Exit status 1 just means none were running.
	_ = exec.Command("pkill", "-f", "ControlPath="+controlPath()).Run()
}

// WaitReady polls until key auth works and returns how long it waited. alive
// (optional) reports whether the VM process still exists.
func WaitReady(ctx context.Context, timeout time.Duration, alive func() bool, poll time.Duration) (time.Duration, error) {
	if poll <= 0 {
		poll = 250 * time.Millisecond
	}
	limit := config.Scaled(timeout)
	start := time.Now()
	for time.Since(start) < limit {
		// Readiness probes never become the multiplexing master: a probe
		// killed mid-handshake would leave a master every later call waits on.
		res := Run(ctx, "echo "+readyToken, Opts{NoMux: true, Timeout: 6 * time.Second, ConnectTimeout: 2 * time.Second})
		if strings.Contains(res.Stdout, readyToken) {
			return time.Since(start), nil
		}
		if alive != nil && !alive() {
			return 0, errors.New("VM exited while waiting for SSH")
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("waiting for SSH: %w", ctx.Err())
		case <-time.After(poll):
		}
	}
	return 0, fmt.Errorf("SSH not ready after %s", limit.Round(time.Millisecond))
}

func runScp(ctx context.Context, args []string, timeout time.Duration) error {
	defer holdActivity()()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(runCtx, "scp", args...)
	cmd.WaitDelay = killGrace
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("scp: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// guestSpec is user@host:/C:/path. Windows' sftp-server wants a leading
// slash before the drive: with plain C:/dir/ scp cannot tell that the
// target is a directory, so `cp -r ./in win:C:/box/work/` merged in/'s
// contents into work/ instead of creating work/in.
func guestSpec(path string) string {
	path = strings.ReplaceAll(path, `\`, "/")
	if len(path) >= 2 && path[1] == ':' {
		path = "/" + path
	}
	return fmt.Sprintf("%s:%s", target(), path)
}

// absLocal makes every local path absolute. scp reads "a:b" as host:path
// and "-x" as an option, and an absolute path is neither (it starts with
// "/"), so this alone defuses both; copyToArgs adds "--" on top.
func absLocal(paths []string) ([]string, error) {
	abs := make([]string, len(paths))
	for i, path := range paths {
		resolved, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve %q: %w", path, err)
		}
		abs[i] = resolved
	}
	return abs, nil
}

// copyToArgs is the scp argv for CopyTo. "--" ends option parsing before
// any file operand.
func copyToArgs(localPaths []string, guestDir string) ([]string, error) {
	locals, err := absLocal(localPaths)
	if err != nil {
		return nil, err
	}
	args := append(scpArgs(), "-q", "-r", "--")
	args = append(args, locals...)
	return append(args, guestSpec(guestDir)), nil
}

// copyFromArgs is the scp argv for CopyFrom.
func copyFromArgs(guestPath, localPath string, recursive bool) ([]string, error) {
	locals, err := absLocal([]string{localPath})
	if err != nil {
		return nil, err
	}
	args := append(scpArgs(), "-q")
	if recursive {
		args = append(args, "-r")
	}
	return append(args, "--", guestSpec(guestPath), locals[0]), nil
}

// CopyTo copies local files to a guest directory (sftp subsystem;
// shell-agnostic). Relative local paths are resolved against the current
// directory first.
func CopyTo(ctx context.Context, localPaths []string, guestDir string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	args, err := copyToArgs(localPaths, guestDir)
	if err != nil {
		return err
	}
	if line, ok := mkdirLine(guestDir); ok {
		Run(ctx, line, Opts{Timeout: 15 * time.Second})
	}
	return runScp(ctx, args, timeout)
}

// safeGuestDir is a drive path free of cmd metacharacters and quotes.
var safeGuestDir = regexp.MustCompile(`^[A-Za-z]:[\\/][^"&|<>^%!\r\n]*$`)

// mkdirLine creates a directory target (one ending in / or \) before an
// upload: scp refuses a missing target directory ("stat remote: No such
// file or directory"). It runs in sshd's DefaultShell (cmd); paths with cmd
// metacharacters are left to scp to report rather than quoted.
func mkdirLine(guestDir string) (string, bool) {
	if !strings.HasSuffix(guestDir, "/") && !strings.HasSuffix(guestDir, `\`) {
		return "", false
	}
	dir := strings.TrimRight(strings.ReplaceAll(guestDir, "/", `\`), `\`)
	if !safeGuestDir.MatchString(dir + `\`) {
		return "", false
	}
	return fmt.Sprintf(`mkdir "%s" 2>nul & exit /b 0`, dir), true
}

// CopyFrom copies one guest path back to the host.
func CopyFrom(ctx context.Context, guestPath, localPath string, recursive bool, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	args, err := copyFromArgs(guestPath, localPath, recursive)
	if err != nil {
		return err
	}
	return runScp(ctx, args, timeout)
}

// UploadText writes data to a guest file through stdin, base64 with an end
// marker, because Windows sshd may never send EOF to the remote reader.
func UploadText(ctx context.Context, guestPath string, data []byte) error {
	script := uploadScript(guestPath)
	_, err := PowerShellOK(ctx, script, Opts{Input: uploadPayload(data)})
	return err
}

// cmdLineLimit: sshd's DefaultShell is cmd, whose command line tops out at
// 8191 characters, and -EncodedCommand inflates a script ~2.7x (UTF-16,
// base64). quiet.ps1 (~3 KB) failed with "The command line is too long".
const cmdLineLimit = 8000

// stageScript uploads a long script to a .ps1 under the guest exec dir and
// returns its path. The UTF-8 BOM makes Windows PowerShell 5.1 read it as
// UTF-8 rather than the ANSI code page.
func stageScript(ctx context.Context, script string) (string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	path := fmt.Sprintf(`%s\exec\ps-%x.ps1`, brand.GuestDir, raw)
	if err := UploadText(ctx, path, []byte("\uFEFF"+script)); err != nil {
		return "", fmt.Errorf("stage script: %w", err)
	}
	return path, nil
}
