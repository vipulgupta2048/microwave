// Package config holds paths, sizes, ports, pinned downloads and host
// preflight checks. Everything large or secret lives under Home (default
// ~/.cache/<name>), never in a repo.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
)

// Env reads <PREFIX><name>, e.g. Env("HOME") reads MICROWAVE_HOME.
func Env(name string) string { return os.Getenv(brand.EnvPrefix + name) }

// EnvName is the full variable name, for messages.
func EnvName(name string) string { return brand.EnvPrefix + name }

func envInt(name string, fallback int) int {
	raw := Env(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		panic(fmt.Sprintf("%s must be an integer, got %q", EnvName(name), raw))
	}
	return value
}

func envFloat(name string, fallback float64) float64 {
	raw := Env(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		panic(fmt.Sprintf("%s must be a number, got %q", EnvName(name), raw))
	}
	return value
}

// Home is the cache root.
func Home() string {
	if home := Env("HOME"); home != "" {
		return home
	}
	userHome, _ := os.UserHomeDir()
	return filepath.Join(userHome, ".cache", brand.Name)
}

// EnsureHome creates Home and makes it 0700. Everything secret lives under
// it (keys, the VNC password, provisioning media with the guest's login
// password), and MkdirAll leaves a pre-existing directory at whatever mode
// it had, e.g. 0755 from an older build, so the mode is set explicitly.
func EnsureHome() error {
	home := Home()
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", home, err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		return fmt.Errorf("chmod %s: %w", home, err)
	}
	return nil
}

// Paths under Home. Image files are chmod 444 after the build; Home, keys
// and run are 0700. MutexFile is the flock(2) file behind lock.WithMutex.
type PathSet struct {
	Home, Downloads, Image, Keys, Run, Logs, Holders string
	BaseDisk, BaseVars                               string
	WarmDisk, WarmVars, WarmState, ImageMeta         string
	Secrets, SSHKey, KnownHosts                      string
	PidFile, ReadyFile, ActivityFile, QMPSocket      string
	SupervisorLog, SerialLog, VNCPassword            string
	MutexFile, KeepMarker                            string
}

// Paths returns the path set for the current Home.
func Paths() PathSet {
	home := Home()
	image := filepath.Join(home, "image")
	keys := filepath.Join(home, "keys")
	run := filepath.Join(home, "run")
	logs := filepath.Join(home, "logs")
	return PathSet{
		Home:          home,
		Downloads:     filepath.Join(home, "downloads"),
		Image:         image,
		Keys:          keys,
		Run:           run,
		Logs:          logs,
		Holders:       filepath.Join(home, "holders"),
		BaseDisk:      filepath.Join(image, "base.qcow2"),
		BaseVars:      filepath.Join(image, "base-vars.fd"),
		WarmDisk:      filepath.Join(image, "warm.qcow2"),
		WarmVars:      filepath.Join(image, "warm-vars.fd"),
		WarmState:     filepath.Join(image, "warm.state"),
		ImageMeta:     filepath.Join(image, "image.json"),
		Secrets:       filepath.Join(keys, "secrets.json"),
		SSHKey:        filepath.Join(keys, "id_ed25519"),
		KnownHosts:    filepath.Join(keys, "known_hosts"),
		PidFile:       filepath.Join(run, "vm.pid.json"),
		ReadyFile:     filepath.Join(run, "ready.json"),
		ActivityFile:  filepath.Join(run, "activity"),
		QMPSocket:     filepath.Join(run, "qmp.sock"),
		SupervisorLog: filepath.Join(logs, "supervisor.log"),
		SerialLog:     filepath.Join(run, "serial.log"),
		VNCPassword:   filepath.Join(run, "vnc-password"),
		MutexFile:     filepath.Join(home, "vm.lock"),
		KeepMarker:    filepath.Join(home, "vm.keep"),
	}
}

// VMConfig is the guest shape. Runtime RAM must equal the RAM the warm
// state was saved with (image.json records it).
type VMConfig struct {
	MemMB, BuildMemMB, CPUs, DiskGB int
	SSHPort, VNCDisplay             int
	IdleMinutes                     int
	User                            string
}

