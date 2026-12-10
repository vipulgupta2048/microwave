package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/desktop"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
)

// Defaults for UI walks: a tree of the foreground window stays small; a
// search walks the whole desktop, deep.
const (
	treeDepth   = 8
	treeMax     = 400
	searchDepth = 40
	searchMax   = 5000
	findLimit   = 10
	maxWait     = 10 * time.Minute
	// uiWaitDeadline covers the longest --timeout plus a VM start.
	uiWaitDeadline = maxWait + 3*time.Minute
)

// uiFlags are the selection flags shared by the ui commands.
type uiFlags struct {
	search     desktop.Search
	foreground bool
	index      int
}

func addScopeFlags(cmd *cobra.Command, f *uiFlags, depth, max int) {
	scope := &f.search.Scope
	cmd.Flags().StringVar(&scope.Window, "window", "", "only the top-level window whose title contains this")
	cmd.Flags().IntVar(&scope.Depth, "depth", depth, fmt.Sprintf("levels to walk below the start, 0-%d", desktop.MaxDepth))
	cmd.Flags().IntVar(&scope.Max, "max", max, fmt.Sprintf("most elements to walk, 1-%d", desktop.MaxNodes))
	cmd.Flags().BoolVar(&scope.All, "all", false, "keep offscreen elements (skipped by default)")
}

func addQueryFlags(cmd *cobra.Command, f *uiFlags) {
	query := &f.search.Query
	cmd.Flags().StringVar(&query.Role, "role", "", "control type, e.g. button, edit, listitem, menuitem, window")
	cmd.Flags().StringVar(&query.Name, "name", "", "name contains this")
	cmd.Flags().StringVar(&query.ID, "id", "", "automation id contains this")
	cmd.Flags().BoolVar(&query.Exact, "exact", false, "text must match whole (still case-insensitive)")
	cmd.Flags().BoolVar(&f.foreground, "foreground", false, "search only the foreground window (default: the whole desktop)")
	cmd.Flags().BoolVar(&f.search.OCR, "ocr", false, "match on-screen text with OCR instead of UI Automation (apps with no accessibility tree, UAC prompts)")
}

// resolve fills the query text from the arguments and checks the flags.
func (f *uiFlags) resolve(args []string) error {
	f.search.Query.Text = strings.Join(args, " ")
	f.search.Scope.Desktop = !f.foreground
	return f.search.Check()
}

// withAgent runs fn under a lease of mode with the desktop agent ready.
func (a *app) withAgent(ctx context.Context, purpose string, mode lock.Mode, fn func(ctx context.Context) error) error {
	return ops.WithVM(ctx, a.lease(purpose, mode), func(ctx context.Context) error {
		if err := desktop.EnsureAgent(ctx); err != nil {
			return err
		}
		return fn(ctx)
	})
}

func (a *app) termUI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Read the Windows screen as elements (UI Automation, OCR) and act on them by name",
	}
	cmd.AddCommand(a.uiTree(), a.uiFind(), a.uiClick(), a.uiWait(), a.uiOCR())
	return cmd
}

func (a *app) uiTree() *cobra.Command {
	var f uiFlags
	var desktopWide bool
	cmd := &cobra.Command{
		Use:   "tree",
		Short: "Print the UI Automation tree of the foreground window (or --desktop, --window)",
		Args:  cobra.NoArgs,
	}
	addScopeFlags(cmd, &f, treeDepth, treeMax)
	cmd.Flags().BoolVar(&desktopWide, "desktop", false, "the whole desktop: every top-level window")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		scope := f.search.Scope
		scope.Desktop = desktopWide
		if err := desktop.CheckScope(scope); err != nil {
			return usage(err)
		}
		var tree *desktop.Tree
		err := a.withAgent(ctx, "term ui tree", lock.ModeText, func(ctx context.Context) error {
			var walkErr error
			tree, walkErr = desktop.Snapshot(ctx, scope)
			return walkErr
		})
		if err != nil {
			return err
		}
		a.out.Emit("term ui tree", tree)
		if a.out.JSON {
			return nil
		}
		for _, line := range tree.Lines() {
			a.out.Line("%s", line)
		}
		a.out.Hint("%s", treeSummary(tree))
		return nil
	})
	return cmd
}

func treeSummary(t *desktop.Tree) string {
	summary := fmt.Sprintf("%d elements in %dms, foreground %q", t.Count, t.Ms, t.Foreground)
	if t.Truncated {
		summary += "; truncated: raise --max or narrow with --window or --depth"
	}
	return summary
}

