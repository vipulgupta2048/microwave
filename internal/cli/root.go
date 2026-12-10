// Package cli wires the cobra commands to the engine packages.
package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/agents"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/ui"
)

// app holds the state shared by every command.
type app struct {
	out      *ui.Out
	json     bool
	quiet    bool
	noColor  bool
	deadline time.Duration

	// agentEnv overrides where `agents` looks (tests point it at a temp HOME).
	agentEnv *agents.Env
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	a := &app{out: ui.New(hasArg(os.Args[1:], "--json"), false)}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := a.root().ExecuteContext(ctx)
	return a.finish(err)
}

// hasArg reports whether a flag appears before any "--".
func hasArg(args []string, flag string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == flag {
			return true
		}
	}
	return false
}

// finish prints the error (if any) and picks the exit code. Errors that
// never went through a command wrapper are cobra's flag and argument
// errors: usage problems.
func (a *app) finish(err error) int {
	if err == nil {
		return exitOK
	}
	var exit *exitError
	if !errors.As(err, &exit) {
		exit = &exitError{code: exitUsage, err: err}
	}
	if !exit.silent {
		a.out.Error(exit.err, usageFix(exit))
	}
	return exit.code
}

// usageFix points at --help for plain usage errors.
func usageFix(exit *exitError) string {
	var problem *ui.Problem
	if exit.code != exitUsage || errors.As(exit.err, &problem) {
		return ""
	}
	return "run `" + brand.Name + " --help` for usage"
}

// root builds the command tree.
func (a *app) root() *cobra.Command {
	root := &cobra.Command{
		Use:           brand.Name,
		Short:         brand.Tagline,
		Version:       brand.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			a.out = ui.New(a.json, a.quiet)
			if a.noColor {
				a.out.DisableColor()
			}
			a.out.Command = commandName(cmd)
		},
	}
	flags := root.PersistentFlags()
	flags.BoolVar(&a.json, "json", false, "print exactly one JSON object on stdout")
	flags.BoolVarP(&a.quiet, "quiet", "q", false, "print only results and errors")
	flags.BoolVar(&a.noColor, "no-color", false, "disable colour (also: NO_COLOR, TERM=dumb)")
	flags.DurationVar(&a.deadline, "deadline", 0, "hard deadline for this command (default depends on the command)")
	root.SetVersionTemplate(brand.Name + " {{.Version}}\n")
	root.AddCommand(
		a.setupCmd(), a.doctorCmd(), a.upCmd(), a.downCmd(), a.statusCmd(), a.resetCmd(),
		a.execCmd(), a.shellCmd(), a.cpCmd(), a.screenshotCmd(), a.vncCmd(), a.termCmd(),
		a.benchCmd(), a.mcpCmd(), a.skillCmd(), a.agentsCmd(), a.versionCmd(), a.superviseCmd(),
	)
	return root
}

// commandName is "up", or "term open" for nested commands.
func commandName(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), brand.Name+" ")
}

// runFunc is a command body.
type runFunc func(ctx context.Context, cmd *cobra.Command, args []string) error

// run wraps a command body with its hard deadline and error classification.
// limit is the command's default deadline; --deadline overrides it, and
// zero means none.
func (a *app) run(limit time.Duration, fn runFunc) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		d := limit
		if a.deadline > 0 {
			d = a.deadline
		}
		ctx, cancel := cmd.Context(), context.CancelFunc(func() {})
		if d > 0 {
			ctx, cancel = context.WithTimeout(ctx, d)
		}
		defer cancel()
		return classify(cmd.Context(), ctx, commandName(cmd), d, fn(ctx, cmd, args))
	}
}
