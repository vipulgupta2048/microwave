package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/shell"
	"github.com/vipulgupta2048/microwave/internal/sshx"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// defaultExecTimeout bounds a guest command unless --timeout says otherwise.
const defaultExecTimeout = 10 * time.Minute

// lease builds the VM lease for a command: spinner while starting, a dim
// hint that the VM stays up afterwards.
func (a *app) lease(purpose string, mode lock.Mode) ops.Lease {
	var step *ui.Step
	return ops.Lease{
		Purpose: purpose, Mode: mode,
		Starting: func() { step = a.out.Step(phaseLabel[""]) },
		Started: func(ready *vm.Ready, err error) {
			if step == nil {
				return
			}
			if err != nil {
				step.Fail(err)
				return
			}
			step.Stop()
			a.out.Steps(upSteps(*ready))
			a.out.Hint("started Windows in %s; it stays up until idle (%d min) or `%s down`",
				ui.Duration(time.Duration(ready.TotalMs)*time.Millisecond), config.VM().IdleMinutes, brand.Name)
		},
		Up: vm.UpOptions{OnPhase: func(p vm.Phase, _ time.Duration) {
			if label, ok := phaseLabel[p]; ok && step != nil {
				step.SetLabel(label)
			}
		}},
	}
}

// execResult is the JSON shape of `exec`. On --timeout it still carries
// whatever the command printed before it was killed, with exitCode 124 and
// timedOut true.
type execResult struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	Ms       int64  `json:"ms"`
	Shell    string `json:"shell"`
	TimedOut bool   `json:"timedOut"`
}

func (a *app) execCmd() *cobra.Command {
	var (
		shellName, cwd string
		envPairs       []string
		timeout        time.Duration
	)
	cmd := &cobra.Command{
		Use:   "exec [flags] -- <command...>",
		Short: "Run a command in Windows and stream its output",
		Long: "Run a command in the guest. Output streams as it arrives and the guest's exit code\n" +
			"becomes this command's exit code. Starts Windows first when it is not running.",
		Example: "  " + brand.Name + " exec -- ver\n" +
			"  " + brand.Name + " exec --shell powershell --cwd C:/box/work -- Get-ChildItem\n" +
			"  " + brand.Name + " exec --env MODE=test -- \"echo %MODE%\"",
		Args: cobra.MinimumNArgs(1),
	}
	flags := cmd.Flags()
	flags.StringVar(&shellName, "shell", "cmd", "shell to run in: "+strings.Join(config.Shells, "|"))
	flags.StringVar(&cwd, "cwd", "", "guest working directory")
	flags.StringArrayVar(&envPairs, "env", nil, "environment variable KEY=VALUE (repeatable)")
	flags.DurationVar(&timeout, "timeout", defaultExecTimeout, "kill the guest command after this long (exact: not scaled on a slow host); exit 124")
	cmd.RunE = a.run(0, func(runCtx context.Context, cmd *cobra.Command, args []string) error {
		opts, err := parseExec(shellName, cwd, envPairs, timeout)
		if err != nil {
			return usage(err)
		}
		budget := ops.ExecBudget(timeout)
		ctx, cancel := context.WithTimeout(runCtx, budget)
		defer cancel()
		err = a.exec(ctx, opts, ops.JoinCommand(args))
		if runCtx.Err() != nil {
			return err // --deadline or a signal: run() names it
		}
		return classify(cmd.Context(), ctx, "exec", budget, err)
	})
	return cmd
}

// execArgs is a validated `exec` command line.
type execArgs struct {
	shell   string
	cwd     string
	env     map[string]string
	timeout time.Duration
}

// parseExec validates the exec flags.
func parseExec(shellName, cwd string, envPairs []string, timeout time.Duration) (execArgs, error) {
	if !ops.ValidShell(shellName) {
		return execArgs{}, fmt.Errorf("--shell %q is not one of %s", shellName, strings.Join(config.Shells, ", "))
	}
	env, err := ops.ParseEnv(envPairs)
	if err != nil {
		return execArgs{}, err
	}
	if timeout <= 0 {
		return execArgs{}, errors.New("--timeout must be positive")
	}
	return execArgs{shell: shellName, cwd: cwd, env: env, timeout: timeout}, nil
}

