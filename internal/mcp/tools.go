package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/desktop"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/shell"
	"github.com/vipulgupta2048/microwave/internal/sshx"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// Hard limits so no tool call can hang an agent forever.
const (
	upLimit      = 3 * time.Minute
	downLimit    = 2 * time.Minute
	copyLimit    = 15 * time.Minute
	desktopLimit = 2 * time.Minute
	defaultExec  = 120 // seconds
	maxExec      = 3600
)

// ---- up / down / status ----

type upInput struct {
	VNC     bool `json:"vnc,omitempty" jsonschema:"also listen for VNC on 127.0.0.1"`
	Offline bool `json:"offline,omitempty" jsonschema:"no guest internet access"`
	Cold    bool `json:"cold,omitempty" jsonschema:"cold-boot instead of restoring the warm state (slow)"`
}

type upOutput struct {
	Host        string `json:"host" jsonschema:"always 127.0.0.1"`
	SSHPort     int    `json:"sshPort"`
	VNCPort     int    `json:"vncPort,omitempty"`
	TotalMs     int64  `json:"totalMs" jsonschema:"milliseconds from request to ssh ready"`
	ClockSynced bool   `json:"clockSynced"`
	Reused      bool   `json:"reused" jsonschema:"true when the VM was already running"`
}

type downInput struct {
	Force bool `json:"force,omitempty" jsonschema:"stop even when other agents are mid-call"`
}

type downOutput struct {
	WasRunning bool  `json:"wasRunning"`
	TeardownMs int64 `json:"teardownMs"`
}

type statusOutput struct {
	Running    bool          `json:"running"`
	ImageBuilt bool          `json:"imageBuilt" jsonschema:"false means the user must run 'microwave setup' first"`
	SSHPort    int           `json:"sshPort,omitempty"`
	VNCPort    int           `json:"vncPort,omitempty"`
	Users      []lock.Holder `json:"users" jsonschema:"agents currently holding the VM"`
}

func registerLifecycle(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{Name: "windows_up",
		Description: "Start the Windows VM from its saved warm state (about 2-3 s). Safe to call when it is already running. Other tools start it on demand, so calling this is optional."},
		up)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_down",
		Description: "Stop the Windows VM and discard its state. Refuses while other agents are mid-call unless force is set."},
		down)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_status",
		Description: "Report whether the VM is running, its ports and who is using it."},
		status)
}

// up checks and starts under the VM mutex, like the CLI's `up`. vm.Up tears
// down what it started when it fails, so a failure here never stops a VM
// this call did not start.
func up(ctx context.Context, _ *sdk.CallToolRequest, in upInput) (*sdk.CallToolResult, upOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, config.Scaled(upLimit))
	defer cancel()
	if err := ops.RequireImage(); err != nil {
		return nil, upOutput{}, err
	}
	var out upOutput
	err := ops.WithMutex(ctx, func() error {
		if vm.Running() {
			out = runningOutput()
			return nil
		}
		if err := ops.RequireNoAdmin(); err != nil {
			return err
		}
		ready, err := vm.Up(ctx, vm.UpOptions{VNC: in.VNC, Offline: in.Offline, Cold: in.Cold})
		if err != nil {
			return err
		}
		out = upOutput{"127.0.0.1", ready.SSHPort, ready.VNCPort, ready.TotalMs, ready.ClockSynced, false}
		return nil
	})
	return nil, out, err
}

func runningOutput() upOutput {
	out := upOutput{Host: "127.0.0.1", SSHPort: config.VM().SSHPort, Reused: true}
	if ready := vm.Status().Ready; ready != nil {
		out.SSHPort, out.VNCPort, out.TotalMs, out.ClockSynced = ready.SSHPort, ready.VNCPort, ready.TotalMs, ready.ClockSynced
	}
	return out
}