func (a *app) uiFind() *cobra.Command {
	var f uiFlags
	var limit int
	cmd := &cobra.Command{
		Use:   "find [text] [flags]",
		Short: "Find elements by name, role or automation id (exit 1 when none match)",
	}
	addQueryFlags(cmd, &f)
	addScopeFlags(cmd, &f, searchDepth, searchMax)
	cmd.Flags().IntVar(&limit, "limit", findLimit, "most matches to print")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		if err := f.resolve(args); err != nil {
			return usage(err)
		}
		if limit < 1 {
			return usagef("--limit %d must be 1 or more", limit)
		}
		var found desktop.Found
		err := a.withAgent(ctx, "term ui find", lock.ModeText, func(ctx context.Context) error {
			var findErr error
			found, findErr = f.search.Run(ctx, limit)
			return findErr
		})
		if err != nil {
			return err
		}
		a.out.EmitResult("term ui find", found.Count > 0, found)
		a.printMatches(found.Matches)
		if found.Count == 0 {
			a.out.Warnf("nothing matches %s", f.search.Query)
			return passthrough(exitFailed)
		}
		return nil
	})
	return cmd
}

// printMatches prints one line per match outside --json.
func (a *app) printMatches(matches any) {
	if a.out.JSON {
		return
	}
	if elements, ok := matches.([]*desktop.Element); ok {
		for _, e := range elements {
			a.out.Line("%s  %s", e.Describe(), a.out.Dim(e.Path))
		}
		return
	}
	hits, _ := matches.([]desktop.OCRMatch)
	for _, m := range hits {
		a.out.Line("%q @%d,%d  %s", m.Text, m.Center.X, m.Center.Y, a.out.Dim(m.Line))
	}
}

func (a *app) uiClick() *cobra.Command {
	var f uiFlags
	var ref, button string
	var mouse, double bool
	cmd := &cobra.Command{
		Use:   "click [text] [flags]",
		Short: "Click an element by name (UI Automation pattern, else the real mouse at its centre)",
	}
	addQueryFlags(cmd, &f)
	addScopeFlags(cmd, &f, searchDepth, searchMax)
	cmd.Flags().IntVar(&f.index, "index", 0, "which match to click, 0 is the best")
	cmd.Flags().StringVar(&ref, "ref", "", "click this element of an earlier tree or find (ref like 12.34) instead of searching")
	cmd.Flags().BoolVar(&mouse, "mouse", false, "always click with the real mouse")
	cmd.Flags().StringVar(&button, "button", "left", "mouse button: "+strings.Join(desktop.Buttons, "|"))
	cmd.Flags().BoolVar(&double, "double", false, "double-click with the real mouse")
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		if err := desktop.CheckButton(button); err != nil {
			return usage(err)
		}
		opts := desktop.ClickOpts{Mouse: mouse, Button: button, Double: double}
		if ref != "" {
			if _, _, err := desktop.ParseRef(ref); err != nil {
				return usage(err)
			}
			return a.clickRef(ctx, ref, opts)
		}
		if err := f.resolve(args); err != nil {
			return usage(err)
		}
		if f.index < 0 {
			return usagef("--index %d must be 0 or more", f.index)
		}
		var clicked desktop.Clicked
		err := a.withAgent(ctx, "term ui click", lock.ModeDesktop, func(ctx context.Context) error {
			var clickErr error
			clicked, clickErr = f.search.Click(ctx, f.index, opts)
			return clickErr
		})
		if err != nil {
			return err
		}
		a.reportClick(clicked)
		return nil
	})
	return cmd
}

func (a *app) clickRef(ctx context.Context, ref string, opts desktop.ClickOpts) error {
	var result desktop.ClickResult
	err := a.withAgent(ctx, "term ui click", lock.ModeDesktop, func(ctx context.Context) error {
		var clickErr error
		result, clickErr = desktop.ClickElement(ctx, ref, opts)
		return clickErr
	})
	if err != nil {
		return err
	}
	a.reportClick(desktop.Clicked{ClickResult: result, Label: "ref " + ref})
	return nil
}

