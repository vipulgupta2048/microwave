package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/shell"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// maxMedianRound is the budget: a median up -> exec -> down round above it
// fails the benchmark.
const maxMedianRound = 60 * time.Second

// perRoundDeadline sizes the hard deadline of a whole bench run.
const perRoundDeadline = 3 * time.Minute

// round is the timing of one up -> exec -> down cycle.
type round struct{ Up, Exec, Down time.Duration }

// Total is the whole round.
func (r round) Total() time.Duration { return r.Up + r.Exec + r.Down }

// stats summarises one phase across rounds.
type stats struct{ Median, P95, Max time.Duration }

// summarize computes median, nearest-rank p95 and max; empty input is zero.
func summarize(values []time.Duration) stats {
	if len(values) == 0 {
		return stats{}
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	n := len(sorted)
	median := sorted[n/2]
	if n%2 == 0 {
		median = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	rank := (95*n + 99) / 100 // ceil(0.95 n)
	return stats{Median: median, P95: sorted[max(rank-1, 0)], Max: sorted[n-1]}
}

// benchReport is the aggregate of a run.
type benchReport struct {
	Rounds   []round
	Leftover []int
}

// phases extracts one phase's durations.
func (b benchReport) phases(pick func(round) time.Duration) []time.Duration {
	values := make([]time.Duration, len(b.Rounds))
	for i, r := range b.Rounds {
		values[i] = pick(r)
	}
	return values
}

// verdict returns the failure reason, or "" when the run passes.
func (b benchReport) verdict() string {
	total := summarize(b.phases(round.Total))
	switch {
	case len(b.Leftover) > 0:
		return "QEMU processes survived teardown: " + joinInts(b.Leftover)
	case total.Median > maxMedianRound:
		return fmt.Sprintf("median round %s is over the %s budget", ui.Duration(total.Median), ui.Duration(maxMedianRound))
	}
	return ""
}

func (a *app) benchCmd() *cobra.Command {
	var rounds int
	cmd := &cobra.Command{
		Use:   "bench",
		Short: "Time N x (up, exec ver, down); fails if slow or QEMU is left behind",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().IntVarP(&rounds, "rounds", "n", 10, "number of rounds")
	cmd.RunE = a.run(0, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		if rounds < 1 {
			return usagef("-n must be at least 1")
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(rounds)*perRoundDeadline+time.Minute)
		defer cancel()
		return a.bench(ctx, rounds)
	})
	return cmd
}

// bench runs the rounds alone (admin lease) and reports the statistics.
func (a *app) bench(ctx context.Context, rounds int) error {
	if err := ops.RequireImage(); err != nil {
		return usage(err)
	}
	if vm.Running() {
		return usage(ui.Explain("Windows is running", "bench needs the VM to itself", brand.Name+" down"))
	}
	release, err := lock.Acquire(ctx, lock.AcquireOpts{Purpose: "bench", Mode: lock.ModeAdmin})
	if err != nil {
		return err
	}
	defer release(nil)

	var report benchReport
	for i := 1; i <= rounds; i++ {
		step := a.out.Step(fmt.Sprintf("round %d/%d", i, rounds))
		r, leftover, err := a.benchRound(ctx)
		if err != nil {
			step.Fail(err)
			ops.TearDown()
			return err
		}
		step.Done(fmt.Sprintf("up %s · exec %s · down %s", ui.Duration(r.Up), ui.Duration(r.Exec), ui.Duration(r.Down)))
		report.Rounds = append(report.Rounds, r)
		report.Leftover = append(report.Leftover, leftover...)
	}
	return a.benchReport(report)
}

// benchRound is one up -> exec cmd -- ver -> down cycle.
func (a *app) benchRound(ctx context.Context) (round, []int, error) {
	var r round
	start := time.Now()
	if _, err := vm.Up(ctx, vm.UpOptions{}); err != nil {
		return r, nil, fmt.Errorf("up: %w", err)
	}
	r.Up = time.Since(start)
	start = time.Now()
	code, err := shell.Exec(ctx, "cmd", "ver", shell.ExecOpts{Stdout: io.Discard, Stderr: io.Discard, Timeout: config.Scaled(time.Minute)})
	if err != nil || code != 0 {
		return r, nil, fmt.Errorf("exec ver: exit %d: %v", code, err)
	}
	r.Exec = time.Since(start)
	start = time.Now()
	down, err := vm.Down(ctx)
	if err != nil {
		return r, nil, fmt.Errorf("down: %w", err)
	}
	r.Down = time.Since(start)
	leftover := append(down.Leftover, vm.FindOurQEMUPids()...)
	slices.Sort(leftover)
	return r, slices.Compact(leftover), nil
}

// benchPayload is the JSON shape of `bench`.
type benchPayload struct {
	Rounds int                `json:"rounds"`
	Phases map[string]statsMs `json:"phases"`
	Passed bool               `json:"passed"`
	Reason string             `json:"reason,omitempty"`
}

type statsMs struct {
	MedianMs, P95Ms, MaxMs int64
}

func toMs(s stats) statsMs {
	return statsMs{s.Median.Milliseconds(), s.P95.Milliseconds(), s.Max.Milliseconds()}
}

// benchTable rows: phase, median, p95, max.
func (b benchReport) benchRows() [][]string {
	picks := []struct {
		name string
		fn   func(round) time.Duration
	}{
		{"up", func(r round) time.Duration { return r.Up }},
		{"exec", func(r round) time.Duration { return r.Exec }},
		{"down", func(r round) time.Duration { return r.Down }},
		{"round", round.Total},
	}
	rows := make([][]string, len(picks))
	for i, pick := range picks {
		s := summarize(b.phases(pick.fn))
		rows[i] = []string{pick.name, ui.Duration(s.Median), ui.Duration(s.P95), ui.Duration(s.Max)}
	}
	return rows
}

// benchReport prints the table and the verdict; a failure exits 1.
func (a *app) benchReport(b benchReport) error {
	reason := b.verdict()
	payload := benchPayload{Rounds: len(b.Rounds), Phases: map[string]statsMs{
		"up":    toMs(summarize(b.phases(func(r round) time.Duration { return r.Up }))),
		"exec":  toMs(summarize(b.phases(func(r round) time.Duration { return r.Exec }))),
		"down":  toMs(summarize(b.phases(func(r round) time.Duration { return r.Down }))),
		"round": toMs(summarize(b.phases(round.Total))),
	}, Passed: reason == "", Reason: reason}
	a.out.EmitResult("bench", reason == "", payload)
	if !a.out.JSON {
		a.out.Table([]string{"PHASE", "MEDIAN", "P95", "MAX"}, b.benchRows())
		a.out.Line("")
	}
	if reason != "" {
		return &exitError{code: exitFailed, silent: a.out.JSON, err: ui.Explain("bench failed", reason, brand.Name+" status")}
	}
	total := summarize(b.phases(round.Total))
	a.out.Receipt(fmt.Sprintf("%d rounds, median %s", len(b.Rounds), ui.Duration(total.Median)), nil, "")
	return nil
}
