// Package image builds the guest: it checks the host, fetches and verifies
// the pinned downloads, installs Windows unattended into base.qcow2 and then
// boots it once to save the warm state that `up` restores in seconds.
package image

import (
	"context"
	"os"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
)

// Event is one progress report from a long step. Done/Total are bytes when
// both are set (Total 0 means unknown); Frame is a PNG of the guest screen.
type Event struct {
	Step   string
	Detail string
	Done   int64
	Total  int64
	Frame  string
	Err    error
}

// Progress receives events; a nil Progress is valid and drops them.
type Progress func(Event)

func (p Progress) emit(e Event) {
	if p == nil {
		return
	}
	p(e)
}

// Built reports whether a complete warm image exists.
func Built() bool {
	paths := config.Paths()
	for _, path := range []string{paths.BaseDisk, paths.BaseVars, paths.WarmDisk, paths.WarmVars, paths.WarmState, paths.ImageMeta} {
		if _, err := os.Stat(path); err != nil {
			return false
		}
	}
	return true
}

// sleep waits for d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
