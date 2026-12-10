package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/share"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// Default hard deadlines per command.
const (
	upDeadline    = 3 * time.Minute
	downDeadline  = 2 * time.Minute
	quickDeadline = 30 * time.Second
	copyDeadline  = 15 * time.Minute
	termDeadline  = 2 * time.Minute
	shellDeadline = 4 * time.Hour // the VM's own lifetime cap
	setupDeadline = 4 * time.Hour
)

// phaseLabel is the live label while a phase runs; OnPhase reports a phase
// as finished, so the label advances to the one after it.
// coldPhaseLabel replaces phaseLabel for `up --cold`.
var coldPhaseLabel = map[vm.Phase]string{
	"":              "preparing",
	vm.PhasePrepare: "booting Windows",
	vm.PhaseRestore: "booting Windows",
	vm.PhaseSSH:     "ready",
	vm.PhaseClock:   "ready",
}

var phaseLabel = map[vm.Phase]string{
	"":              "preparing",
	vm.PhasePrepare: "restoring warm state",
	vm.PhaseRestore: "waiting for ssh",
	vm.PhaseSSH:     "syncing clock",
	vm.PhaseClock:   "ready",
}

func ms(v int64) time.Duration { return time.Duration(max(v, 0)) * time.Millisecond }

// upSteps splits the cumulative *Ms fields of vm.Ready into per-phase rows.
func upSteps(r vm.Ready) []ui.StepRow {
	clock := "not synced"
	if r.ClockSynced {
		clock = "synced"
	}
	ssh := "ssh ready"
	if r.SSHMaster {
		ssh = "ssh ready, shared connection"
	}
	if r.Cold {
		// No saved state: QEMU starts, Windows boots from disk with the real
		// clock, so there is no restore and no clock step.
		rows := []ui.StepRow{
			{Label: "prepare", Detail: "throwaway overlay", D: ms(r.PrepareMs)},
			{Label: "boot", Detail: "cold boot from disk", D: ms(r.SSHReadyMs - r.PrepareMs)},
			{Label: "ssh", Detail: ssh, D: ms(r.TotalMs - r.SSHReadyMs - r.ShareMs)},
		}
		return withShareRow(rows, r)
	}
	rows := []ui.StepRow{
		{Label: "prepare", Detail: "throwaway overlay", D: ms(r.PrepareMs)},
		{Label: "restore", Detail: "warm state loaded", D: ms(r.RestoreMs - r.PrepareMs)},
		{Label: "ssh", Detail: ssh, D: ms(r.SSHReadyMs - r.RestoreMs)},
		{Label: "clock", Detail: clock, D: ms(r.TotalMs - r.SSHReadyMs - r.ShareMs)},
	}
	return withShareRow(rows, r)
}

// withShareRow appends the share step when folders were mapped.
func withShareRow(rows []ui.StepRow, r vm.Ready) []ui.StepRow {
	if len(r.Shares) > 0 {
		rows = append(rows, ui.StepRow{Label: "share", Detail: fmt.Sprintf("%d folder(s) mapped", len(r.Shares)), D: ms(r.ShareMs)})
	}
	return rows
}

// shareLine is "<mac folder> -> <guest target> (read-only)".
func shareLine(s share.Spec) string {
	line := fmt.Sprintf("%s -> %s", s.Dir, s.Target())
	if s.ReadOnly {
		line += " (read-only)"
	}
	return line
}

// readyPayload is the stable JSON shape of a started VM.
type readyPayload struct {
	Host        string       `json:"host"`
	SSHPort     int          `json:"sshPort"`
	User        string       `json:"user"`
	VNCPort     int          `json:"vncPort,omitempty"`
	Shares      []share.Spec `json:"shares,omitempty"`
	PrepareMs   int64        `json:"prepareMs"`
	RestoreMs   int64        `json:"restoreMs"`
	SSHReadyMs  int64        `json:"sshReadyMs"`
	TotalMs     int64        `json:"totalMs"`
	ClockSynced bool         `json:"clockSynced"`
	Reused      bool         `json:"reused,omitempty"`
}

func newReadyPayload(r vm.Ready, reused bool) readyPayload {
	return readyPayload{
		Host: "127.0.0.1", SSHPort: r.SSHPort, User: config.VM().User, VNCPort: r.VNCPort,
		PrepareMs: r.PrepareMs, RestoreMs: r.RestoreMs - r.PrepareMs,
		SSHReadyMs: r.SSHReadyMs - r.RestoreMs, TotalMs: r.TotalMs,
		ClockSynced: r.ClockSynced, Reused: reused, Shares: r.Shares,
	}
}

