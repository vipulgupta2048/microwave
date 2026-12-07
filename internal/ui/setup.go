package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// SetupWork is the long build. It reports progress through report and must
// return when ctx is cancelled.
type SetupWork func(ctx context.Context, report func(Progress)) error

// RunSetup runs work with the live phase view when stderr is a TTY, and with
// plain line-per-phase output otherwise. phases is the expected order; steps
// the work reports that are not listed are appended as they appear.
func RunSetup(ctx context.Context, o *Out, phases []string, work SetupWork) error {
	if o.JSON || o.Quiet || !o.Live {
		return runPlain(ctx, o, phases, work)
	}
	return runLive(ctx, o, phases, work)
}

// runPlain prints one line per finished phase and a line per 10% of bytes.
func runPlain(ctx context.Context, o *Out, phases []string, work SetupWork) error {
	t := newTracker(phases, time.Now())
	lastDecile := map[string]int64{}
	report := func(e Progress) {
		before := t.active()
		t.apply(e, time.Now())
		if before != nil && before.state == phaseDone {
			o.StepDone(StepRow{Label: before.name, D: before.elapsed})
		}
		if e.Total > 0 && !o.Quiet && !o.JSON {
			decile := e.Done * 10 / e.Total
			if decile > lastDecile[e.Step] {
				lastDecile[e.Step] = decile
				o.Hint("%s %d%%  %s / %s", e.Step, decile*10, Bytes(e.Done), Bytes(e.Total))
			}
		}
	}
	err := work(ctx, report)
	last := t.active()
	t.finish(err, time.Now())
	if last != nil && err == nil {
		o.StepDone(StepRow{Label: last.name, D: last.elapsed})
	}
	return err
}

// runLive hosts the bubbletea model on stderr.
func runLive(ctx context.Context, o *Out, phases []string, work SetupWork) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := &setupModel{t: newTracker(phases, time.Now()), pal: o.err(), g: o.glyphs(), cancel: cancel}
	prog := tea.NewProgram(m, tea.WithOutput(o.Err), tea.WithContext(ctx))
	errc := make(chan error, 1)
	go func() {
		err := work(ctx, func(e Progress) { prog.Send(progressMsg(e)) })
		prog.Send(doneMsg{err})
		errc <- err
	}()
	if _, err := prog.Run(); err != nil && ctx.Err() == nil {
		cancel()
		<-errc
		return err
	}
	cancel()
	return <-errc
}

type (
	progressMsg Progress
	doneMsg     struct{ err error }
	tickMsg     time.Time
)

// setupModel is the bubbletea model of the build screen.
type setupModel struct {
	t      *tracker
	pal    palette
	g      glyphs
	tick   int
	cancel context.CancelFunc
}

func tickCmd() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *setupModel) Init() tea.Cmd { return tickCmd() }

func (m *setupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		m.t.now = time.Time(msg)
		m.tick++
		return m, tickCmd()
	case progressMsg:
		m.t.apply(Progress(msg), time.Now())
	case doneMsg:
		m.t.finish(msg.err, time.Now())
		return m, tea.Quit
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			m.cancel()
		}
	}
	return m, nil
}

func (m *setupModel) View() tea.View { return tea.NewView(m.render()) }

// render draws the screen from the current state; pure given the tracker.
func (m *setupModel) render() string {
	return renderSetup(m.t, m.pal, m.g, m.tick)
}

// renderSetup draws the phase list, the byte bar, the last log line and the
// latest frame path. Only elapsed times are shown, never an estimate.
func renderSetup(t *tracker, p palette, g glyphs, tick int) string {
	var b strings.Builder
	title := p.paint(kindAccent, g.mark) + " " + p.paint(kindBold, "Building the Windows image")
	elapsed := p.paint(kindDim, Duration(t.now.Sub(t.started)))
	fmt.Fprintf(&b, "%s  %s\n\n", title, elapsed)
	for _, ph := range t.phases {
		b.WriteString(renderPhase(ph, t.now, p, g, tick))
	}
	if t.log != "" {
		fmt.Fprintf(&b, "\n  %s %s\n", p.paint(kindDim, "log"), clip(t.log, 70))
	}
	if t.frame != "" {
		fmt.Fprintf(&b, "  %s %s\n", p.paint(kindDim, "screen"), t.frame)
	}
	return b.String()
}

func renderPhase(ph *phase, now time.Time, p palette, g glyphs, tick int) string {
	var mark, timing string
	switch ph.state {
	case phaseDone:
		mark, timing = p.paint(kindOK, g.ok), Duration(ph.elapsed)
	case phaseFailed:
		mark, timing = p.paint(kindFail, g.fail), Duration(ph.elapsed)
	case phaseActive:
		mark, timing = p.paint(kindAccent, spinnerFrames[tick%len(spinnerFrames)]), Duration(now.Sub(ph.started))
	default:
		mark = p.paint(kindDim, "·")
	}
	line := fmt.Sprintf("  %s %s %s\n", mark, pad(ph.name, labelWidth), p.paint(kindDim, timing))
	if ph.state == phaseActive && ph.total > 0 {
		line += "    " + renderBar(ph, now, p) + "\n"
	}
	return line
}

// renderBar draws "████░░░░ 42%  1.2 GB / 4.7 GB  38.2 MB/s".
func renderBar(ph *phase, now time.Time, p palette) string {
	const width = 24
	ratio := float64(ph.done) / float64(ph.total)
	ratio = min(max(ratio, 0), 1)
	filled := int(ratio * width)
	bar := p.paint(kindAccent, strings.Repeat("█", filled)) + p.paint(kindDim, strings.Repeat("░", width-filled))
	return fmt.Sprintf("%s %3d%%  %s / %s  %s", bar, int(ratio*100),
		Bytes(ph.done), Bytes(ph.total), ph.rate(now))
}

// clip shortens s to n display columns with an ellipsis.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if lipgloss.Width(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n-1]) + "…"
}
