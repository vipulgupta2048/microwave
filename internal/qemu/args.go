// Package qemu builds QEMU command lines. One builder, three modes:
//
//	install  boot the Windows ISO + provisioning media onto an empty disk
//	boot     cold boot a disk (used to create the warm state)
//	restore  resume the saved warm state (-incoming) on a throwaway overlay
//
// Security: user-mode networking only (no bridge), host forwards bind to
// 127.0.0.1, VNC is off unless asked for and then 127.0.0.1 + password,
// no virtual shared-folder device (opt-in shares are a host-side WebDAV
// server reached over user-mode networking, see package share), QMP is a
// unix socket inside the 0700 run dir.
package qemu

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
)

// Binary is the QEMU system emulator for Apple Silicon hosts.
const Binary = "qemu-system-aarch64"

// Mode selects what the VM is for.
type Mode string

// The three ways the VM is started.
const (
	ModeInstall Mode = "install"
	ModeBoot    Mode = "boot"
	ModeRestore Mode = "restore"
)

// Options describes one QEMU invocation.
type Options struct {
	Mode                             Mode
	Disk, Vars, QMPSocket, SerialLog string
	MemMB, SSHPort                   int
	// ISOs are install media, attached as read-only usb-storage cdroms.
	ISOs []string
	// Incoming is the warm.state path (ModeRestore).
	Incoming string
	// VNC listens on 127.0.0.1:<5900+VNCDisplay> with password=on (set over QMP).
	VNC bool
	// Offline sets SLIRP restrict=on.
	Offline bool
}

// ErrNoIncoming is returned when ModeRestore has no saved state to resume.
var ErrNoIncoming = errors.New("restore needs incoming state")

func netdev(o Options) string {
	parts := []string{"user", "id=n0", fmt.Sprintf("hostfwd=tcp:127.0.0.1:%d-:22", o.SSHPort)}
	// Guest gets no route out when offline; forwards still work.
	if o.Offline {
		parts = append(parts, "restrict=on")
	}
	return strings.Join(parts, ",")
}

func isoArgs(isos []string) []string {
	var args []string
	for i, iso := range isos {
		args = append(args,
			"-drive", fmt.Sprintf("if=none,id=cd%d,file=%s,media=cdrom,readonly=on", i, iso),
			"-device", fmt.Sprintf("usb-storage,drive=cd%d,bus=xhci.0,removable=on", i),
		)
	}
	return args
}

// Args returns the full qemu-system-aarch64 argv (without the binary).
func Args(o Options) ([]string, error) {
	if o.Mode == ModeRestore && o.Incoming == "" {
		return nil, ErrNoIncoming
	}
	vm := config.VM()
	args := []string{
		"-name", brand.Name,
		"-machine", "virt,highmem=on,gic-version=3",
		"-accel", "hvf",
		"-cpu", "host",
		"-smp", strconv.Itoa(vm.CPUs),
		"-m", strconv.Itoa(o.MemMB),
		"-nodefaults",
		"-drive", "if=pflash,format=raw,readonly=on,file=" + config.FirmwareCode(),
		"-drive", "if=pflash,format=raw,file=" + o.Vars,
		// NVMe has an inbox Windows ARM driver: no driver injection needed in
		// WinPE. cache=unsafe is fine because every run's disk is thrown away.
		"-drive", fmt.Sprintf("if=none,id=d0,file=%s,format=qcow2,cache=unsafe,discard=unmap,detect-zeroes=unmap,aio=threads", o.Disk),
		"-device", "nvme,drive=d0,serial=boxwin0",
		"-netdev", netdev(o),
		"-device", "virtio-net-pci,netdev=n0,mac=52:54:00:c0:de:01",
		"-device", "ramfb",
		"-device", "qemu-xhci,id=xhci",
		"-device", "usb-kbd,bus=xhci.0",
		"-device", "usb-tablet,bus=xhci.0",
		"-rtc", "base=utc,clock=host",
		"-qmp", fmt.Sprintf("unix:%s,server=on,wait=off", o.QMPSocket),
		"-serial", "file:" + o.SerialLog,
		"-monitor", "none",
		"-display", "none",
		"-no-user-config",
		"-msg", "timestamp=on",
	}
	args = append(args, isoArgs(o.ISOs)...)
	if o.VNC {
		// Password is set over QMP (change-vnc-password) right after start, so
		// it never appears in argv or ps output.
		args = append(args, "-vnc", fmt.Sprintf("127.0.0.1:%d,password=on", vm.VNCDisplay))
	}
	if o.Mode == ModeRestore {
		args = append(args, "-incoming", "file:"+o.Incoming)
	}
	return args, nil
}
