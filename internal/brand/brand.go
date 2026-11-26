// Package brand holds every product-name-dependent string, so a rename is
// one file. Guest-side names (C:\box, user "agent") are deliberately
// product-neutral: renaming the CLI never forces an image rebuild.
package brand

import (
	"os"
	"strings"
)

const (
	// Name is the binary and command name.
	Name = "microwave"
	// Title is the display name.
	Title = "Microwave"
	// EnvPrefix prefixes every environment variable (MICROWAVE_HOME, ...).
	EnvPrefix = "MICROWAVE_"
	// Tagline is the one-line pitch shown in help and the README.
	Tagline = "Real Windows for your agents. Reheated in seconds, gone when they're done."
)

// Version is set at build time with -ldflags "-X .../brand.Version=v0.1.0".
var Version = "dev"

// Guest-side names: stable across product renames.
const (
	GuestHostname = "WINBOX"
	ProvTag       = "box-prov.tag"
	ProvVolume    = "BOXPROV"
	// HostKeyAlias pins the guest host key in our own known_hosts.
	HostKeyAlias = "winbox"
)

// Guest workspace root, account and desktop-agent task. Variables so a
// development image built with other names can be driven via
// MICROWAVE_DEV_GUEST_DIR / _USER / _TASK. TEMPORARY: removed once the dev
// Mac has a freshly built image.
var (
	GuestDir    = `C:\box`
	GuestUser   = "agent"
	DesktopTask = "box-desktop-agent"
	// LegacyGuest is true when any dev override is set: such images still
	// have PowerShell as sshd's DefaultShell, which up switches to cmd.
	LegacyGuest = false
)

func init() {
	for name, target := range map[string]*string{"DIR": &GuestDir, "USER": &GuestUser, "TASK": &DesktopTask} {
		if value := os.Getenv(EnvPrefix + "DEV_GUEST_" + name); value != "" {
			*target, LegacyGuest = value, true
		}
	}
}

// GuestWSLDir is GuestDir as WSL sees it (/mnt/c/box).
func GuestWSLDir() string {
	return "/mnt/c/" + strings.ToLower(strings.ReplaceAll(GuestDir[3:], `\`, "/"))
}
