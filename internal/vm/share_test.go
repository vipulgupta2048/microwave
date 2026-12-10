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
	want := `mklink /D "C:\work\my proj" "\\10.0.2.2@4242\abc" >nul`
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
