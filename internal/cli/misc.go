package cli

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/mcp"
	"github.com/vipulgupta2048/microwave/internal/vm"
	"github.com/vipulgupta2048/microwave/skill"
)

func (a *app) mcpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run the MCP server on stdio (tools: windows_up, windows_exec, ...)",
		Args:  cobra.NoArgs,
		RunE: a.run(0, func(ctx context.Context, _ *cobra.Command, _ []string) error {
			return mcp.Serve(ctx)
		}),
	}
}

func (a *app) skillCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "skill",
		Short: "Print the agent skill (SKILL.md) that teaches an agent to use " + brand.Name,
		Args:  cobra.NoArgs,
		RunE: a.run(quickDeadline, func(context.Context, *cobra.Command, []string) error {
			fmt.Fprint(a.out.W, skill.Markdown)
			return nil
		}),
	}
}

func (a *app) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		RunE: a.run(quickDeadline, func(context.Context, *cobra.Command, []string) error {
			platform := runtime.GOOS + "/" + runtime.GOARCH
			a.out.Emit("version", map[string]string{"version": brand.Version, "go": runtime.Version(), "platform": platform})
			a.out.Line("%s %s (%s, %s)", brand.Name, brand.Version, runtime.Version(), platform)
			return nil
		}),
	}
}

// superviseCmd is the detached supervisor entry point that `up` spawns. It
// owns QEMU, so it must never print or take flags of its own.
func (a *app) superviseCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "__supervise <json>",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		Run: func(_ *cobra.Command, args []string) {
			os.Exit(vm.Supervise(args[0]))
		},
	}
}
