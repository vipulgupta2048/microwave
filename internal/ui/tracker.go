package ui

import "time"

// Progress is one update from long-running work. It mirrors the image
// package's event so the CLI can forward events without this package
// depending on the engine.
type Progress struct {
	Step, Detail string
	// Done and Total count bytes when Total > 0 (downloads, hashing).
	Done, Total int64
	// Frame is the path of the latest guest screen capture, if any.
	Frame string
}

type phaseState int

const (
	phasePending phaseState = iota
	phaseActive
	phaseDone
	phaseFailed
)

// phase is one row of the phase list.
type phase struct {
	name    string
	state   phaseState
	started time.Time
	elapsed time.Duration

	// byte progress of the active phase
	done, total, firstDone int64
	barStart               time.Time
}

// tracker is the pure state behind the setup views: which phase is active,
// how long each took, byte progress, the last log line and the latest frame.
// Time is passed in, so tests are deterministic.
type tracker struct {
	phases  []*phase
	started time.Time
	now     time.Time
	log     string
	frame   string
	failed  error
}

func newTracker(names []string, now time.Time) *tracker {
	t := &tracker{started: now, now: now}
	for _, name := range names {
		t.phases = append(t.phases, &phase{name: name})
	}
	return t
}

// find returns the named phase, appending it when unknown.
func (t *tracker) find(name string) *phase {
	for _, p := range t.phases {
		if p.name == name {
			return p
		}
	}
	p := &phase{name: name}
	t.phases = append(t.phases, p)
	return p
}

// active returns the phase currently running, or nil.
func (t *tracker) active() *phase {
	for _, p := range t.phases {
		if p.state == phaseActive {
			return p
		}
	}
	return nil
}

// finishActive closes the running phase with the given end state.
func (t *tracker) finishActive(state phaseState, now time.Time) {
	p := t.active()
	if p == nil {
		return
	}
	p.state = state
	p.elapsed = now.Sub(p.started)
}

// apply folds one progress event into the state.
func (t *tracker) apply(e Progress, now time.Time) {
	t.now = now
	if e.Detail != "" {
		t.log = e.Detail
	}
	if e.Frame != "" {
		t.frame = e.Frame
	}
	if e.Step == "" {
		return
	}
	p := t.find(e.Step)
	if p.state != phaseActive {
		t.finishActive(phaseDone, now)
		p.state, p.started = phaseActive, now
	}
	if e.Total <= 0 {
		p.total = 0
		return
	}
	if p.barStart.IsZero() {
		p.barStart, p.firstDone = now, e.Done
	}
	p.done, p.total = e.Done, e.Total
}

// finish closes the last phase; a non-nil err marks it failed.
func (t *tracker) finish(err error, now time.Time) {
	t.now = now
	t.failed = err
	if err != nil {
		t.finishActive(phaseFailed, now)
		return
	}
	t.finishActive(phaseDone, now)
}

// rate is the average transfer rate of the active phase since its bar began.
func (p *phase) rate(now time.Time) string {
	if p.barStart.IsZero() {
		return "-"
	}
	return Rate(p.done-p.firstDone, now.Sub(p.barStart))
}