// exec runs the command and passes the guest exit code through.
func (a *app) exec(ctx context.Context, o execArgs, command string) error {
	var stdout, stderr io.Writer = os.Stdout, os.Stderr
	var outBuf, errBuf bytes.Buffer
	if a.out.JSON {
		stdout, stderr = &outBuf, &errBuf
	}
	started := time.Now()
	var code int
	err := ops.WithVM(ctx, a.lease("exec", lock.ModeText), func(ctx context.Context) error {
		var runErr error
		code, runErr = shell.Exec(ctx, o.shell, command, shell.ExecOpts{
			Cwd: o.cwd, Env: o.env, Stdout: stdout, Stderr: stderr, Timeout: o.timeout,
		})
		return runErr
	})
	return a.reportExec(o.shell, code, err, outBuf.String(), errBuf.String(), time.Since(started))
}

// reportExec prints the outcome of a finished (or timed out) command. A
// failure other than the command's own timeout is returned unreported.
func (a *app) reportExec(shellName string, code int, err error, stdout, stderr string, elapsed time.Duration) error {
	timedOut := errors.Is(err, shell.ErrTimeout)
	if err != nil && !timedOut {
		return err
	}
	a.out.EmitResult("exec", code == 0, execResult{code, ops.Cap(stdout), ops.Cap(stderr), elapsed.Milliseconds(), shellName, timedOut})
	if timedOut {
		return a.timedOut(err)
	}
	a.execFooter(code, elapsed)
	return passthrough(code)
}

// timedOut ends a command that outlasted --timeout: exit 124, like a hard
// deadline. The partial output is already out (streamed, or in the one JSON
// object), so --json adds no second object for the error.
func (a *app) timedOut(err error) error {
	if a.out.JSON {
		return &exitError{code: exitDeadline, err: err, silent: true}
	}
	return &exitError{code: exitDeadline, err: ui.Explain("the command timed out",
		err.Error()+"; the VM was left running", "raise --timeout, or check the guest with: "+brand.Name+" status")}
}

// execFooter prints "✓ exit 0 · 0.21s" on stderr, only on a terminal.
func (a *app) execFooter(code int, elapsed time.Duration) {
	if !a.out.Live {
		return
	}
	a.out.Hint("exit %d · %s", code, ui.Duration(elapsed))
}

// interactiveCommand is the guest command line of a login shell.
func interactiveCommand(shellName string) string {
	switch shellName {
	case "powershell":
		return "powershell.exe -NoLogo"
	case "pwsh":
		return `"C:\Program Files\PowerShell\7\pwsh.exe" -NoLogo`
	case "gitbash":
		return `"C:\Program Files\Git\bin\bash.exe" -l -i`
	case "wsl":
		return "wsl.exe -d " + config.WSLDistro
	}
	return "cmd.exe"
}

func (a *app) shellCmd() *cobra.Command {
	var shellName string
	cmd := &cobra.Command{
		Use:   "shell",
		Short: "Open an interactive shell in Windows",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().StringVar(&shellName, "shell", "cmd", "shell to open: "+strings.Join(config.Shells, "|"))
	cmd.RunE = a.run(shellDeadline, func(ctx context.Context, _ *cobra.Command, _ []string) error {
		if !ops.ValidShell(shellName) {
			return usagef("--shell %q is not one of %s", shellName, strings.Join(config.Shells, ", "))
		}
		var code int
		err := ops.WithVM(ctx, a.lease("shell", lock.ModeText), func(ctx context.Context) error {
			var runErr error
			code, runErr = sshx.Interactive(ctx, interactiveCommand(shellName))
			return runErr
		})
		if err != nil {
			return err
		}
		return passthrough(code)
	})
	return cmd
}
