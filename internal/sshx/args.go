// Package sshx is the SSH transport to the guest. It uses the system ssh and
// scp binaries with a dedicated keypair in the 0700 keys dir; the user's
// ~/.ssh config, keys and agent are never consulted or offered.
package sshx

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
)

// powershell is a bare absolute path with no spaces, so it runs unchanged in
// cmd, PowerShell and Git Bash: this launch line is DefaultShell-agnostic.
const powershell = "C:/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"

// controlPath is a fixed short name: one VM, and ssh appends ~17 chars to the
// 104-byte unix socket path limit.
func controlPath() string { return filepath.Join(config.Paths().Run, "cm") }

func target() string { return fmt.Sprintf("%s@127.0.0.1", config.VM().User) }

func seconds(d time.Duration) int {
	return max(1, int(d.Round(time.Second)/time.Second))
}

// BaseArgs are the ssh options every call shares. With mux the call reuses
// the multiplexing master if one exists but never becomes one implicitly (an
// implicit ControlPersist master keeps the first caller's pipes open).
func BaseArgs(connectTimeout time.Duration, mux bool) []string {
	p := config.Paths()
	control := "none"
	if mux {
		// One multiplexed connection per VM: Windows sshd takes 2-4 s per
		// handshake, and a run makes ~10 calls. The master lives in the 0700
		// run dir and is killed by `down` (StopMasters).
		control = controlPath()
	}
	return []string{
		"-F", "/dev/null",
		"-i", p.SSHKey,
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityAgent=none",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "PasswordAuthentication=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "BatchMode=yes",
		"-o", "UserKnownHostsFile=" + p.KnownHosts,
		// The host key is baked into the image; it is pinned on first contact.
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "HostKeyAlias=" + brand.HostKeyAlias,
		"-o", "LogLevel=ERROR",
		"-o", fmt.Sprintf("ConnectTimeout=%d", seconds(connectTimeout)),
		"-o", "ServerAliveInterval=5",
		"-o", "ServerAliveCountMax=3",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=" + control,
		"-p", fmt.Sprint(config.VM().SSHPort),
	}
}

// scpArgs is BaseArgs with ssh's -p turned into scp's -P.
func scpArgs() []string {
	args := BaseArgs(5*time.Second, true)
	for i, a := range args {
		if a == "-p" {
			args[i] = "-P"
		}
	}
	return args
}
