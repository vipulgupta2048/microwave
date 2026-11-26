package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vipulgupta2048/microwave/internal/ui"
)

// Exit codes, documented in docs/ARCHITECTURE.md.
const (
	exitOK       = 0
	exitFailed   = 1
	exitUsage    = 2
	exitDeadline = 124
	exitSignal   = 130
)

// exitError carries the process exit code out of a command. Silent errors
// have already been reported (exec passing a guest exit code through).
type exitError struct {
	code   int
	err    error
	silent bool
}

func (e *exitError) Error() string {
	if e.err == nil {
		return fmt.Sprintf("exit %d", e.code)
	}
	return e.err.Error()
}

func (e *exitError) Unwrap() error { return e.err }

// usage marks an error as a setup or usage problem (exit 2).
func usage(err error) error { return &exitError{code: exitUsage, err: err} }

// usagef builds a usage error from a format.
func usagef(format string, args ...any) error { return usage(fmt.Errorf(format, args...)) }

// passthrough exits with code and prints nothing more.
func passthrough(code int) error {
	if code == 0 {
		return nil
	}
	return &exitError{code: code, silent: true}
}

// classify turns whatever a command returned into an exitError. parent is
// the signal-aware context, ctx the command's deadline context.
func classify(parent, ctx context.Context, name string, limit time.Duration, err error) error {
	var exit *exitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit):
		return exit
	case parent.Err() != nil:
		return &exitError{code: exitSignal, err: errors.New("interrupted")}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &exitError{code: exitDeadline, err: ui.Explain(
			fmt.Sprintf("%s hit its hard deadline of %s", name, ui.Duration(limit)),
			"the VM was torn down if this command started it",
			"raise it with --deadline, or check the guest with: microwave status")}
	}
	return &exitError{code: exitFailed, err: err}
}
