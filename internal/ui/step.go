package ui

import (
	"fmt"
	"sync"
	"time"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const (
	labelWidth = 20
	stepTick   = 80 * time.Millisecond
)

// StepRow is a finished step for list output.
type StepRow struct {
	Label, Detail string
	D             time.Duration
}

// Step is one unit of work with a live spinner and elapsed timer on stderr
// (only when stderr is a TTY). Elapsed time is shown, never an estimate.
type Step struct {
	o     *Out
	start time.Time

	mu    sync.Mutex
	label string
	stop  chan struct{}
	wg    sync.WaitGroup
	ended bool
}

// Step starts a step. In pipes nothing is printed until Done or Fail, which
// then print one plain line.
func (o *Out) Step(label string) *Step {
	s := &Step{o: o, label: label, start: time.Now(), stop: make(chan struct{})}
	if o.JSON || o.Quiet || !o.Live {
		return s
	}
	s.wg.Add(1)
	go s.spin()
	return s
}

// SetLabel changes the live label (for example as phases advance).
func (s *Step) SetLabel(label string) {
	s.mu.Lock()
	s.label = label
	s.mu.Unlock()
}

// spin redraws the spinner line until stopped.
func (s *Step) spin() {
	defer s.wg.Done()
	ticker := time.NewTicker(stepTick)
	defer ticker.Stop()
	for frame := 0; ; frame++ {
		s.draw(frame)
		select {
		case <-s.stop:
			return
		case <-ticker.C:
		}
	}
}

func (s *Step) draw(frame int) {
	s.mu.Lock()
	label := s.label
	s.mu.Unlock()
	p := s.o.err()
	spinner := p.paint(kindAccent, spinnerFrames[frame%len(spinnerFrames)])
	fmt.Fprintf(s.o.Err, "\r\x1b[2K  %s %s %s", spinner, pad(label, labelWidth),
		p.paint(kindDim, Duration(time.Since(s.start))))
}

// end stops the spinner and erases its line; false if already ended.
func (s *Step) end() bool {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return false
	}
	s.ended = true
	s.mu.Unlock()
	close(s.stop)
	s.wg.Wait()
	if s.o.Live && !s.o.JSON && !s.o.Quiet {
		fmt.Fprint(s.o.Err, "\r\x1b[2K")
	}
	return true
}

// Stop ends the step silently.
func (s *Step) Stop() { s.end() }

// Done ends the step with a green check, the label, its timing and detail.
// It returns the elapsed time.
func (s *Step) Done(detail string) time.Duration {
	elapsed := time.Since(s.start)
	if s.end() {
		s.mu.Lock()
		label := s.label
		s.mu.Unlock()
		s.o.StepDone(StepRow{Label: label, Detail: detail, D: elapsed})
	}
	return elapsed
}

// Fail ends the step with a red cross; the caller then prints the error.
func (s *Step) Fail(err error) {
	if !s.end() || s.o.JSON || s.o.Quiet {
		return
	}
	p := s.o.err()
	s.mu.Lock()
	label := s.label
	s.mu.Unlock()
	line := fmt.Sprintf("  %s %s %s", p.paint(kindFail, s.o.glyphs().fail),
		pad(label, labelWidth), p.paint(kindDim, Duration(time.Since(s.start))))
	fmt.Fprintln(s.o.Err, line)
}

// StepDone prints one finished step line on stderr:
//
//	✓ restore              3.4s  warm state loaded
func (o *Out) StepDone(row StepRow) {
	if o.JSON || o.Quiet {
		return
	}
	p := o.err()
	detail := ""
	if row.Detail != "" {
		detail = "  " + p.paint(kindDim, row.Detail)
	}
	fmt.Fprintf(o.Err, "  %s %s %s%s\n", p.paint(kindOK, o.glyphs().ok),
		pad(row.Label, labelWidth), pad(Duration(row.D), 6), detail)
}

// Steps prints a finished step list, then a blank line when attached to a
// terminal so the receipt on stdout breathes.
func (o *Out) Steps(rows []StepRow) {
	for _, row := range rows {
		o.StepDone(row)
	}
	if o.Live && len(rows) > 0 {
		fmt.Fprintln(o.Err)
	}
}