// VM returns the guest configuration from defaults and env overrides.
func VM() VMConfig {
	return VMConfig{
		MemMB:      envInt("MEM_MB", 2560),
		BuildMemMB: envInt("BUILD_MEM_MB", 3072),
		CPUs:       envInt("CPUS", 4),
		DiskGB:     envInt("DISK_GB", 48),
		// Below macOS's ephemeral range (49152-65535): a random port from
		// another app once took 52022 and QEMU could not forward.
		SSHPort:     envInt("SSH_PORT", 42122),
		VNCDisplay:  envInt("VNC_DISPLAY", 53),
		IdleMinutes: envInt("IDLE_MINUTES", 10),
		User:        brand.GuestUser,
	}
}

var (
	lowPowerOnce  sync.Once
	lowPowerValue bool
)

// LowPower reports macOS Low Power Mode, which throttles the CPU: restores
// took 80 s instead of ~10 there.
func LowPower() bool {
	lowPowerOnce.Do(func() {
		out, err := exec.Command("pmset", "-g").Output()
		if err != nil {
			return
		}
		lowPowerValue = regexp.MustCompile(`lowpowermode\s+1`).Match(out)
	})
	return lowPowerValue
}

// TimeScale multiplies every timeout: 3 in Low Power Mode, else 1.
// <PREFIX>TIME_SCALE overrides it.
func TimeScale() float64 {
	fallback := 1.0
	if LowPower() {
		fallback = 3
	}
	return envFloat("TIME_SCALE", fallback)
}

// Scaled applies TimeScale to a duration.
func Scaled(d time.Duration) time.Duration {
	return time.Duration(float64(d) * TimeScale())
}

// BrewPrefix is Homebrew's prefix (for QEMU's firmware files).
func BrewPrefix() string {
	if prefix := os.Getenv("HOMEBREW_PREFIX"); prefix != "" {
		return prefix
	}
	out, err := exec.Command("brew", "--prefix").Output()
	if err != nil {
		return "/opt/homebrew"
	}
	return strings.TrimSpace(string(out))
}

// FirmwareCode is the read-only UEFI code image shipped with QEMU.
func FirmwareCode() string {
	return filepath.Join(BrewPrefix(), "share", "qemu", "edk2-aarch64-code.fd")
}

// FirmwareVarsTemplate is copied per build; never written in place.
func FirmwareVarsTemplate() string {
	return filepath.Join(BrewPrefix(), "share", "qemu", "edk2-arm-vars.fd")
}

// Download is one pinned file from its official publisher.
type Download struct {
	Name, URL, SHA256 string
	// Note says where the hash came from.
	Note string
}

// WindowsISO: the download link is per-session (24 h) from Microsoft's
// page, so the user brings the link or the file; the hash is pinned.
var WindowsISO = Download{
	Name:   "Win11_arm64_en-us.iso",
	URL:    "https://www.microsoft.com/software-download/windows11arm64",
	SHA256: "8992f2d2cfd2fa647e579e9eb31fc21f34da8333c29b6170fde17d2ed6623e9c",
	Note:   "English (United States) row of the hash table on the download page",
}

// ISOPath is the Windows ISO's one shared location on this Mac, so every
// tool and agent that needs it finds the same 8.5 GB file instead of a
// private copy each: $WINDOWS_ISO_DIR, else ~/.cache/windows-iso.
func ISOPath() string {
	dir := os.Getenv("WINDOWS_ISO_DIR")
	if dir == "" {
		userHome, _ := os.UserHomeDir()
		dir = filepath.Join(userHome, ".cache", "windows-iso")
	}
	return filepath.Join(dir, WindowsISO.Name)
}