// upReceipt prints the success receipt for a started (or already running) VM.
func (a *app) upReceipt(r vm.Ready, reused bool) {
	title := "Windows ready in " + ui.Duration(time.Duration(r.TotalMs)*time.Millisecond)
	if reused {
		title = "Windows is already running"
	}
	rows := [][2]string{{"ssh", fmt.Sprintf("127.0.0.1:%d  user %s", r.SSHPort, config.VM().User)}}
	if r.VNCPort > 0 {
		rows = append(rows, [2]string{"vnc", fmt.Sprintf("127.0.0.1:%d  (open it with: %s vnc)", r.VNCPort, brand.Name)})
	}
	for _, spec := range r.Shares {
		rows = append(rows, [2]string{"share", shareLine(spec)})
	}
	rows = append(rows, [2]string{"mcp", brand.Name + " mcp"})
	a.out.Receipt(title, rows, fmt.Sprintf(`%s exec -- ver`, brand.Name))
}

func (a *app) upCmd() *cobra.Command {
	var (
		opts             vm.UpOptions
		shares, sharesRO []string
	)
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start Windows from the saved warm state (about 2-3 s)",
		Args:  cobra.NoArgs,
		Example: "  " + brand.Name + " up --share ./project            # shows up as Z: in Windows\n" +
			"  " + brand.Name + " up --share ./src:Y: --share-ro '~/docs:C:\\docs'",
	}
	flags := cmd.Flags()
	flags.BoolVar(&opts.VNC, "vnc", false, "also listen for VNC on 127.0.0.1 (see: vnc)")
	flags.BoolVar(&opts.Offline, "offline", false, "no guest internet; only the SSH forward")
	flags.BoolVar(&opts.Cold, "cold", false, "cold-boot the base image instead of restoring the warm state")
	flags.StringArrayVar(&shares, "share", nil, "share a Mac folder with Windows: <folder>[:<drive or guest path>] (repeatable)")
	flags.StringArrayVar(&sharesRO, "share-ro", nil, "like --share, but Windows can only read it")
	cmd.RunE = a.run(upDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		specs, err := share.ParseAll(shares, sharesRO)
		if err != nil {
			return usage(err)
		}
		opts.Shares = specs
		if err := opts.Validate(); err != nil {
			return usage(err)
		}
		return a.up(ctx, opts)
	})
	return cmd
}

// up starts the VM, or reports the running one. The check and the start
// are one step under the VM mutex: two `up`s, or an `up` next to an
// auto-starting `exec`, can no longer both see "not running" and have the
// second one's cleanup kill the first one's VM.
func (a *app) up(ctx context.Context, opts vm.UpOptions) error {
	if err := ops.RequireImage(); err != nil {
		return usage(err)
	}
	return ops.WithMutex(ctx, func() error { return a.upLocked(ctx, opts) })
}

// upLocked is up under the VM mutex. It refuses (exit 2) while setup or
// bench holds the VM, because starting would clean up their QEMU.
func (a *app) upLocked(ctx context.Context, opts vm.UpOptions) error {
	if vm.Running() {
		return a.alreadyUp(opts)
	}
	if err := ops.RequireNoAdmin(); err != nil {
		return usage(err)
	}
	ready, err := a.startVM(ctx, opts)
	if err != nil {
		return err
	}
	a.out.Emit("up", newReadyPayload(ready, false))
	a.upReceipt(ready, false)
	return nil
}

// startVM runs vm.Up behind a live spinner, then prints the step list. Up
// tears down whatever it started when it fails, and a failure before it
// started anything has nothing to tear down: stopping the VM here too
// could kill one this call never started.
func (a *app) startVM(ctx context.Context, opts vm.UpOptions) (vm.Ready, error) {
	labels := phaseLabel
	if opts.Cold {
		labels = coldPhaseLabel
	}
	if len(opts.Shares) > 0 {
		labels = withShareLabel(labels)
	}
	step := a.out.Step(labels[""])
	opts.OnPhase = func(p vm.Phase, _ time.Duration) {
		if label, ok := labels[p]; ok {
			step.SetLabel(label)
		}
	}
	ready, err := vm.Up(ctx, opts)
	if err != nil {
		step.Fail(err)
		return ready, err
	}
	step.Stop()
	a.out.Steps(upSteps(ready))
	return ready, nil
}

// withShareLabel makes the clock phase announce the share step after it.
func withShareLabel(labels map[vm.Phase]string) map[vm.Phase]string {
	out := make(map[vm.Phase]string, len(labels)+1)
	for k, v := range labels {
		out[k] = v
	}
	// A cold boot has no clock phase: sharing follows ssh directly.
	if out[vm.PhaseSSH] == "ready" {
		out[vm.PhaseSSH] = "mapping shared folders"
	}
	out[vm.PhaseClock] = "mapping shared folders"
	out[vm.PhaseShare] = "ready"
	return out
}