func down(ctx context.Context, _ *sdk.CallToolRequest, in downInput) (*sdk.CallToolResult, downOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, downLimit)
	defer cancel()
	var out downOutput
	err := ops.WithMutex(ctx, func() error {
		if others := ops.OtherHolders(); len(others) > 0 && !in.Force {
			return fmt.Errorf("the VM is in use by %s; retry later or pass force", ops.DescribeHolders(others))
		}
		was := vm.Running()
		result, err := vm.Down(ctx)
		if err != nil {
			return err
		}
		if len(result.Leftover) > 0 {
			return fmt.Errorf("QEMU survived teardown (pids %v)", result.Leftover)
		}
		out = downOutput{was, result.TeardownMs}
		return nil
	})
	return nil, out, err
}

func status(_ context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, statusOutput, error) {
	info := vm.Status()
	out := statusOutput{Running: info.Running, ImageBuilt: info.Image != nil, Users: info.Users}
	if out.Users == nil {
		out.Users = []lock.Holder{}
	}
	if info.Ready != nil {
		out.SSHPort, out.VNCPort = info.Ready.SSHPort, info.Ready.VNCPort
	}
	return nil, out, nil
}

// ---- exec and files ----

type execInput struct {
	Command        string            `json:"command" jsonschema:"the command line to run, as one string"`
	Shell          string            `json:"shell,omitempty" jsonschema:"cmd (default), powershell, pwsh, gitbash or wsl"`
	Cwd            string            `json:"cwd,omitempty" jsonschema:"guest working directory, e.g. C:/box/work"`
	Env            map[string]string `json:"env,omitempty" jsonschema:"environment variables for the command"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty" jsonschema:"kill the command after this many seconds, exactly (default 120, max 3600)"`
}

type execOutput struct {
	ExitCode int    `json:"exitCode" jsonschema:"the guest's exit code; 124 when timedOut"`
	Stdout   string `json:"stdout" jsonschema:"capped at 200 KB with a truncation note; partial when timedOut"`
	Stderr   string `json:"stderr" jsonschema:"capped at 200 KB with a truncation note; partial when timedOut"`
	TimedOut bool   `json:"timedOut" jsonschema:"true when the command outlasted timeoutSeconds and was killed"`
}

type copyInInput struct {
	LocalPaths []string `json:"localPaths" jsonschema:"absolute host paths of files or directories to upload"`
	GuestDir   string   `json:"guestDir" jsonschema:"destination directory in the guest, e.g. C:/box/work/"`
}

type copyOutInput struct {
	GuestPath string `json:"guestPath" jsonschema:"file or directory in the guest, e.g. C:/box/work/out.zip"`
	LocalPath string `json:"localPath" jsonschema:"absolute host destination path"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"required when guestPath is a directory"`
}

type copyOutput struct {
	OK bool `json:"ok"`
}

func registerExec(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{Name: "windows_exec",
		Description: "Run a command in Windows and return {exitCode, stdout, stderr}. Starts the VM if needed. A non-zero exitCode is a normal result, not a tool error."},
		execTool)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_copy_in",
		Description: "Copy files or directories from this Mac into a guest directory (keep work under C:/box)."},
		copyIn)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_copy_out",
		Description: "Copy a file or directory from the guest to this Mac."},
		copyOut)
}

// leaseFor builds a silent lease: MCP has no terminal to draw on.
func leaseFor(purpose string, mode lock.Mode) ops.Lease {
	return ops.Lease{Purpose: "mcp " + purpose, Mode: mode}
}

