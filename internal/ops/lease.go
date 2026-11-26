package ops

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/image"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// teardownTimeout bounds the cleanup after a hard deadline.
const teardownTimeout = 60 * time.Second

// RequireImage fails with a fix when `setup` has not run.
func RequireImage() error {
	if image.Built() {
		return nil
	}
	return ui.Explain("the Windows image is not built yet",
		"no warm state found in "+config.Paths().Image, "microwave setup")
}

// Lease describes one use of the VM.
type Lease struct {
	Purpose string
	Mode    lock.Mode
	Up      vm.UpOptions
	// Starting runs before a VM start (not when it is already running).
	Starting func()
	// Started runs after a start attempt, with the result.
	Started func(*vm.Ready, error)
}

// WithVM takes a lease, starts the VM when it is not running, runs fn, and
// releases the lease. If fn dies on a hard deadline and this call started
// the VM, the VM is torn down; a VM someone else started is left alone.
func WithVM(ctx context.Context, l Lease, fn func(ctx context.Context) error) error {
	if err := RequireImage(); err != nil {
		return err
	}
	if !vm.Running() && l.Starting != nil {
		l.Starting()
	}
	release, started, err := vm.Ensure(ctx, l.Purpose, l.Mode, l.Up)
	if l.Started != nil && (started != nil || err != nil) {
		l.Started(started, err)
	}
	if err != nil {
		if started != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			TearDown()
		}
		return wrapBusy(err)
	}
	defer release()
	err = fn(ctx)
	if err != nil && started != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		TearDown()
	}
	return err
}

// TearDown stops the VM with a fresh context (the caller's is dead). Call
// it only for a VM this call started: a VM someone else started is theirs.
func TearDown() {
	ctx, cancel := context.WithTimeout(context.Background(), teardownTimeout)
	defer cancel()
	vm.Down(ctx)
}

// wrapBusy adds a fix to lock.ErrBusy.
func wrapBusy(err error) error {
	if !errors.Is(err, lock.ErrBusy) {
		return err
	}
	return &ui.Problem{What: "the VM is busy", Why: err.Error(),
		Fix: "wait for the other agent, or see who is using it: microwave status", Err: err}
}

// OtherHolders are the live, non-waiting VM leases. Every lease counts,
// including other calls of this same process (an MCP server serves many
// at once): a caller that holds none of its own sees all of them.
func OtherHolders() []lock.Holder {
	var others []lock.Holder
	for _, holder := range lock.List() {
		if !holder.Waiting {
			others = append(others, holder)
		}
	}
	return others
}

// MutexWait is how long a command waits for the VM mutex (another start or
// stop in progress); the command's own deadline cuts it short.
const MutexWait = 20 * time.Minute

// WithMutex runs fn holding the VM mutex: the entry for commands that start
// or stop the VM without a lease (up, vnc, reset, down). Inside, Running()
// is reliable, because Up holds the same mutex until the VM is ready.
func WithMutex(ctx context.Context, fn func() error) error {
	return lock.WithMutex(ctx, MutexWait, fn)
}

// RequireNoAdmin fails while setup or bench holds the VM: they own the
// QEMU, the ports and the run dir, and starting a VM now would run
// CleanupStale over their processes. Call it under WithMutex, before Up.
func RequireNoAdmin() error {
	for _, holder := range OtherHolders() {
		if holder.Mode != lock.ModeAdmin {
			continue
		}
		return ui.Explain("the VM is being set up or benchmarked",
			fmt.Sprintf("%s (pid %d) needs the VM to itself", holder.Purpose, holder.PID),
			"wait for it to finish, then retry (see who: microwave status)")
	}
	return nil
}

// UpBudget is the time a command allows for starting the VM before its own
// work begins. It is multiplied by config.Scaled like every wait inside the
// start, so a slow host gets a proportionally longer budget.
const UpBudget = 3 * time.Minute

// ExecBudget is the outer deadline of a command that may start the VM and
// then run for timeout: the user's timeout, unscaled and exactly as given,
// plus the scaled start budget.
func ExecBudget(timeout time.Duration) time.Duration {
	return timeout + config.Scaled(UpBudget)
}

// DescribeHolders renders holders as "exec (pid 123), term (pid 456)".
func DescribeHolders(holders []lock.Holder) string {
	text := ""
	for i, holder := range holders {
		if i > 0 {
			text += ", "
		}
		text += fmt.Sprintf("%s (pid %d)", holder.Purpose, holder.PID)
	}
	return text
}
