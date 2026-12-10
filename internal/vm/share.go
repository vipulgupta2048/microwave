package vm

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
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
	if len(state.Shares) != len(specs) {
		return fmt.Errorf("shared folders are not being served: asked for %d, the server has %d", len(specs), len(state.Shares))
	}
	if len(specs) == 0 {
		return nil
	}
	// The share URLs hold the secret path, so the commands go to the guest
	// as a batch file over stdin: ssh would otherwise put them in this
	// process's argv, which any local user can read with ps.
	script := fmt.Sprintf(`%s\exec\share-%s.cmd`, brand.GuestDir, state.Shares[0].Token[:8])
	if err := sshx.UploadText(ctx, script, []byte(mountScript(state))); err != nil {
		return fmt.Errorf("stage the share mapping: %w", err)
	}
	// Delete the script whatever the outcome; it holds the secret paths.
	defer sshx.Run(context.WithoutCancel(ctx), fmt.Sprintf(`del /q "%s"`, script), sshx.Opts{Timeout: 10 * time.Second})
	res := sshx.Run(ctx, fmt.Sprintf(`cmd /c "%s"`, script), sshx.Opts{Timeout: 60 * time.Second})
	if res.Code != 0 {
		detail := strings.TrimSpace(res.Stderr + res.Stdout)
		return fmt.Errorf("map shared folders in Windows (exit %d): %s", res.Code, detail)
	}
	return nil
}

// mountScript is the guest batch file: WebClient setup, then one mapping per
// share, stopping at the first failure.
func mountScript(state share.State) string {
	lines := []string{"@echo off", webClientSetup + " || exit /b 1"}
	for _, mount := range state.Shares {
		lines = append(lines, mountLine(state, mount)+" || exit /b 1")
	}
	return strings.Join(lines, "\r\n") + "\r\n"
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
	// mklink does not create the folder the link sits in.
	parent := m.Path[:strings.LastIndex(m.Path, `\`)]
	return fmt.Sprintf(`(if not exist "%s" mkdir "%s") && mklink /D "%s" "%s" >nul`, parent, parent, m.Path, uncPath(state, m))
}

func uncPath(state share.State, m share.Mount) string {
	return fmt.Sprintf(`\\10.0.2.2@%d\%s`, state.Port, m.Token)
}
