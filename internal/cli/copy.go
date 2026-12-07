package cli

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/sshx"
	"github.com/vipulgupta2048/microwave/internal/ui"
)

// copyResult is the JSON shape of `cp`.
type copyResult struct {
	Direction string   `json:"direction"`
	Sources   []string `json:"sources"`
	Dest      string   `json:"dest"`
	Ms        int64    `json:"ms"`
}

func (a *app) cpCmd() *cobra.Command {
	var recursive bool
	cmd := &cobra.Command{
		Use:   "cp <src>... <dst>",
		Short: "Copy files between this Mac and Windows (guest paths start with win:)",
		Example: "  " + brand.Name + " cp ./app.zip win:C:/box/work/\n" +
			"  " + brand.Name + " cp -r win:C:/box/work/out ./out",
		Args: cobra.MinimumNArgs(2),
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "copy directories")
	cmd.RunE = a.run(copyDeadline, func(ctx context.Context, _ *cobra.Command, args []string) error {
		plan, err := ops.ParseCopy(args)
		if err != nil {
			return usage(err)
		}
		if err := checkLocalSources(plan, recursive); err != nil {
			return usage(err)
		}
		return a.copy(ctx, plan, recursive)
	})
	return cmd
}

// checkLocalSources refuses directories without -r and missing files.
func checkLocalSources(plan ops.CopyPlan, recursive bool) error {
	if plan.Direction != ops.ToGuest {
		return nil
	}
	for _, source := range plan.Sources {
		info, err := os.Stat(source)
		if err != nil {
			return err
		}
		if info.IsDir() && !recursive {
			return ui.Explain(source+" is a directory", "copying directories needs -r", brand.Name+" cp -r "+source+" ...")
		}
	}
	return nil
}

func (a *app) copy(ctx context.Context, plan ops.CopyPlan, recursive bool) error {
	started := time.Now()
	err := ops.WithVM(ctx, a.lease("cp", lock.ModeText), func(ctx context.Context) error {
		if plan.Direction == ops.ToGuest {
			return sshx.CopyTo(ctx, plan.Sources, plan.Dest, copyDeadline)
		}
		dest, err := filepath.Abs(plan.Dest)
		if err != nil {
			return err
		}
		for _, source := range plan.Sources {
			if err := sshx.CopyFrom(ctx, source, dest, recursive, copyDeadline); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	elapsed := time.Since(started)
	a.out.Emit("cp", copyResult{string(plan.Direction), plan.Sources, plan.Dest, elapsed.Milliseconds()})
	if !a.out.JSON && !a.out.Quiet {
		where := "to Windows"
		if plan.Direction == ops.FromGuest {
			where = "from Windows"
		}
		a.out.Line("%s copied %d item(s) %s in %s", a.out.Tick(), len(plan.Sources), where, ui.Duration(elapsed))
	}
	return nil
}