func execTool(ctx context.Context, _ *sdk.CallToolRequest, in execInput) (*sdk.CallToolResult, execOutput, error) {
	opts, err := parseExecInput(in)
	if err != nil {
		return nil, execOutput{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, ops.ExecBudget(opts.Timeout))
	defer cancel()
	var stdout, stderr ops.CappedBuffer
	opts.Stdout, opts.Stderr = &stdout, &stderr
	var code int
	err = ops.WithVM(ctx, leaseFor("exec", lock.ModeText), func(ctx context.Context) error {
		var runErr error
		code, runErr = shell.Exec(ctx, orDefault(in.Shell, "cmd"), in.Command, opts)
		return runErr
	})
	timedOut := errors.Is(err, shell.ErrTimeout)
	if err != nil && !timedOut {
		return nil, execOutput{}, explainBudget(ctx, err)
	}
	// A timeout is a result, not a tool error: the agent needs the partial
	// output to see how far the command got.
	return nil, execOutput{code, stdout.String(), stderr.String(), timedOut}, nil
}

// explainBudget tells the agent when the whole call's budget (start-up plus
// the command's own timeout) ran out, which is not the command's timeout.
func explainBudget(ctx context.Context, err error) error {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("the call's time budget (VM start plus timeoutSeconds) ran out: %w", err)
}

// parseExecInput validates and defaults an exec request.
func parseExecInput(in execInput) (shell.ExecOpts, error) {
	if in.Command == "" {
		return shell.ExecOpts{}, errors.New("command is required")
	}
	if in.Shell != "" && !ops.ValidShell(in.Shell) {
		return shell.ExecOpts{}, fmt.Errorf("shell %q must be one of %v", in.Shell, config.Shells)
	}
	seconds := in.TimeoutSeconds
	if seconds == 0 {
		seconds = defaultExec
	}
	if seconds < 0 || seconds > maxExec {
		return shell.ExecOpts{}, fmt.Errorf("timeoutSeconds must be between 1 and %d", maxExec)
	}
	return shell.ExecOpts{Cwd: in.Cwd, Env: in.Env, Timeout: time.Duration(seconds) * time.Second}, nil
}

// requireAbsolute rejects relative host paths. An MCP server has no
// meaningful working directory, and a relative path such as "host:file" or
// "-oOption=x" is something scp would read as a remote or an option.
func requireAbsolute(paths ...string) error {
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("local path %q must be absolute", path)
		}
	}
	return nil
}

func copyIn(ctx context.Context, _ *sdk.CallToolRequest, in copyInInput) (*sdk.CallToolResult, copyOutput, error) {
	if len(in.LocalPaths) == 0 || in.GuestDir == "" {
		return nil, copyOutput{}, errors.New("localPaths and guestDir are required")
	}
	if err := requireAbsolute(in.LocalPaths...); err != nil {
		return nil, copyOutput{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, copyLimit)
	defer cancel()
	err := ops.WithVM(ctx, leaseFor("copy_in", lock.ModeText), func(ctx context.Context) error {
		return sshx.CopyTo(ctx, in.LocalPaths, in.GuestDir, copyLimit)
	})
	return nil, copyOutput{err == nil}, err
}

func copyOut(ctx context.Context, _ *sdk.CallToolRequest, in copyOutInput) (*sdk.CallToolResult, copyOutput, error) {
	if in.GuestPath == "" || in.LocalPath == "" {
		return nil, copyOutput{}, errors.New("guestPath and localPath are required")
	}
	if err := requireAbsolute(in.LocalPath); err != nil {
		return nil, copyOutput{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, copyLimit)
	defer cancel()
	err := ops.WithVM(ctx, leaseFor("copy_out", lock.ModeText), func(ctx context.Context) error {
		return sshx.CopyFrom(ctx, in.GuestPath, in.LocalPath, in.Recursive, copyLimit)
	})
	return nil, copyOutput{err == nil}, err
}

// ---- desktop ----

type screenshotOutput struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type terminalOpenInput struct {
	Host    string `json:"host,omitempty" jsonschema:"wt (Windows Terminal, default) or conhost"`
	Shell   string `json:"shell,omitempty" jsonschema:"cmd (default), powershell, pwsh, gitbash or wsl"`
	Command string `json:"command,omitempty" jsonschema:"command to run in the window; empty opens an interactive shell"`
	Cwd     string `json:"cwd,omitempty" jsonschema:"guest working directory"`
}

type terminalOpenOutput struct {
	PID int `json:"pid"`
}

type typeInput struct {
	Text string `json:"text" jsonschema:"text to type into the focused window"`
}

type keyInput struct {
	Key string `json:"key" jsonschema:"key or chord, e.g. enter, ctrl+c, meta_l-up"`
}

type pointInput struct {
	X int `json:"x" jsonschema:"pixels from the left of the windows_screenshot image, 0-799"`
	Y int `json:"y" jsonschema:"pixels from the top of the windows_screenshot image, 0-599"`
}

type clickInput struct {
	pointInput
	Button *string `json:"button,omitempty" jsonschema:"left (default), right or middle"`
	Double bool    `json:"double,omitempty" jsonschema:"double-click"`
}

type scrollInput struct {
	pointInput
	Direction string `json:"direction" jsonschema:"up or down"`
	Amount    *int   `json:"amount,omitempty" jsonschema:"wheel notches, 1-50 (default 3)"`
}

type dragInput struct {
	FromX int `json:"fromX" jsonschema:"start pixel from the left, 0-799"`
	FromY int `json:"fromY" jsonschema:"start pixel from the top, 0-599"`
	ToX   int `json:"toX" jsonschema:"end pixel from the left, 0-799"`
	ToY   int `json:"toY" jsonschema:"end pixel from the top, 0-599"`
}

type clipboardOutput struct {
	Text string `json:"text"`
}

type doneOutput struct {
	OK bool `json:"ok"`
}

func registerDesktop(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{Name: "windows_screenshot",
		Description: "Capture the Windows screen (800x600) and return it as a PNG image."},
		screenshot)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_terminal_open",
		Description: "Open a real terminal window on the Windows desktop. Desktop work is one agent at a time."},
		terminalOpen)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_type",
		Description: "Type text into the focused window on the Windows desktop."}, typeText)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_key",
		Description: "Press a key or chord on the Windows desktop."}, pressKey)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_click",
		Description: "Click at pixel coordinates of the windows_screenshot image (800x600, origin top-left); left, right or middle button, optional double-click."}, click)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_move",
		Description: "Move the mouse to pixel coordinates of the windows_screenshot image (800x600, origin top-left)."}, move)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_scroll",
		Description: "Turn the mouse wheel up or down at pixel coordinates of the windows_screenshot image."}, scroll)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_drag",
		Description: "Drag with the left button from one pixel of the windows_screenshot image to another."}, drag)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_clipboard",
		Description: "Read the guest clipboard text."}, clipboard)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_terminal_close",
		Description: "Close the terminal window opened by windows_terminal_open."}, terminalClose)
}