func (a *app) reportClick(clicked desktop.Clicked) {
	a.out.Emit("term ui click", clicked)
	if a.out.JSON || a.out.Quiet {
		return
	}
	how := clicked.Method
	if clicked.Point != nil {
		how = fmt.Sprintf("mouse at %d,%d", clicked.Point.X, clicked.Point.Y)
	}
	if clicked.Returned != nil && !*clicked.Returned {
		how += " (sent; the app has not returned yet, a dialog may be open)"
	}
	a.out.Line("%s clicked %s by %s", a.out.Tick(), clicked.Label, how)
}

func (a *app) uiWait() *cobra.Command {
	var f uiFlags
	var timeout time.Duration
	var gone bool
	cmd := &cobra.Command{
		Use:   "wait [text] [flags]",
		Short: "Wait until an element appears (or with --gone, disappears); exit 1 on timeout",
	}
	addQueryFlags(cmd, &f)
	addScopeFlags(cmd, &f, searchDepth, searchMax)
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "give up after this long (at most 10m)")
	cmd.Flags().BoolVar(&gone, "gone", false, "wait until nothing matches")
	cmd.RunE = a.run(uiWaitDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		if err := f.resolve(args); err != nil {
			return usage(err)
		}
		if timeout <= 0 || timeout > maxWait {
			return usagef("--timeout %s must be more than 0 and at most %s", timeout, maxWait)
		}
		var waited desktop.Waited
		err := a.withAgent(ctx, "term ui wait", lock.ModeText, func(ctx context.Context) error {
			var waitErr error
			waited, waitErr = f.search.Wait(ctx, timeout, gone)
			return waitErr
		})
		if err != nil {
			return err
		}
		a.out.EmitResult("term ui wait", waited.Met, waited)
		if !waited.Met {
			a.out.Warnf("%s: %s after %s", f.search.Query, waitState(gone, false), timeout)
			return passthrough(exitFailed)
		}
		a.printMatches(waited.Matches)
		if !a.out.JSON && !a.out.Quiet {
			a.out.Line("%s %s after %dms", a.out.Tick(), waitState(gone, true), waited.Ms)
		}
		return nil
	})
	return cmd
}

// waitState words a wait's outcome.
func waitState(gone, met bool) string {
	if gone && met {
		return "gone"
	}
	if gone {
		return "still there"
	}
	if met {
		return "found"
	}
	return "still missing"
}

func (a *app) uiOCR() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ocr",
		Short: "Read the text on screen with Windows' OCR: lines and words with boxes in screenshot pixels",
		Args:  cobra.NoArgs,
	}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		var result desktop.OCRResult
		err := a.withAgent(ctx, "term ui ocr", lock.ModeText, func(ctx context.Context) error {
			var ocrErr error
			result, ocrErr = desktop.OCR(ctx)
			return ocrErr
		})
		if err != nil {
			return err
		}
		a.out.Emit("term ui ocr", result)
		if a.out.JSON {
			return nil
		}
		for _, line := range result.Lines {
			a.out.Line("%4d,%-4d %s", line.Bounds.X, line.Bounds.Y, line.Text)
		}
		return nil
	})
	return cmd
}

// ---- clipboard set ----

// maxClipboard caps what `clipboard set` sends (it travels as a file).
const maxClipboard = 1 << 20

func (a *app) clipboardSet() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set [text]",
		Short: "Put text on the Windows clipboard (from the arguments, or stdin when none)",
	}
	cmd.RunE = a.run(termDeadline, func(ctx context.Context, cmd *cobra.Command, args []string) error {
		text, err := clipboardText(args, cmd.InOrStdin())
		if err != nil {
			return usage(err)
		}
		err = a.withAgent(ctx, "term clipboard set", lock.ModeDesktop, func(ctx context.Context) error {
			return desktop.ClipboardSet(ctx, text)
		})
		if err != nil {
			return err
		}
		a.out.Emit("term clipboard set", map[string]any{"chars": len([]rune(text))})
		if !a.out.JSON && !a.out.Quiet {
			a.out.Line("%s %d characters on the Windows clipboard", a.out.Tick(), len([]rune(text)))
		}
		return nil
	})
	return cmd
}

// clipboardText is the arguments joined by spaces, or stdin when there are
// none.
func clipboardText(args []string, stdin io.Reader) (string, error) {
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	if file, ok := stdin.(*os.File); ok && isTerminal(file) {
		return "", errors.New("give the text as an argument or pipe it on stdin")
	}
	data, err := io.ReadAll(io.LimitReader(stdin, maxClipboard+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxClipboard {
		return "", fmt.Errorf("clipboard text is over %d bytes", maxClipboard)
	}
	return string(data), nil
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
