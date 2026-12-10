package desktop

import (
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

func TestKeyChord(t *testing.T) {
	tests := []struct {
		in, want string
		fail     bool
	}{
		{"enter", "ret", false},
		{"space", "spc", false},
		{"esc", "esc", false},
		{"ctrl+c", "ctrl-c", false},
		{"meta_l-up", "meta_l-up", false},
		{"f5", "f5", false},
		{"Ctrl+C", "", true},
		{"ctrl+", "", true},
		{"a b", "", true},
		{"", "", true},
	}
	for _, tc := range tests {
		got, err := KeyChord(tc.in)
		if (err != nil) != tc.fail || got != tc.want {
			t.Errorf("KeyChord(%q) = %q, %v; want %q fail=%v", tc.in, got, err, tc.want, tc.fail)
		}
	}
}

func TestTerminalCommandPlain(t *testing.T) {
	tests := []struct{ shell, command, want string }{
		{"cmd", `dir "C:\Program Files"`, `dir "C:\Program Files"`},
		{"powershell", "Get-Date", `powershell.exe -NoLogo -NoExit -Command "Get-Date"`},
		{"pwsh", "Get-Date; ls", `"C:\Program Files\PowerShell\7\pwsh.exe" -NoLogo -NoExit -Command "Get-Date; ls"`},
		{"gitbash", "echo hi && ls", `"C:\Program Files\Git\bin\bash.exe" --login -i -c "echo hi && ls"`},
		{"wsl", "htop", `wsl.exe -d Ubuntu -u root -- bash -lc "htop"`},
	}
	for _, tc := range tests {
		got, err := TerminalCommand(tc.shell, tc.command)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.shell, got, err, tc.want)
		}
	}
}

func TestTerminalCommandEncodesUnsafeCommands(t *testing.T) {
	unsafe := []string{`echo "Zoë O'Brien 测试" & dir`, `cd C:\x\`, "a\nb"}
	for _, command := range unsafe {
		ps, err := TerminalCommand("powershell", command)
		if err != nil || !strings.Contains(ps, "-EncodedCommand ") || strings.ContainsAny(ps, "\"\n") {
			t.Errorf("powershell %q -> %q, %v", command, ps, err)
		}
		for _, shell := range []string{"gitbash", "wsl"} {
			got, err := TerminalCommand(shell, command)
			if err != nil {
				t.Fatal(err)
			}
			m := regexp.MustCompile(`\. <\(echo (\S+) \| base64 -d\)`).FindStringSubmatch(got)
			if m == nil {
				t.Fatalf("%s %q -> %q", shell, command, got)
			}
			if raw, _ := base64.StdEncoding.DecodeString(m[1]); string(raw) != command {
				t.Errorf("%s decoded %q", shell, raw)
			}
			// Only the two quotes around -c's argument may remain.
			if strings.Count(strings.TrimPrefix(got, `"C:\Program Files\Git\bin\bash.exe"`), `"`) != 2 {
				t.Errorf("%s: stray quotes in %q", shell, got)
			}
		}
	}
}

func TestTerminalCommandUnknownShell(t *testing.T) {
	if _, err := TerminalCommand("fish", "ls"); err == nil {
		t.Error("expected an error")
	}
}

func TestBatchFile(t *testing.T) {
	got := batchFile("echo 100% done\nwt.exe a;b")
	want := "@echo off\r\necho 100%% done\r\nwt.exe a;b\r\n"
	if got != want {
		t.Errorf("batchFile = %q, want %q", got, want)
	}
}

func TestParseClipboard(t *testing.T) {
	text, done, err := parseClipboard("CLIP:" + base64.StdEncoding.EncodeToString([]byte("héllo 测试")))
	if !done || err != nil || text != "héllo 测试" {
		t.Errorf("clip: %q %v %v", text, done, err)
	}
	if _, done, err := parseClipboard("ERR: boom\r\n"); !done || err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err: %v %v", done, err)
	}
	if _, done, _ := parseClipboard(""); done {
		t.Error("empty output means not answered yet")
	}
	if text, done, err := parseClipboard("CLIP:"); !done || err != nil || text != "" {
		t.Errorf("empty clipboard: %q %v %v", text, done, err)
	}
}

func TestCheckPoint(t *testing.T) {
	for _, ok := range [][2]int{{0, 0}, {799, 599}, {400, 300}} {
		if err := CheckPoint(ok[0], ok[1]); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][2]int{{-1, 0}, {0, -1}, {800, 0}, {0, 600}} {
		err := CheckPoint(bad[0], bad[1])
		if err == nil || !strings.Contains(err.Error(), "outside the 800x600 screen") {
			t.Errorf("%v: want out-of-range error, got %v", bad, err)
		}
	}
}

func TestCheckButtonAndScroll(t *testing.T) {
	for _, button := range []string{"left", "right", "middle"} {
		if err := CheckButton(button); err != nil {
			t.Errorf("%s: %v", button, err)
		}
	}
	if err := CheckButton("back"); err == nil {
		t.Error("unknown button must fail")
	}
	if err := CheckScroll("down", 3); err != nil {
		t.Error(err)
	}
	for _, bad := range []struct {
		direction string
		amount    int
	}{{"left", 3}, {"up", 0}, {"up", MaxScroll + 1}} {
		if err := CheckScroll(bad.direction, bad.amount); err == nil {
			t.Errorf("%+v must fail", bad)
		}
	}
}
