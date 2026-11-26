package qemu

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func base(mode Mode) Options {
	return Options{Mode: mode, Disk: "/d.qcow2", Vars: "/v.fd", QMPSocket: "/run/qmp.sock",
		SerialLog: "/run/serial.log", MemMB: 2560, SSHPort: 42122}
}

func has(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestArgs(t *testing.T) {
	restore := base(ModeRestore)
	restore.Incoming = "/warm.state"
	offline := base(ModeBoot)
	offline.Offline = true
	vnc := base(ModeBoot)
	vnc.VNC = true
	isos := base(ModeInstall)
	isos.ISOs = []string{"/a.iso", "/b.iso"}

	tests := []struct {
		name     string
		opts     Options
		want     [][2]string
		wantNone []string
	}{
		{"restore", restore, [][2]string{{"-incoming", "file:/warm.state"}, {"-name", "microwave"}, {"-device", "nvme,drive=d0,serial=boxwin0"}}, nil},
		{"boot has no incoming", base(ModeBoot), nil, []string{"-incoming", "-vnc", "usb-storage"}},
		{"offline", offline, [][2]string{{"-netdev", "user,id=n0,hostfwd=tcp:127.0.0.1:42122-:22,restrict=on"}}, nil},
		{"online", base(ModeBoot), [][2]string{{"-netdev", "user,id=n0,hostfwd=tcp:127.0.0.1:42122-:22"}}, nil},
		{"vnc", vnc, [][2]string{{"-vnc", "127.0.0.1:53,password=on"}}, nil},
		{"isos", isos, [][2]string{
			{"-drive", "if=none,id=cd0,file=/a.iso,media=cdrom,readonly=on"},
			{"-device", "usb-storage,drive=cd1,bus=xhci.0,removable=on"}}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args, err := Args(tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if !has(args, w[0], w[1]) {
					t.Errorf("missing %v in %v", w, args)
				}
			}
			for _, n := range tc.wantNone {
				if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, n) }) {
					t.Errorf("unexpected %q in %v", n, args)
				}
			}
		})
	}
}

func TestArgsRestoreNeedsIncoming(t *testing.T) {
	if _, err := Args(base(ModeRestore)); !errors.Is(err, ErrNoIncoming) {
		t.Fatalf("got %v", err)
	}
}
