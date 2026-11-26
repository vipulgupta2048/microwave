// Package ui is the whole user-facing surface: styles, spinners, receipts,
// tables, errors and the one-JSON-object-per-command mode. Results go to
// stdout; anything transient or decorative (spinners, step lists, hints)
// goes to stderr so pipes and agents see clean data.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/vipulgupta2048/microwave/internal/brand"
)

// noColorVar is the product-specific switch, e.g. MICROWAVE_NO_COLOR.
const noColorVar = brand.EnvPrefix + "NO_COLOR"

// SchemaVersion is the version of the --json envelope.
const SchemaVersion = 1

// Out is the single output sink of a command.
type Out struct {
	JSON, Quiet, Color bool
	W, Err             io.Writer

	// Live allows spinners and in-place redraws: stderr is a TTY, and neither
	// --json nor --quiet is set.
	Live bool
	// Command names the running command in JSON envelopes.
	Command string
	// ASCII swaps unicode glyphs for plain ones (TERM=dumb).
	ASCII bool

	errColor bool
	light    bool
	profile  colorprofile.Profile
}

// New builds an Out for the process: colour and spinners are decided per
// stream from the TTY state and the NO_COLOR / TERM=dumb conventions.
func New(json, quiet bool) *Out {
	wanted := colorWanted(os.Getenv)
	outPal := newPalette(os.Stdout, wanted)
	errPal := newPalette(os.Stderr, wanted)
	return &Out{
		JSON: json, Quiet: quiet,
		W: os.Stdout, Err: os.Stderr,
		Color:    outPal.on,
		errColor: errPal.on,
		light:    errPal.light || outPal.light,
		profile:  errPal.profile,
		Live:     isTTY(os.Stderr) && !json && !quiet && os.Getenv("TERM") != "dumb",
		ASCII:    os.Getenv("TERM") == "dumb",
	}
}

// DisableColor forces plain output (the --no-color flag).
func (o *Out) DisableColor() {
	o.Color, o.errColor = false, false
}

func isTTY(f *os.File) bool {
	return f != nil && term.IsTerminal(f.Fd())
}

// Width is the terminal width of stderr, falling back to 80.
func Width() int {
	width, _, err := term.GetSize(os.Stderr.Fd())
	if err != nil || width < 40 {
		return 80
	}
	return width
}

// out and err are the palettes of the two streams.
func (o *Out) out() palette {
	return palette{on: o.Color, light: o.light, profile: o.profile}
}

func (o *Out) err() palette {
	return palette{on: o.errColor, light: o.light, profile: o.profile}
}

// glyphs are the status marks, with ASCII fallbacks.
type glyphs struct{ mark, ok, fail, warn, dot, off, arrow string }

func (o *Out) glyphs() glyphs {
	if o.ASCII {
		return glyphs{"[W]", "ok", "x", "!", "*", "o", "->"}
	}
	return glyphs{"⊞", "✓", "✗", "!", "●", "○", "→"}
}

// Mark is the brand glyph, painted for stdout.
func (o *Out) Mark() string { return o.out().paint(kindAccent, o.glyphs().mark) }

// Dim, OK, Fail, Warn and Accent paint text for stdout.
func (o *Out) Dim(s string) string    { return o.out().paint(kindDim, s) }
func (o *Out) OK(s string) string     { return o.out().paint(kindOK, s) }
func (o *Out) Fail(s string) string   { return o.out().paint(kindFail, s) }
func (o *Out) Warn(s string) string   { return o.out().paint(kindWarn, s) }
func (o *Out) Accent(s string) string { return o.out().paint(kindAccent, s) }

// Dot is a status dot: green when on, dim when off.
func (o *Out) Dot(on bool) string {
	g := o.glyphs()
	if on {
		return o.OK(g.dot)
	}
	return o.Dim(g.off)
}

// Line prints one plain result line on stdout (not in JSON mode).
func (o *Out) Line(format string, args ...any) {
	if o.JSON {
		return
	}
	fmt.Fprintf(o.W, format+"\n", args...)
}

// Hint prints a dim note on stderr; hidden by --quiet and --json.
func (o *Out) Hint(format string, args ...any) {
	if o.JSON || o.Quiet {
		return
	}
	fmt.Fprintln(o.Err, o.err().paint(kindDim, "  "+fmt.Sprintf(format, args...)))
}

// Warnf prints a warning on stderr; hidden only in JSON mode.
func (o *Out) Warnf(format string, args ...any) {
	if o.JSON {
		return
	}
	g := o.glyphs()
	fmt.Fprintln(o.Err, o.err().paint(kindWarn, g.warn)+" "+fmt.Sprintf(format, args...))
}

// Receipt prints the one-line success with the big number, aligned
// key/value rows and a dim "next:" hint, e.g.
//
//	⊞ Windows ready in 6.2s
//	  ssh   127.0.0.1:42122
//
//	  next: microwave exec -- ver
func (o *Out) Receipt(title string, rows [][2]string, next string) {
	if o.JSON || o.Quiet {
		return
	}
	p := o.out()
	fmt.Fprintf(o.W, "%s %s\n", p.paint(kindAccent, o.glyphs().mark), p.paint(kindBold, title))
	keyWidth := 0
	for _, row := range rows {
		keyWidth = max(keyWidth, lipgloss.Width(row[0]))
	}
	for _, row := range rows {
		fmt.Fprintf(o.W, "  %s  %s\n", p.paint(kindDim, pad(row[0], keyWidth)), row[1])
	}
	if next != "" {
		fmt.Fprintf(o.W, "\n  %s\n", p.paint(kindDim, "next: "+next))
	}
}

// Table prints aligned columns with dim headers. Cells may contain styled
// text; widths are measured without escape codes.
func (o *Out) Table(headers []string, rows [][]string) {
	if o.JSON {
		return
	}
	p := o.out()
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = lipgloss.Width(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if i < len(widths) {
				widths[i] = max(widths[i], lipgloss.Width(cell))
			}
		}
	}
	head := make([]string, len(headers))
	for i, h := range headers {
		head[i] = p.paint(kindDim, pad(h, widths[i]))
	}
	fmt.Fprintln(o.W, "  "+strings.TrimRight(strings.Join(head, "  "), " "))
	for _, row := range rows {
		cells := make([]string, len(headers))
		for i := range headers {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			cells[i] = pad(cell, widths[i])
		}
		fmt.Fprintln(o.W, "  "+strings.TrimRight(strings.Join(cells, "  "), " "))
	}
}

// pad right-pads s with spaces to width, measuring display width.
func pad(s string, width int) string {
	gap := width - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

// Tick and Cross are the painted success and failure marks for stdout.
func (o *Out) Tick() string  { return o.OK(o.glyphs().ok) }
func (o *Out) Cross() string { return o.Fail(o.glyphs().fail) }
