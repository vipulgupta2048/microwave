// Package desktop drives the real Windows desktop: launch a terminal in the
// logged-in session, press real keys over QMP, and screendump it.
//
// SSH sessions live in a non-interactive window station and cannot open
// windows, so guest/desktop-agent.ps1 (a logon task in the autologon
// session) starts the terminal from a request file. Lessons baked in here:
//   - Windows won't let a background task's window take focus: click it,
//     then Win+Up to maximize, so keys land in it and the terminal fits the
//     800x600 screen.
//   - wt.exe re-parses quotes and splits on ';', and `cmd /k` strips
//     quotes: the command runs from a .cmd file (with % doubled for batch).
//   - Closing Windows Terminal kills the desktop agent too (its console is
//     a Windows Terminal window on Windows 11). Never stop
//     WindowsTerminal.exe.
package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/qmp"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// Screen is the guest's resolution (ramfb).
var Screen = struct{ Width, Height int }{800, 600}

// agentDir is where the desktop agent watches for request files.
var agentDir = brand.GuestDir + `\launch`

// workDir is the terminal's default working directory.
var workDir = brand.GuestDir + `\work`

// typeGap is the pause between typed characters.
const typeGap = 30 * time.Millisecond

// LaunchOpts configures Launch.
type LaunchOpts struct {
	// Host is "wt" (Windows Terminal, default) or "conhost".
	Host string
	// Shell is one of config.Shells (default "cmd").
	Shell string
	// Command is what the terminal runs, in the shell's own syntax.
	Command string
	// Cwd is the starting directory (default C:\box\work).
	Cwd string
}

// ensureAgentScript starts the desktop agent (a logon task) if it is not
// running; it is needed for windows and the clipboard. One call when it is
// up. It stops the TASK first, not just the process: a half-dead task
// instance otherwise makes Start-ScheduledTask a no-op (restart race).
var ensureAgentScript = fmt.Sprintf(`
$running = @(Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { $_.CommandLine -like '*desktop-agent.ps1*' }).Count
if (-not $running) {
	Stop-ScheduledTask -TaskName '%[1]s' -ErrorAction SilentlyContinue
	Start-ScheduledTask -TaskName '%[1]s'
	Start-Sleep -Seconds 3
	$running = @(Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { $_.CommandLine -like '*desktop-agent.ps1*' }).Count
	if (-not $running) { throw 'desktop agent did not start' }
	'desktop agent restarted'
}`, brand.DesktopTask)

// EnsureAgent makes sure the desktop agent is running in the guest.
func EnsureAgent(ctx context.Context) error {
	if _, err := sshx.PowerShellOK(ctx, ensureAgentScript, sshx.Opts{}); err != nil {
		return fmt.Errorf("ensure desktop agent: %w", err)
	}
	return nil
}

// batchFile is the .cmd that runs the terminal command. `@echo off` hides
// the lines; % is doubled so batch passes it through.
func batchFile(command string) string {
	command = strings.ReplaceAll(command, "\r\n", "\n")
	command = strings.ReplaceAll(strings.ReplaceAll(command, "%", "%%"), "\n", "\r\n")
	return "@echo off\r\n" + command + "\r\n"
}

