package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/image"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/share"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
)

// statusPayload is the stable JSON shape of `status`.
type statusPayload struct {
	Running    bool          `json:"running"`
	ImageBuilt bool          `json:"imageBuilt"`
	UptimeMs   int64         `json:"uptimeMs"`
	QEMUPid    int           `json:"qemuPid,omitempty"`
	SSHPort    int           `json:"sshPort,omitempty"`
	VNCPort    int           `json:"vncPort,omitempty"`
	Shares     []share.Spec  `json:"shares,omitempty"`
	Keep       bool          `json:"keep"`
	Users      []lock.Holder `json:"users"`
	StrayQEMU  []int         `json:"strayQemu"`
	Image      *vm.ImageMeta `json:"image,omitempty"`
}

// newStatusPayload flattens vm.StatusInfo; now is injected for tests.
func newStatusPayload(s vm.StatusInfo, built bool, now time.Time) statusPayload {
	p := statusPayload{
		Running: s.Running, ImageBuilt: built, QEMUPid: s.QEMUPid, Keep: s.Keep,
		Users: s.Users, StrayQEMU: nonNil(s.StrayQEMU), Image: s.Image,
	}
	if p.Users == nil {
		p.Users = []lock.Holder{}
	}
	if s.Running && s.StartedAt > 0 {
		p.UptimeMs = max(now.UnixMilli()-s.StartedAt, 0)
	}
	if s.Ready != nil {
		p.SSHPort, p.VNCPort, p.Shares = s.Ready.SSHPort, s.Ready.VNCPort, s.Ready.Shares
	}
	return p
}

// users summarises lease holders: "2 (exec, term)".
func users(holders []lock.Holder) string {
	var active []string
	for _, holder := range holders {
		if !holder.Waiting {
			active = append(active, holder.Purpose)
		}
	}
	if len(active) == 0 {
		return "-"
	}
	return fmt.Sprintf("%d (%s)", len(active), strings.Join(active, ", "))
}

func (a *app) statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether Windows is running and who is using it",
		Args:  cobra.NoArgs,
		RunE: a.run(quickDeadline, func(_ context.Context, _ *cobra.Command, _ []string) error {
			a.printStatus(vm.Status(), image.Built(), time.Now())
			return nil
		}),
	}
}

// printStatus renders the table (or JSON) for a status snapshot.
func (a *app) printStatus(s vm.StatusInfo, built bool, now time.Time) {
	payload := newStatusPayload(s, built, now)
	a.out.Emit("status", payload)
	if a.out.JSON {
		return
	}
	if !built {
		a.out.Line("%s image not built", a.out.Dot(false))
		a.out.Line("  %s", a.out.Dim("next: "+brand.Name+" setup"))
		return
	}
	state, uptime, ssh := a.out.Dot(false)+" stopped", "-", "-"
	if s.Running {
		state = a.out.Dot(true) + " ready"
		uptime = ui.Duration(time.Duration(payload.UptimeMs) * time.Millisecond)
		ssh = fmt.Sprintf(":%d", payload.SSHPort)
	}
	a.out.Table([]string{"STATE", "UP", "SSH", "QEMU", "USERS"},
		[][]string{{state, uptime, ssh, pidText(s.QEMUPid), users(s.Users)}})
	for _, spec := range payload.Shares {
		a.out.Line("  share  %s", shareLine(spec))
	}
	a.out.Line("")
	a.out.Line("  %s", a.out.Dim(statusFooter(s)))
	if len(s.StrayQEMU) > 0 {
		a.out.Warnf("stray QEMU pids %s; run: %s down", joinInts(s.StrayQEMU), brand.Name)
	}
}

func pidText(pid int) string {
	if pid <= 0 {
		return "-"
	}
	return fmt.Sprint(pid)
}

// statusFooter is the one dim summary line under the table.
func statusFooter(s vm.StatusInfo) string {
	parts := []string{"1 VM"}
	if s.Image != nil {
		parts = append(parts, fmt.Sprintf("%d cpu · %.1f GB", s.Image.CPUs, float64(s.Image.MemMB)/1024))
	}
	if s.Keep {
		parts = append(parts, "kept up")
	} else if s.Running {
		parts = append(parts, fmt.Sprintf("idle stop after %d min", config.VM().IdleMinutes))
	}
	return strings.Join(parts, " · ")
}