// alreadyUp reports the running VM; the flags cannot change a running guest.
func (a *app) alreadyUp(opts vm.UpOptions) error {
	status := vm.Status()
	if status.Ready == nil {
		return fmt.Errorf("the VM is running but not ready; check: %s status", brand.Name)
	}
	if opts.VNC && status.Ready.VNCPort == 0 || opts.Offline || opts.Cold || !sharesMatch(opts.Shares, status.Ready.Shares) {
		return ui.Explain("the VM is already running without those options",
			"--vnc, --offline, --cold, --share and --share-ro only apply to a fresh start", brand.Name+" reset  (then up with the flags)")
	}
	a.out.Emit("up", newReadyPayload(*status.Ready, true))
	a.upReceipt(*status.Ready, true)
	return nil
}

func (a *app) downCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "down",
		Short: "Stop Windows and throw its state away",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().BoolVar(&force, "force", false, "stop even when other agents are mid-call")
	cmd.RunE = a.run(downDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		return a.down(ctx, force)
	})
	return cmd
}

// downResult is the JSON shape of `down`.
type downResult struct {
	TeardownMs int64 `json:"teardownMs"`
	Leftover   []int `json:"leftover"`
	WasRunning bool  `json:"wasRunning"`
}

// stopVM refuses while others hold leases unless forced, stops the VM and
// fails when QEMU processes survive.
func (a *app) stopVM(ctx context.Context, force bool) (downResult, error) {
	if others := ops.OtherHolders(); len(others) > 0 && !force {
		return downResult{}, ui.Explain("the VM is in use",
			"still in use by "+ops.DescribeHolders(others), brand.Name+" down --force")
	}
	wasRunning := vm.Running()
	step := a.out.Step("stopping Windows")
	result, err := vm.Down(ctx)
	if err != nil {
		step.Fail(err)
		return downResult{}, err
	}
	step.Stop()
	report := downResult{result.TeardownMs, nonNil(result.Leftover), wasRunning}
	if len(result.Leftover) > 0 {
		return report, &ui.Problem{What: "QEMU is still running after teardown",
			Why: "leftover pids: " + joinInts(result.Leftover), Fix: "kill " + joinInts(result.Leftover),
			Err: fmt.Errorf("%d leftover process(es)", len(result.Leftover))}
	}
	return report, nil
}

// down stops the VM under the VM mutex and reports the teardown. Leftover
// QEMU pids are emitted in the JSON ("ok": false, "leftover": [...]) before
// the failure exit, so a script can see which to kill.
func (a *app) down(ctx context.Context, force bool) error {
	var report downResult
	err := ops.WithMutex(ctx, func() error {
		var stopErr error
		report, stopErr = a.stopVM(ctx, force)
		return stopErr
	})
	if err != nil {
		return a.downFailed(report, err)
	}
	a.out.Emit("down", report)
	title := "Windows stopped in " + ui.Duration(time.Duration(report.TeardownMs)*time.Millisecond)
	if !report.WasRunning {
		title = "Windows was not running"
	}
	a.out.Receipt(title, nil, brand.Name+" up")
	return nil
}

// downFailed emits the report when QEMU survived (the object then replaces
// the error object: --json prints exactly one) and returns the error.
func (a *app) downFailed(report downResult, err error) error {
	if len(report.Leftover) == 0 {
		return err
	}
	a.out.EmitResult("down", false, report)
	if a.out.JSON {
		return &exitError{code: exitFailed, err: err, silent: true}
	}
	return err
}

func nonNil(pids []int) []int {
	if pids == nil {
		return []int{}
	}
	return pids
}

func joinInts(values []int) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = fmt.Sprint(value)
	}
	return strings.Join(parts, " ")
}

func (a *app) resetCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "reset",
		Short: "Throw the VM away and start a fresh one (down + up)",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().BoolVar(&force, "force", false, "reset even when other agents are mid-call")
	cmd.RunE = a.run(downDeadline+upDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		if err := ops.RequireImage(); err != nil {
			return usage(err)
		}
		// One mutex span for stop and start: nobody can slip a start in
		// between and have it thrown away by the second half.
		return ops.WithMutex(ctx, func() error {
			if _, err := a.stopVM(ctx, force); err != nil {
				return err
			}
			return a.upLocked(ctx, vm.UpOptions{})
		})
	})
	return cmd
}

// sharesMatch is true when no shares were asked for, or the running VM
// already has exactly those.
func sharesMatch(want, have []share.Spec) bool {
	return len(want) == 0 || share.Same(want, have)
}