// Downloads are fetched by setup and verified before use.
var Downloads = []Download{
	{
		Name:   "virtio-win.iso",
		URL:    "https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-0.1.302-1/virtio-win-0.1.302.iso",
		SHA256: "303f7ae40dad495d6ae474fdc571df58958a4dbc5c37a522d80f9a203867949d",
		Note:   "sha256 of the ISO inside the MD5-verified signed RPM; matched the direct download byte for byte",
	},
	{
		Name:   "Git-2.56.1-arm64.exe",
		URL:    "https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.1/Git-2.56.1-arm64.exe",
		SHA256: "6fe770b534a459d1158011e6ec0cd8390a3bcf44e542bee9e9a650310e111234",
		Note:   "GitHub release asset digest",
	},
	{
		Name:   "PowerShell-7.7.0-win-arm64.zip",
		URL:    "https://github.com/PowerShell/PowerShell/releases/download/v7.7.0/PowerShell-7.7.0-win-arm64.zip",
		SHA256: "5dc7440cd98f0ba786a44d7db9205df5058474fd4db143caf7171e8375f34f75",
		Note:   "GitHub release asset digest",
	},
	{
		Name:   "ubuntu-noble-wsl-arm64.rootfs.tar.gz",
		URL:    "https://cloud-images.ubuntu.com/wsl/releases/24.04/20240423/ubuntu-noble-wsl-arm64-24.04lts.rootfs.tar.gz",
		SHA256: "e113b8c49af3ab49b992b8e29550fc921e689f211abc338176f8243786173a32",
		Note:   "Canonical SHA256SUMS in the dated release dir",
	},
	{
		// The inbox wsl.exe is a stub ("not installed") until this is in.
		Name:   "wsl.3.0.5.0.arm64.msi",
		URL:    "https://github.com/microsoft/WSL/releases/download/3.0.5/wsl.3.0.5.0.arm64.msi",
		SHA256: "0596d4e3f4df1d7c78eed39ac83576863a9fd663c90fac35f76ba7d2c8d79157",
		Note:   "GitHub release asset digest",
	},
}

// Optional downloads are fetched on first use, never baked into the image.
var VCRedist = Download{
	Name:   "VC_redist.arm64.exe",
	URL:    "https://download.visualstudio.microsoft.com/download/pr/d7450eb5-03e1-436d-9e7e-deb5fe4759b3/5139E1440C3A20B92153A4DB561C069A0175AAF76C276C3E5B6F56099EDCF4B0/VC_redist.arm64.exe",
	SHA256: "5139e1440c3a20b92153a4db561c069a0175aaf76c276c3e5b6f56099edcf4b0",
	Note:   "Microsoft's versioned URL carries the sha256",
}

// Shells an agent can run commands in.
var Shells = []string{"cmd", "powershell", "pwsh", "gitbash", "wsl"}

// WSLDistro is WSL1 Ubuntu (WSL2 needs nested virtualization, which HVF
// guests don't get).
const WSLDistro = "Ubuntu"

// MinHostFreePercent: a 16 GB Mac that is already swapping stalls badly
// once a multi-GB guest is added.
func MinHostFreePercent() int { return envInt("MIN_FREE_PERCENT", 15) }

// HostFreePercent is macOS's "memory free" level (kern.memorystatus_level).
func HostFreePercent() (int, error) {
	out, err := exec.Command("sysctl", "-n", "kern.memorystatus_level").Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// ErrLowMemory is returned (wrapped) when the host lacks headroom.
var ErrLowMemory = errors.New("host memory is low")

// AssertHostMemory refuses to start a guest when the host is short on RAM,
// unless <PREFIX>FORCE=1.
func AssertHostMemory(memMB int) error {
	if Env("FORCE") == "1" {
		return nil
	}
	level, err := HostFreePercent()
	if err != nil || level >= MinHostFreePercent() {
		return nil
	}
	return fmt.Errorf("%w (%d%% free, need %d%%) for a %d MB guest; close something or set %s=1",
		ErrLowMemory, level, MinHostFreePercent(), memMB, EnvName("FORCE"))
}

// AssertPortFree fails clearly when the SSH forward port is taken.
func AssertPortFree(port int) error {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("127.0.0.1:%d is in use (lsof -nP -iTCP:%d); set %s", port, port, EnvName("SSH_PORT"))
	}
	return listener.Close()
}
