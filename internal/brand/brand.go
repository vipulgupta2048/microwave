// Package brand holds every product-name-dependent string, so a rename is
// one file. Guest-side names (C:\box, user "agent") are deliberately
// product-neutral: renaming the CLI never forces an image rebuild.
package brand

import (
	"runtime/debug"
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

// Version is the module version `go install ...@v0.1.0` built ("0.1.0"),
// or "dev" for a build with no version stamped in.
var Version = buildVersion()

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	return strings.TrimPrefix(info.Main.Version, "v")
}

// Guest-side names: stable across product renames.
const (
	GuestHostname = "WINBOX"
	ProvTag       = "box-prov.tag"
	ProvVolume    = "BOXPROV"
	// HostKeyAlias pins the guest host key in our own known_hosts.
	HostKeyAlias = "winbox"
)

// Guest workspace root, account and desktop-agent task.
const (
	GuestDir    = `C:\box`
	GuestUser   = "agent"
	DesktopTask = "box-desktop-agent"
)

// GuestWSLDir is GuestDir as WSL sees it (/mnt/c/box).
func GuestWSLDir() string {
	return "/mnt/c/" + strings.ToLower(strings.ReplaceAll(GuestDir[3:], `\`, "/"))
}
