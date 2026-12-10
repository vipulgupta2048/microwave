package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/desktop"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// defaultShotPath is ./windows-<timestamp>.png in the current directory.
func defaultShotPath(now time.Time) string {
	return "windows-" + now.Format("20060102-150405") + ".png"
}

// shotResult is the JSON shape of screenshots. OpenError is set when --open
// was asked for and failed: the screenshot itself was taken, so the one
// JSON object reports both.
type shotResult struct {
	Path      string `json:"path"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	OpenError string `json:"openError,omitempty"`
}

// withDesktop runs fn holding a desktop lease with the guest agent ready.
func (a *app) withDesktop(ctx context.Context, purpose string, fn func(ctx context.Context) error) error {
	return ops.WithVM(ctx, a.lease(purpose, lock.ModeDesktop), func(ctx context.Context) error {
		if err := desktop.EnsureAgent(ctx); err != nil {
			return err
		}
		return fn(ctx)
	})
}

// capture takes a screenshot to path (made absolute) and reports it.
func (a *app) capture(ctx context.Context, command, path string, mode lock.Mode, open bool) error {
	if path == "" {
		path = defaultShotPath(time.Now())
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return usage(err)
	}
	err = ops.WithVM(ctx, a.lease(command, mode), func(ctx context.Context) error {
		if err := desktop.EnsureAgent(ctx); err != nil {
			return err
		}
		return desktop.Screenshot(ctx, abs)
	})
	if err != nil {
		return err
	}
	var openErr error
	if open {
		openErr = exec.CommandContext(ctx, "open", abs).Run()
	}
	a.reportShot(command, abs, openErr)
	return nil
}

// reportShot prints a taken screenshot. It runs after everything that can
// fail, so --json gets exactly one object; a failed --open is a field of it
// (and a warning), not a second error object.
func (a *app) reportShot(command, path string, openErr error) {
	result := shotResult{Path: path, Width: desktop.Screen.Width, Height: desktop.Screen.Height}
	if openErr != nil {
		result.OpenError = openErr.Error()
		a.out.Warnf("saved the screenshot but could not open it: %v", openErr)
	}
	a.out.Emit(command, result)
	a.out.Line("%s", path)
}

func (a *app) screenshotCmd() *cobra.Command {
	var path string
	var open bool
	cmd := &cobra.Command{
		Use:   "screenshot",
		Short: "Save a PNG of the Windows screen",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().StringVarP(&path, "output", "o", "", "output file (default ./windows-<timestamp>.png)")
	cmd.Flags().BoolVar(&open, "open", false, "open the PNG when done")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		return a.capture(ctx, "screenshot", path, lock.ModeText, open)
	})
	return cmd
}

// vncURL is the Screen Sharing URL. It carries no password: a password in
// the URL ends up in `open`'s argv, which every process of the user can read
// with ps while it runs, and in LaunchServices' recent items.
func vncURL(port int) string {
	return fmt.Sprintf("vnc://127.0.0.1:%d", port)
}

// copyToClipboard puts text on the macOS clipboard through pbcopy's stdin,
// so it never appears in an argv.
func copyToClipboard(ctx context.Context, text string) error {
	cmd := exec.CommandContext(ctx, "pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func (a *app) vncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "vnc",
		Short: "Open the Windows screen in macOS Screen Sharing (starts Windows with VNC if needed)",
		Args:  cobra.NoArgs,
		RunE: a.run(upDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
			return a.vnc(ctx)
		}),
	}
}

// vnc starts the VM with VNC when it is not running (check and start under
// the VM mutex, like `up`), then opens Screen Sharing on the port with the
// password on the clipboard: Screen Sharing asks for it on connect.
func (a *app) vnc(ctx context.Context) error {
	if err := ops.RequireImage(); err != nil {
		return usage(err)
	}
	err := ops.WithMutex(ctx, func() error {
		if vm.Running() {
			return nil
		}
		if err := ops.RequireNoAdmin(); err != nil {
			return usage(err)
		}
		_, startErr := a.startVM(ctx, vm.UpOptions{VNC: true})
		return startErr
	})
	if err != nil {
		return err
	}
	status := vm.Status()
	if status.Ready == nil || status.Ready.VNCPort == 0 {
		return ui.Explain("Windows is running without VNC",
			"VNC is chosen when the VM starts", brand.Name+" reset && "+brand.Name+" up --vnc")
	}
	passwordFile := config.Paths().VNCPassword
	raw, err := os.ReadFile(passwordFile)
	if err != nil {
		return fmt.Errorf("cannot read the VNC password: %w", err)
	}
	port := status.Ready.VNCPort
	copied := copyToClipboard(ctx, strings.TrimSpace(string(raw))) == nil
	if err := exec.CommandContext(ctx, "open", vncURL(port)).Run(); err != nil {
		return fmt.Errorf("could not open Screen Sharing: %w", err)
	}
	a.out.Emit("vnc", map[string]any{"host": "127.0.0.1", "port": port, "passwordFile": passwordFile, "passwordCopied": copied})
	a.out.Receipt("Screen Sharing opened", [][2]string{
		{"vnc", fmt.Sprintf("127.0.0.1:%d", port)},
		{"password", passwordWhere(copied, passwordFile)},
	}, "")
	return nil
}

// passwordWhere says where the VNC password is, without printing it.
func passwordWhere(copied bool, file string) string {
	if copied {
		return "on your clipboard; also in " + file + " (mode 0600)"
	}
	return "in " + file + " (mode 0600; the clipboard was not available)"
}

// ---- term ----

func (a *app) termCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "term",
		Short: "Drive a real terminal window on the Windows desktop (one agent at a time)",
	}
	cmd.AddCommand(a.termOpen(), a.termType(), a.termKey(), a.termMove(), a.termClick(), a.termScroll(), a.termDrag(), a.termShot(), a.termClipboard(), a.termClose(), a.termUI())
	return cmd
}

func (a *app) termOpen() *cobra.Command {
	var host, shellName, cwd string
	cmd := &cobra.Command{
		Use:   "open [flags] [-- <command...>]",
		Short: "Open a terminal window, optionally running a command",
	}
	cmd.Flags().StringVar(&host, "host", "wt", "terminal host: wt (Windows Terminal) or conhost")
	cmd.Flags().StringVar(&shellName, "shell", "cmd", "shell: "+strings.Join(config.Shells, "|"))
	cmd.Flags().StringVar(&cwd, "cwd", "", "guest working directory")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		if host != "wt" && host != "conhost" {
			return usagef("--host %q must be wt or conhost", host)
		}
		if !ops.ValidShell(shellName) {
			return usagef("--shell %q is not one of %s", shellName, strings.Join(config.Shells, ", "))
		}
		var pid int
		err := a.withDesktop(ctx, "term open", func(ctx context.Context) error {
			var launchErr error
			pid, launchErr = desktop.Launch(ctx, desktop.LaunchOpts{
				Host: host, Shell: shellName, Command: ops.JoinCommand(args), Cwd: cwd,
			})
			return launchErr
		})
		if err != nil {
			return err
		}
		a.out.Emit("term open", map[string]any{"pid": pid, "host": host, "shell": shellName})
		a.out.Receipt("Terminal open", [][2]string{{"host", host}, {"shell", shellName}, {"pid", strconv.Itoa(pid)}},
			brand.Name+" term shot -o term.png")
		return nil
	})
	return cmd
}

func (a *app) termType() *cobra.Command {
	cmd := &cobra.Command{Use: "type <text>", Short: "Type text into the focused window", Args: cobra.MinimumNArgs(1)}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		text := strings.Join(args, " ")
		return a.desktopAction(ctx, "term type", func(ctx context.Context) error { return desktop.Type(ctx, text) })
	})
	return cmd
}

func (a *app) termKey() *cobra.Command {
	cmd := &cobra.Command{Use: "key <name>", Short: `Press a key or chord, e.g. enter, ctrl+c, meta_l-up`, Args: cobra.ExactArgs(1)}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		if _, err := desktop.KeyChord(args[0]); err != nil {
			return usage(err)
		}
		return a.desktopAction(ctx, "term key", func(ctx context.Context) error { return desktop.Key(ctx, args[0]) })
	})
	return cmd
}

func (a *app) termMove() *cobra.Command {
	cmd := &cobra.Command{Use: "move <x> <y>", Short: "Move the mouse to a screenshot pixel", Args: cobra.ExactArgs(2)}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		x, y, err := parsePoint(args[0], args[1])
		if err != nil {
			return usage(err)
		}
		return a.desktopAction(ctx, "term move", func(ctx context.Context) error { return desktop.Move(ctx, x, y) })
	})
	return cmd
}

func (a *app) termClick() *cobra.Command {
	var button string
	var double bool
	cmd := &cobra.Command{
		Use:   "click <x> <y>",
		Short: "Click at a screenshot pixel (x 0-799 from the left, y 0-599 from the top)",
		Args:  cobra.ExactArgs(2),
	}
	cmd.Flags().StringVar(&button, "button", "left", "mouse button: "+strings.Join(desktop.Buttons, "|"))
	cmd.Flags().BoolVar(&double, "double", false, "double-click")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		x, y, err := parsePoint(args[0], args[1])
		if err != nil {
			return usage(err)
		}
		if err := desktop.CheckButton(button); err != nil {
			return usage(err)
		}
		return a.desktopAction(ctx, "term click", func(ctx context.Context) error {
			return desktop.Click(ctx, x, y, button, double)
		})
	})
	return cmd
}

func (a *app) termScroll() *cobra.Command {
	var amount int
	cmd := &cobra.Command{Use: "scroll <x> <y> <up|down>", Short: "Turn the mouse wheel at a screenshot pixel", Args: cobra.ExactArgs(3)}
	cmd.Flags().IntVar(&amount, "amount", 3, fmt.Sprintf("wheel notches, 1-%d", desktop.MaxScroll))
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		x, y, err := parsePoint(args[0], args[1])
		if err != nil {
			return usage(err)
		}
		if err := desktop.CheckScroll(args[2], amount); err != nil {
			return usage(err)
		}
		return a.desktopAction(ctx, "term scroll", func(ctx context.Context) error {
			return desktop.Scroll(ctx, x, y, args[2], amount)
		})
	})
	return cmd
}

func (a *app) termDrag() *cobra.Command {
	cmd := &cobra.Command{Use: "drag <x1> <y1> <x2> <y2>", Short: "Drag with the left button from one screenshot pixel to another", Args: cobra.ExactArgs(4)}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		x1, y1, err := parsePoint(args[0], args[1])
		if err != nil {
			return usage(err)
		}
		x2, y2, err := parsePoint(args[2], args[3])
		if err != nil {
			return usage(err)
		}
		return a.desktopAction(ctx, "term drag", func(ctx context.Context) error { return desktop.Drag(ctx, x1, y1, x2, y2) })
	})
	return cmd
}

// parsePoint reads "x y" and checks they are inside the guest screen.
func parsePoint(xs, ys string) (int, int, error) {
	x, errX := strconv.Atoi(xs)
	y, errY := strconv.Atoi(ys)
	if errX != nil || errY != nil {
		return 0, 0, fmt.Errorf("coordinates must be two integers, got %q %q", xs, ys)
	}
	if err := desktop.CheckPoint(x, y); err != nil {
		return 0, 0, err
	}
	return x, y, nil
}

// desktopAction runs one input action and reports it.
func (a *app) desktopAction(ctx context.Context, name string, fn func(ctx context.Context) error) error {
	if err := a.withDesktop(ctx, name, fn); err != nil {
		return err
	}
	a.out.Emit(name, map[string]any{})
	if !a.out.JSON && !a.out.Quiet {
		a.out.Line("%s %s", a.out.Tick(), name)
	}
	return nil
}

func (a *app) termShot() *cobra.Command {
	var path string
	var open bool
	cmd := &cobra.Command{Use: "shot", Short: "Save a PNG of the Windows screen", Args: cobra.NoArgs}
	cmd.Flags().StringVarP(&path, "output", "o", "", "output file (default ./windows-<timestamp>.png)")
	cmd.Flags().BoolVar(&open, "open", false, "open the PNG when done")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		return a.capture(ctx, "term shot", path, lock.ModeDesktop, open)
	})
	return cmd
}

func (a *app) termClipboard() *cobra.Command {
	cmd := &cobra.Command{Use: "clipboard", Short: "Print the guest clipboard text (clipboard set: put text on it)", Args: cobra.NoArgs}
	cmd.AddCommand(a.clipboardSet())
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		var text string
		err := a.withDesktop(ctx, "term clipboard", func(ctx context.Context) error {
			var clipErr error
			text, clipErr = desktop.Clipboard(ctx)
			return clipErr
		})
		if err != nil {
			return err
		}
		a.out.Emit("term clipboard", map[string]any{"text": text})
		a.out.Line("%s", text)
		return nil
	})
	return cmd
}

func (a *app) termClose() *cobra.Command {
	cmd := &cobra.Command{Use: "close", Short: "Close the terminal window", Args: cobra.NoArgs}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		return a.desktopAction(ctx, "term close", func(ctx context.Context) error { return desktop.Close(ctx) })
	})
	return cmd
}
