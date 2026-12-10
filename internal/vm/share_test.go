package vm

import (
	"strings"
	"testing"

	"github.com/vipulgupta2048/microwave/internal/share"
)

func TestMountLineDrive(t *testing.T) {
	state := share.State{Port: 4242}
	m := share.Mount{Spec: share.Spec{Dir: "/x", Drive: "Y:"}, Token: "abc"}
	got := mountLine(state, m)
	want := "net use Y: http://10.0.2.2:4242/abc/ /persistent:no >nul"
	if got != want {
		t.Errorf("mountLine = %q, want %q", got, want)
	}
}

func TestMountLineGuestFolder(t *testing.T) {
	state := share.State{Port: 4242}
	m := share.Mount{Spec: share.Spec{Dir: "/x", Path: `C:\work\my proj`}, Token: "abc"}
	got := mountLine(state, m)
	want := `(if not exist "C:\work" mkdir "C:\work") && mklink /D "C:\work\my proj" "\\10.0.2.2@4242\abc" >nul`
	if got != want {
		t.Errorf("mountLine = %q, want %q", got, want)
	}
}

func TestWebClientSetupLiftsTheFileSizeLimit(t *testing.T) {
	if !strings.Contains(webClientSetup, "FileSizeLimitInBytes") || !strings.Contains(webClientSetup, "net start WebClient") {
		t.Errorf("webClientSetup = %q", webClientSetup)
	}
}

func TestUpOptionsValidate(t *testing.T) {
	if err := (UpOptions{Offline: true, Shares: []share.Spec{{Dir: "/x", Drive: "Z:"}}}).Validate(); err == nil {
		t.Error("--offline with --share must be refused")
	}
	if err := (UpOptions{Offline: true}).Validate(); err != nil {
		t.Errorf("--offline alone: %v", err)
	}
	if err := (UpOptions{Shares: []share.Spec{{Dir: "/x", Drive: "Z:"}}}).Validate(); err != nil {
		t.Errorf("--share alone: %v", err)
	}
}

func TestMountScriptStopsOnFirstFailure(t *testing.T) {
	state := share.State{Port: 4242, Shares: []share.Mount{
		{Spec: share.Spec{Dir: "/x", Drive: "Y:"}, Token: "abc"},
		{Spec: share.Spec{Dir: "/z", Path: `C:\w\p`}, Token: "def"},
	}}
	lines := strings.Split(strings.TrimSuffix(mountScript(state), "\r\n"), "\r\n")
	if len(lines) != 4 || lines[0] != "@echo off" {
		t.Fatalf("script = %q", lines)
	}
	for _, line := range lines[1:] {
		if !strings.HasSuffix(line, " || exit /b 1") {
			t.Errorf("line %q does not stop on failure", line)
		}
	}
}