// desktopCall runs fn under a desktop lease with the guest agent ready.
func desktopCall(ctx context.Context, purpose string, mode lock.Mode, fn func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, desktopLimit)
	defer cancel()
	return ops.WithVM(ctx, leaseFor(purpose, mode), func(ctx context.Context) error {
		if err := desktop.EnsureAgent(ctx); err != nil {
			return err
		}
		return fn(ctx)
	})
}

func screenshot(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, screenshotOutput, error) {
	dir, err := os.MkdirTemp("", "shot-")
	if err != nil {
		return nil, screenshotOutput{}, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "screen.png")
	if err := desktopCall(ctx, "screenshot", lock.ModeText, func(ctx context.Context) error {
		return desktop.Screenshot(ctx, path)
	}); err != nil {
		return nil, screenshotOutput{}, err
	}
	png, err := os.ReadFile(path)
	if err != nil {
		return nil, screenshotOutput{}, err
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.ImageContent{Data: png, MIMEType: "image/png"}}},
		screenshotOutput{desktop.Screen.Width, desktop.Screen.Height}, nil
}

func terminalOpen(ctx context.Context, _ *sdk.CallToolRequest, in terminalOpenInput) (*sdk.CallToolResult, terminalOpenOutput, error) {
	host, shellName := orDefault(in.Host, "wt"), orDefault(in.Shell, "cmd")
	if host != "wt" && host != "conhost" {
		return nil, terminalOpenOutput{}, fmt.Errorf("host %q must be wt or conhost", host)
	}
	if !ops.ValidShell(shellName) {
		return nil, terminalOpenOutput{}, fmt.Errorf("shell %q must be one of %v", shellName, config.Shells)
	}
	var pid int
	err := desktopCall(ctx, "terminal_open", lock.ModeDesktop, func(ctx context.Context) error {
		var launchErr error
		pid, launchErr = desktop.Launch(ctx, desktop.LaunchOpts{Host: host, Shell: shellName, Command: in.Command, Cwd: in.Cwd})
		return launchErr
	})
	return nil, terminalOpenOutput{pid}, err
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func typeText(ctx context.Context, _ *sdk.CallToolRequest, in typeInput) (*sdk.CallToolResult, doneOutput, error) {
	err := desktopCall(ctx, "type", lock.ModeDesktop, func(ctx context.Context) error { return desktop.Type(ctx, in.Text) })
	return nil, doneOutput{err == nil}, err
}

func pressKey(ctx context.Context, _ *sdk.CallToolRequest, in keyInput) (*sdk.CallToolResult, doneOutput, error) {
	if _, err := desktop.KeyChord(in.Key); err != nil {
		return nil, doneOutput{}, err
	}
	err := desktopCall(ctx, "key", lock.ModeDesktop, func(ctx context.Context) error { return desktop.Key(ctx, in.Key) })
	return nil, doneOutput{err == nil}, err
}

func move(ctx context.Context, _ *sdk.CallToolRequest, in pointInput) (*sdk.CallToolResult, doneOutput, error) {
	if err := desktop.CheckPoint(in.X, in.Y); err != nil {
		return nil, doneOutput{}, err
	}
	err := desktopCall(ctx, "move", lock.ModeDesktop, func(ctx context.Context) error { return desktop.Move(ctx, in.X, in.Y) })
	return nil, doneOutput{err == nil}, err
}

// clickButton is the button a click uses: left unless the caller named one.
// A button that was supplied is always validated, even an empty one.
func clickButton(in clickInput) (string, error) {
	button := "left"
	if in.Button != nil {
		button = *in.Button
	}
	return button, desktop.CheckButton(button)
}

// scrollAmount is the notch count of a scroll: 3 unless the caller named
// one. An amount that was supplied is always validated, even 0.
func scrollAmount(in scrollInput) (int, error) {
	amount := 3
	if in.Amount != nil {
		amount = *in.Amount
	}
	return amount, desktop.CheckScroll(in.Direction, amount)
}

func click(ctx context.Context, _ *sdk.CallToolRequest, in clickInput) (*sdk.CallToolResult, doneOutput, error) {
	if err := desktop.CheckPoint(in.X, in.Y); err != nil {
		return nil, doneOutput{}, err
	}
	button, err := clickButton(in)
	if err != nil {
		return nil, doneOutput{}, err
	}
	err = desktopCall(ctx, "click", lock.ModeDesktop, func(ctx context.Context) error {
		return desktop.Click(ctx, in.X, in.Y, button, in.Double)
	})
	return nil, doneOutput{err == nil}, err
}

func scroll(ctx context.Context, _ *sdk.CallToolRequest, in scrollInput) (*sdk.CallToolResult, doneOutput, error) {
	if err := desktop.CheckPoint(in.X, in.Y); err != nil {
		return nil, doneOutput{}, err
	}
	amount, err := scrollAmount(in)
	if err != nil {
		return nil, doneOutput{}, err
	}
	err = desktopCall(ctx, "scroll", lock.ModeDesktop, func(ctx context.Context) error {
		return desktop.Scroll(ctx, in.X, in.Y, in.Direction, amount)
	})
	return nil, doneOutput{err == nil}, err
}

func drag(ctx context.Context, _ *sdk.CallToolRequest, in dragInput) (*sdk.CallToolResult, doneOutput, error) {
	for _, err := range []error{desktop.CheckPoint(in.FromX, in.FromY), desktop.CheckPoint(in.ToX, in.ToY)} {
		if err != nil {
			return nil, doneOutput{}, err
		}
	}
	err := desktopCall(ctx, "drag", lock.ModeDesktop, func(ctx context.Context) error {
		return desktop.Drag(ctx, in.FromX, in.FromY, in.ToX, in.ToY)
	})
	return nil, doneOutput{err == nil}, err
}

func clipboard(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, clipboardOutput, error) {
	var text string
	err := desktopCall(ctx, "clipboard", lock.ModeDesktop, func(ctx context.Context) error {
		var clipErr error
		text, clipErr = desktop.Clipboard(ctx)
		return clipErr
	})
	return nil, clipboardOutput{text}, err
}

func terminalClose(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, doneOutput, error) {
	err := desktopCall(ctx, "terminal_close", lock.ModeDesktop, func(ctx context.Context) error { return desktop.Close(ctx) })
	return nil, doneOutput{err == nil}, err
}
