package vm

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/share"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// readShareState waits for the supervisor's share.json (it writes it
// before QEMU starts, so this is normally immediate).
func readShareState(ctx context.Context) (share.State, error) {
	path := config.Paths().ShareState
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			var state share.State
			if err := json.Unmarshal(data, &state); err != nil {
				return share.State{}, fmt.Errorf("parse %s: %w", path, err)
			}
			return state, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return share.State{}, fmt.Errorf("shared folders are not being served: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// mountShares maps every share inside the guest. The guest reaches the host
// server at 10.0.2.2 through user-mode networking; Windows' own WebDAV
// client (the WebClient service, manual start) does the mounting, so the
// image needs nothing added.
func mountShares(ctx context.Context, specs []share.Spec) error {
	state, err := readShareState(ctx)
	if err != nil {
		return err
	}
	var lines []string
	for _, mount := range state.Shares {
		lines = append(lines, mountLine(state, mount))
	}
	script := strings.Join(append([]string{webClientSetup}, lines...), " && ")
	res := sshx.Run(ctx, script, sshx.Opts{Timeout: 60 * time.Second})
	if res.Code != 0 {
		detail := strings.TrimSpace(res.Stderr + res.Stdout)
		return fmt.Errorf("map shared folders in Windows (exit %d): %s", res.Code, detail)
	}
	return nil
}

// webClientSetup starts the WebDAV client. FileSizeLimitInBytes defaults to
// 50 MB, which would silently fail larger files, so it is lifted first.
const webClientSetup = `reg add HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters /v FileSizeLimitInBytes /t REG_DWORD /d 4294967295 /f >nul && ` +
	`(sc query WebClient | find "RUNNING" >nul || net start WebClient >nul)`

// mountLine maps one share: a drive letter, or a folder in the guest that
// links to it.
func mountLine(state share.State, m share.Mount) string {
	url := state.URL(m)
	if m.Drive != "" {
		return fmt.Sprintf("net use %s %s /persistent:no >nul", m.Drive, url)
	}
	return fmt.Sprintf(`mklink /D "%s" "%s" >nul`, m.Path, uncPath(state, m))
}

func uncPath(state share.State, m share.Mount) string {
	return fmt.Sprintf(`\\10.0.2.2@%d\%s`, state.Port, m.Token)
}
