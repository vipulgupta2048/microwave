package image

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/qemu"
)

// Check is one host requirement and how to fix it when it fails.
type Check struct {
	Name   string
	OK     bool
	Detail string
	Fix    string
}

const (
	// minQEMUMajor/minQEMUMinor: 11.1 added HVF vGIC support; saving and
	// restoring a running HVF guest was verified on 11.1.3. Older releases
	// were not tested.
	minQEMUMajor = 11
	minQEMUMinor = 1
	// minFreeDiskBytes covers a first build once the ISO is on disk: a
	// ~18 GB base image, the warm overlay (~3-4 GB), the 2.6 GB state file
	// and headroom. isoBytes is added while the ISO still has to come.
	minFreeDiskBytes = 30 << 30
	isoBytes         = 9 << 30
	// minRAMBytes: a 3 GB build guest next to macOS needs headroom.
	minRAMBytes = 8 << 30
)

var qemuVersionPattern = regexp.MustCompile(`version (\d+)\.(\d+)(?:\.(\d+))?`)

// qemuVersion is a parsed "QEMU emulator version 11.1.3".
type qemuVersion struct{ Major, Minor, Patch int }

func (v qemuVersion) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// atLeast reports whether v >= major.minor.
func (v qemuVersion) atLeast(major, minor int) bool {
	if v.Major != major {
		return v.Major > major
	}
	return v.Minor >= minor
}

// parseQEMUVersion reads the first line of `qemu-system-aarch64 --version`.
func parseQEMUVersion(output string) (qemuVersion, error) {
	match := qemuVersionPattern.FindStringSubmatch(output)
	if match == nil {
		return qemuVersion{}, fmt.Errorf("no version in %q", strings.TrimSpace(output))
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	return qemuVersion{major, minor, patch}, nil
}

// Doctor runs every host check. It never starts a guest or downloads.
func Doctor() []Check {
	return []Check{
		checkArch(),
		checkQEMU(),
		checkHVF(),
		checkFirmware(),
		checkDisk(),
		checkRAM(),
		checkHdiutil(),
		checkMacOS(),
		checkLowPower(),
	}
}

func checkArch() Check {
	check := Check{Name: "Apple Silicon", OK: runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"}
	check.Detail = runtime.GOOS + "/" + runtime.GOARCH
	if !check.OK {
		check.Fix = "this tool runs Windows 11 ARM under HVF and needs a Mac with Apple Silicon"
	}
	return check
}

func checkQEMU() Check {
	check := Check{Name: "QEMU >= 11.1", Fix: "brew install qemu (or brew upgrade qemu)"}
	out, err := exec.Command(qemu.Binary, "--version").Output()
	if err != nil {
		check.Detail = qemu.Binary + " not found"
		return check
	}
	version, err := parseQEMUVersion(string(out))
	if err != nil {
		check.Detail = err.Error()
		return check
	}
	check.Detail = version.String()
	check.OK = version.atLeast(minQEMUMajor, minQEMUMinor)
	if check.OK {
		check.Fix = ""
	}
	if _, err := exec.LookPath("qemu-img"); err != nil {
		check.OK = false
		check.Detail += ", qemu-img not found"
		check.Fix = "brew reinstall qemu"
	}
	return check
}

func checkHVF() Check {
	check := Check{Name: "Hypervisor", Fix: "HVF is unavailable; run on bare metal, not inside a VM"}
	out, err := exec.Command("sysctl", "-n", "kern.hv_support").Output()
	if err != nil {
		check.Detail = "sysctl kern.hv_support failed"
		return check
	}
	value := strings.TrimSpace(string(out))
	check.OK = value == "1"
	check.Detail = "kern.hv_support=" + value
	if check.OK {
		check.Fix = ""
	}
	return check
}

func checkFirmware() Check {
	check := Check{Name: "UEFI firmware", OK: true, Fix: "brew reinstall qemu"}
	for _, path := range []string{config.FirmwareCode(), config.FirmwareVarsTemplate()} {
		if _, err := os.Stat(path); err != nil {
			check.OK = false
			check.Detail = "missing " + path
			return check
		}
	}
	check.Detail = filepath.Dir(config.FirmwareCode())
	check.Fix = ""
	return check
}

// nearestExisting walks up from path to the first directory that exists, so
// the free-space check works before the first build created Home.
func nearestExisting(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

func checkDisk() Check {
	home := config.Home()
	check := Check{Name: "Free disk", Fix: fmt.Sprintf("free space on the volume holding %s, or set %s to a bigger volume", home, config.EnvName("HOME"))}
	free, err := freeBytes(home)
	if err != nil {
		check.Detail = err.Error()
		return check
	}
	need := uint64(minFreeDiskBytes)
	if _, err := os.Stat(filepath.Join(config.Paths().Downloads, config.WindowsISO.Name)); err != nil {
		need += isoBytes
	}
	if imageBuilt() {
		need = 0
	}
	check.OK = free >= need
	check.Detail = fmt.Sprintf("%.0f GB free (a first build needs %d GB)", float64(free)/(1<<30), need>>30)
	if check.OK {
		check.Fix = ""
	}
	return check
}

func checkRAM() Check {
	check := Check{Name: "RAM", Fix: "the guest needs 3 GB while building; close apps or use a Mac with 8 GB or more"}
	out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		check.Detail = "sysctl hw.memsize failed"
		return check
	}
	total, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		check.Detail = err.Error()
		return check
	}
	check.OK = total >= minRAMBytes
	check.Detail = fmt.Sprintf("%.0f GB", float64(total)/(1<<30))
	if free, err := config.HostFreePercent(); err == nil {
		check.Detail += fmt.Sprintf(", %d%% free now", free)
	}
	if check.OK {
		check.Fix = ""
	}
	return check
}

func checkHdiutil() Check {
	check := Check{Name: "hdiutil", Fix: "hdiutil ships with macOS; /usr/bin must be on PATH"}
	path, err := exec.LookPath("hdiutil")
	if err != nil {
		check.Detail = "not found"
		return check
	}
	check.OK, check.Detail, check.Fix = true, path, ""
	return check
}

func checkMacOS() Check {
	check := Check{Name: "macOS", OK: true}
	out, err := exec.Command("sw_vers", "-productVersion").Output()
	if err != nil {
		check.Detail = "unknown"
		return check
	}
	check.Detail = strings.TrimSpace(string(out))
	return check
}

// checkLowPower is a note, never a failure: Low Power Mode throttles the CPU
// (restores took 80 s instead of ~10) but everything still works, because
// every timeout is scaled by config.TimeScale.
func checkLowPower() Check {
	check := Check{Name: "Low Power Mode", OK: true, Detail: "off"}
	if config.LowPower() {
		check.Detail = "on: the guest runs slower; timeouts are scaled x3"
		check.Fix = "turn off Low Power Mode in System Settings > Battery for faster restores"
	}
	return check
}

// freeBytes is the space available to us on the volume holding path.
func freeBytes(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(nearestExisting(path), &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// imageBuilt: once the warm state exists, only runs need disk (overlays).
func imageBuilt() bool {
	_, err := os.Stat(config.Paths().WarmState)
	return err == nil
}
