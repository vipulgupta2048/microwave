package sshx

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
)

func TestEncodePowerShell(t *testing.T) {
	tests := map[string]string{"": "", "hi": "aABpAA==", "é": "6QA=", "😀": "PdgA3g=="}
	for in, want := range tests {
		if got := EncodePowerShell(in); got != want {
			t.Errorf("EncodePowerShell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDecodeCLIXML(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain passthrough", "just text", "just text"},
		{"error with escapes", `#< CLIXML<Objs><S S="Error">boom_x000D__x000A_</S><S S="Warning">a &lt;b&gt; &amp; &quot;c&quot; &apos;d&apos;</S></Objs>`, "boom\r\na <b> & \"c\" 'd'"},
		{"non-error streams ignored", `#< CLIXML<Objs><S S="Verbose">x</S></Objs>`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DecodeCLIXML(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBaseArgs(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	mux := BaseArgs(5*time.Second, true)
	for _, want := range []string{"IdentityAgent=none", "IdentitiesOnly=yes", "ForwardAgent=no", "HostKeyAlias=winbox", "ControlMaster=no", "ConnectTimeout=5"} {
		if !slices.Contains(mux, want) {
			t.Errorf("missing %s in %v", want, mux)
		}
	}
	if i := slices.Index(mux, "-F"); i < 0 || mux[i+1] != "/dev/null" {
		t.Errorf("-F /dev/null missing: %v", mux)
	}
	if slices.Contains(mux, "ControlMaster=yes") {
		t.Error("BaseArgs must never enable ControlMaster")
	}
	if !slices.ContainsFunc(mux, func(a string) bool { return strings.HasPrefix(a, "ControlPath=") && strings.HasSuffix(a, "/cm") }) {
		t.Errorf("mux control path: %v", mux)
	}
	if direct := BaseArgs(2*time.Second, false); !slices.Contains(direct, "ControlPath=none") || !slices.Contains(direct, "ConnectTimeout=2") {
		t.Errorf("direct: %v", direct)
	}
}

func TestUploadPayload(t *testing.T) {
	got := uploadPayload([]byte(strings.Repeat("a", 100)))
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 3 || len(lines[0]) != 76 || lines[2] != "__BOX_EOF__" {
		t.Fatalf("payload lines: %q", lines)
	}
}

func TestGuestSpecAddsSlashBeforeDrive(t *testing.T) {
	for in, want := range map[string]string{
		`C:\box\work\`: ":/C:/box/work/",
		"C:/box/work":  ":/C:/box/work",
		"/tmp/x":       ":/tmp/x",
	} {
		if got := guestSpec(in); !strings.HasSuffix(got, want) {
			t.Errorf("guestSpec(%q) = %q, want suffix %q", in, got, want)
		}
	}
}

func TestCopyToArgsDefuseHostPathAndOptions(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	args, err := copyToArgs([]string{"evil:file", "-oProxyCommand=x", "/abs/ok"}, "C:/box/work/")
	if err != nil {
		t.Fatal(err)
	}
	dashes := slices.Index(args, "--")
	if dashes < 0 {
		t.Fatalf("no -- before the operands: %v", args)
	}
	operands := args[dashes+1:]
	if len(operands) != 4 {
		t.Fatalf("operands = %v", operands)
	}
	for _, local := range operands[:3] {
		if !strings.HasPrefix(local, "/") {
			t.Errorf("local operand %q is not absolute, scp would read it as host:path or an option", local)
		}
	}
	if !strings.HasSuffix(operands[3], ":/C:/box/work/") {
		t.Errorf("guest operand = %q", operands[3])
	}
}

func TestCopyFromArgsDefuseHostPathAndOptions(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	args, err := copyFromArgs("C:/box/out.txt", "evil:out", true)
	if err != nil {
		t.Fatal(err)
	}
	dashes := slices.Index(args, "--")
	if dashes < 0 || len(args[dashes+1:]) != 2 {
		t.Fatalf("args = %v", args)
	}
	if local := args[len(args)-1]; !strings.HasPrefix(local, "/") {
		t.Errorf("local operand %q is not absolute", local)
	}
	if slices.Index(args, "-r") > dashes {
		t.Errorf("-r must come before --: %v", args)
	}
}

func TestOptsTimeoutScaling(t *testing.T) {
	t.Setenv("MICROWAVE_TIME_SCALE", "3")
	if got := (Opts{Timeout: time.Minute}).timeout(); got != 3*time.Minute {
		t.Errorf("built-in timeout = %s, want it scaled", got)
	}
	if got := (Opts{Timeout: time.Minute, NoScale: true}).timeout(); got != time.Minute {
		t.Errorf("user timeout = %s, want it final", got)
	}
	if got := (Opts{}).timeout(); got != 90*time.Second {
		t.Errorf("default timeout = %s", got)
	}
}

func TestIsTransportFailure(t *testing.T) {
	tests := []struct {
		name   string
		code   int
		stderr string
		want   bool
	}{
		{"silent 255", 255, "", true},
		{"refused", 255, "ssh: connect to host 127.0.0.1 port 42122: Connection refused\n", true},
		{"reset mid-session", 255, "client_loop: send disconnect: Broken pipe", true},
		{"guest 255 with its own message", 255, "The system cannot find the path specified.", false},
		{"guest 1", 1, "", false},
		{"ok", 0, "", false},
	}
	for _, tc := range tests {
		if got := IsTransportFailure(tc.code, tc.stderr); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestHoldActivityTouchesWhileRunning(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	if err := os.MkdirAll(config.Paths().Run, 0o700); err != nil {
		t.Fatal(err)
	}
	old := activityTick
	activityTick = 5 * time.Millisecond
	defer func() { activityTick = old }()

	stop := holdActivity()
	defer stop()
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(config.Paths().ActivityFile, past, past); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		info, err := os.Stat(config.Paths().ActivityFile)
		if err == nil && time.Since(info.ModTime()) < time.Minute {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the activity file was not refreshed while the call ran")
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	tail := &tailBuffer{limit: 4}
	tail.Write([]byte("ab"))
	tail.Write([]byte("cdef"))
	if got := tail.String(); got != "cdef" {
		t.Errorf("tail = %q", got)
	}
}

func TestMkdirLine(t *testing.T) {
	cases := map[string]string{
		"C:/box/work/r2/":   `mkdir "C:\box\work\r2" 2>nul & exit /b 0`,
		`C:\box\a b\`:       `mkdir "C:\box\a b" 2>nul & exit /b 0`,
		"C:/box/work/f.txt": "",
		`C:/box/x" & del/`:  "",
		"C:/box/%TEMP%/":    "",
	}
	for in, want := range cases {
		got, ok := mkdirLine(in)
		if (want == "") == ok || got != want {
			t.Errorf("mkdirLine(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}