// Launch opens a terminal on the desktop running o.Command, focuses it and
// maximizes it, and returns the terminal's pid.
func Launch(ctx context.Context, o LaunchOpts) (pid int, err error) {
	host, shell, cwd := o.Host, o.Shell, o.Cwd
	if host == "" {
		host = "wt"
	}
	if shell == "" {
		shell = "cmd"
	}
	if cwd == "" {
		cwd = workDir
	}
	if host != "wt" && host != "conhost" {
		return 0, fmt.Errorf("unknown terminal %q (wt|conhost)", host)
	}
	line, err := TerminalCommand(shell, o.Command)
	if err != nil {
		return 0, err
	}
	// One call: the agent must be up, and the starting directory must exist
	// (a fresh image has no C:\box\work; wt.exe then shows "Could not
	// access starting directory" and conhost's Start-Process refuses).
	prep := ensureAgentScript + "\nNew-Item -ItemType Directory -Force -Path " + psQuote(cwd) + " | Out-Null"
	if _, err := sshx.PowerShellOK(ctx, prep, sshx.Opts{}); err != nil {
		return 0, fmt.Errorf("prepare desktop: %w", err)
	}
	id := fmt.Sprintf("req-%d", time.Now().UnixMilli())
	script := agentDir + `\` + id + ".cmd"
	if err := sshx.UploadText(ctx, script, []byte(batchFile(line))); err != nil {
		return 0, fmt.Errorf("upload launch script: %w", err)
	}
	if err := submit(ctx, id, map[string]string{"host": host, "command": script, "cwd": cwd}); err != nil {
		return 0, err
	}
	answer, err := waitAnswer(ctx, id, config.Scaled(30*time.Second))
	if err != nil {
		return 0, fmt.Errorf("%w (restart it: schtasks /run /tn %s)", err, brand.DesktopTask)
	}
	pid, err = strconv.Atoi(answer)
	if err != nil {
		return 0, fmt.Errorf("desktop agent: %s", answer)
	}
	if err := sleepCtx(ctx, config.Scaled(4*time.Second)); err != nil {
		return 0, err
	}
	err = withQMP(ctx, func(client *qmp.Client) error {
		if err := qmp.ClickAt(ctx, client, Screen.Width/2, Screen.Height/2, Screen.Width, Screen.Height, "left", 1); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
			return err
		}
		return qmp.SendChord(ctx, client, "meta_l-up")
	})
	return pid, err
}

// submit drops a request file for the agent: written as .tmp, then renamed
// to .json so the agent never reads half a file.
func submit(ctx context.Context, id string, request any) error {
	data, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	tmp := agentDir + `\` + id + ".tmp"
	if err := sshx.UploadText(ctx, tmp, data); err != nil {
		return fmt.Errorf("upload request: %w", err)
	}
	rename := fmt.Sprintf("Rename-Item '%s' '%s.json'", tmp, id)
	if _, err := sshx.PowerShellOK(ctx, rename, sshx.Opts{}); err != nil {
		return fmt.Errorf("submit request: %w", err)
	}
	return nil
}

// waitAnswer polls for <id>.started (or <id>.error) and returns its text.
func waitAnswer(ctx context.Context, id string, limit time.Duration) (string, error) {
	read := fmt.Sprintf("Get-Content -ErrorAction SilentlyContinue '%s\\%s.started', '%s\\%s.error'", agentDir, id, agentDir, id)
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		res := sshx.PowerShell(ctx, read, sshx.Opts{})
		if answer := strings.TrimSpace(res.Stdout); answer != "" {
			return answer, nil
		}
		if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("desktop agent did not answer in %s", limit)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// withQMP runs action on a fresh QMP connection. QMP traffic is not SSH, so
// it also tells the idle watchdog the VM is in use.
func withQMP(ctx context.Context, action func(*qmp.Client) error) error {
	sshx.TouchActivity()
	client, err := qmp.Dial(ctx, config.Paths().QMPSocket, 2*time.Second)
	if err != nil {
		return fmt.Errorf("connect to qemu: %w", err)
	}
	defer client.Close()
	return action(client)
}

// Key presses `enter`, `ctrl+c`, or a raw QMP chord like `meta_l-up`.
func Key(ctx context.Context, name string) error {
	chord, err := KeyChord(name)
	if err != nil {
		return err
	}
	return withQMP(ctx, func(c *qmp.Client) error { return qmp.SendChord(ctx, c, chord) })
}

// Type types text with US-layout key events.
func Type(ctx context.Context, text string) error {
	return withQMP(ctx, func(c *qmp.Client) error { return qmp.TypeText(ctx, c, text, typeGap) })
}

// Move moves the pointer to screen pixel (x, y).
func Move(ctx context.Context, x, y int) error {
	return withQMP(ctx, func(c *qmp.Client) error {
		return qmp.MoveTo(ctx, c, x, y, Screen.Width, Screen.Height)
	})
}

// Click clicks button at screen pixel (x, y); double sends two quick clicks.
func Click(ctx context.Context, x, y int, button string, double bool) error {
	count := 1
	if double {
		count = 2
	}
	return withQMP(ctx, func(c *qmp.Client) error {
		return qmp.ClickAt(ctx, c, x, y, Screen.Width, Screen.Height, button, count)
	})
}

// Scroll turns the wheel `amount` notches at screen pixel (x, y).
func Scroll(ctx context.Context, x, y int, direction string, amount int) error {
	return withQMP(ctx, func(c *qmp.Client) error {
		return qmp.ScrollAt(ctx, c, x, y, Screen.Width, Screen.Height, direction, amount)
	})
}

// Drag drags with the left button from (x1, y1) to (x2, y2).
func Drag(ctx context.Context, x1, y1, x2, y2 int) error {
	return withQMP(ctx, func(c *qmp.Client) error {
		return qmp.DragFrom(ctx, c, x1, y1, x2, y2, Screen.Width, Screen.Height)
	})
}

// Screenshot writes a PNG of the guest screen to an absolute host path.
func Screenshot(ctx context.Context, path string) error {
	return withQMP(ctx, func(c *qmp.Client) error { return qmp.Screendump(ctx, c, path) })
}

// Clipboard returns the text on the guest desktop's clipboard, read by the
// desktop agent (SSH sessions have their own, empty one).
func Clipboard(ctx context.Context) (string, error) {
	if err := EnsureAgent(ctx); err != nil {
		return "", err
	}
	id := fmt.Sprintf("clip-%d", time.Now().UnixMilli())
	if err := submit(ctx, id, map[string]string{"type": "clipboard"}); err != nil {
		return "", err
	}
	limit := config.Scaled(15 * time.Second)
	probe := fmt.Sprintf(`if (Test-Path '%[1]s\%[2]s.started') { 'CLIP:' + [Convert]::ToBase64String([IO.File]::ReadAllBytes('%[1]s\%[2]s.clip')) } elseif (Test-Path '%[1]s\%[2]s.error') { 'ERR:' + (Get-Content -Raw '%[1]s\%[2]s.error') }`, agentDir, id)
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		res := sshx.PowerShell(ctx, probe, sshx.Opts{})
		text, done, err := parseClipboard(res.Stdout)
		if done {
			return text, err
		}
		if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("desktop agent did not answer the clipboard request in %s", limit)
}

var (
	clipRe = regexp.MustCompile(`CLIP:(\S*)`)
	errRe  = regexp.MustCompile(`(?s)ERR:(.*)`)
)

// parseClipboard reads the probe's output; done is false while the agent
// has not answered.
func parseClipboard(out string) (text string, done bool, err error) {
	if m := clipRe.FindStringSubmatch(out); m != nil {
		raw, decodeErr := base64.StdEncoding.DecodeString(m[1])
		return string(raw), true, decodeErr
	}
	if m := errRe.FindStringSubmatch(out); m != nil {
		return "", true, fmt.Errorf("desktop agent: %s", strings.TrimSpace(m[1]))
	}
	return "", false, nil
}

// Close leaves the launched terminal: the program (Ctrl+C twice) and the
// shell (`exit`), so the next screenshot shows only its own window. It never
// stops WindowsTerminal.exe: that also hosts the desktop agent.
func Close(ctx context.Context) error {
	steps := []struct {
		do    func() error
		pause time.Duration
	}{
		{func() error { return Key(ctx, "ctrl+c") }, 400 * time.Millisecond},
		{func() error { return Key(ctx, "ctrl+c") }, 1500 * time.Millisecond},
		{func() error { return Type(ctx, "exit") }, 0},
		{func() error { return Key(ctx, "enter") }, time.Second},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			return err
		}
		if err := sleepCtx(ctx, step.pause); err != nil {
			return err
		}
	}
	return nil
}

// psQuote is a PowerShell single-quoted literal (typographic single quotes
// count as quotes in PowerShell, so they are doubled too).
func psQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		if strings.ContainsRune("'‘’‚‛", r) {
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
