package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/lock"
)

func TestJudge(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	idle := 10 * time.Minute
	tests := []struct {
		name      string
		now       time.Time
		last      time.Time
		limit     time.Duration
		connected bool
		want      verdict
	}{
		{"fresh", start.Add(time.Minute), start, idle, false, verdict{}},
		{"idle past limit", start.Add(11 * time.Minute), start, idle, false, verdict{Stop: true, Reason: "idle for 10m0s"}},
		{"recent activity", start.Add(11 * time.Minute), start.Add(5 * time.Minute), idle, false, verdict{}},
		{"ssh session is activity", start.Add(30 * time.Minute), start, idle, true, verdict{Touch: true}},
		{"lifetime cap beats activity", start.Add(4*time.Hour + time.Second), start, idle, true, verdict{Stop: true, Reason: "lifetime cap"}},
		{"idle stop disabled", start.Add(time.Hour), start, 0, false, verdict{}},
	}
	for _, tc := range tests {
		if got := judge(tc.now, start, tc.last, tc.limit, tc.connected); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestEstablishedBeyondMaster(t *testing.T) {
	header := "COMMAND PID USER FD TYPE NODE NAME"
	master := "qemu 100 me 20u IPv4 TCP 127.0.0.1:42122->127.0.0.1:50000 (ESTABLISHED)"
	session := "qemu 100 me 21u IPv4 TCP 127.0.0.1:42122->127.0.0.1:50001 (ESTABLISHED)"
	if establishedBeyondMaster("") {
		t.Error("empty output is not a connection")
	}
	if establishedBeyondMaster(header + "\n" + master + "\n") {
		t.Error("header + master only is idle")
	}
	if !establishedBeyondMaster(header + "\n" + master + "\n" + session + "\n") {
		t.Error("a second connection is activity")
	}
}

func TestParsePids(t *testing.T) {
	got := parsePids("123\n\n456\nnope\n1\n789\n", 456)
	if len(got) != 2 || got[0] != 123 || got[1] != 789 {
		t.Errorf("parsePids = %v", got)
	}
}

func TestQEMUPatternEscapesHome(t *testing.T) {
	pattern := regexp.MustCompile(qemuPattern("/Users/a.b/.cache/microwave"))
	if !pattern.MatchString("qemu-system-aarch64 -drive file=/Users/a.b/.cache/microwave/run/overlay.qcow2") {
		t.Errorf("pattern %q misses our qemu", pattern)
	}
	if pattern.MatchString("qemu-system-aarch64 -drive file=/Users/aXb/.cache/microwave/x") {
		t.Errorf("pattern %q is not escaped", pattern)
	}
}

func TestQEMUPatternIsAnchored(t *testing.T) {
	pattern := regexp.MustCompile(qemuPattern("/Users/a/.cache/microwave"))
	tests := []struct {
		name, command string
		want          bool
	}{
		{"bare binary", "qemu-system-aarch64 -M virt -drive file=/Users/a/.cache/microwave/run/overlay.qcow2", true},
		{"full path", "/opt/homebrew/bin/qemu-system-aarch64 -qmp unix:/Users/a/.cache/microwave/run/qmp.sock", true},
		{"another home with our name as a prefix", "qemu-system-aarch64 -drive file=/Users/a/.cache/microwave2/run/x", false},
		{"home without the slash", "qemu-system-aarch64 -name /Users/a/.cache/microwave", false},
		{"a tail on the log", "tail -f qemu-system-aarch64.log /Users/a/.cache/microwave/logs/x", false},
		{"an editor with both words", "vim qemu-system-aarch64 /Users/a/.cache/microwave/notes", false},
		{"similarly named binary", "qemu-system-aarch64-extra /Users/a/.cache/microwave/run/x", false},
	}
	for _, tc := range tests {
		if got := pattern.MatchString(tc.command); got != tc.want {
			t.Errorf("%s: matched=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIsQEMUCommand(t *testing.T) {
	for comm, want := range map[string]bool{
		"/opt/homebrew/bin/qemu-system-aarch64": true,
		"qemu-system-aarch64":                   true,
		"/usr/bin/vim":                          false,
		"/usr/bin/tail":                         false,
		"":                                      false,
	} {
		if got := isQEMUCommand(comm); got != want {
			t.Errorf("isQEMUCommand(%q) = %v, want %v", comm, got, want)
		}
	}
}

func TestHasActiveLease(t *testing.T) {
	if hasActiveLease(nil) {
		t.Error("no holders is not activity")
	}
	if hasActiveLease([]lock.Holder{{PID: 1, Waiting: true}}) {
		t.Error("a waiting lease is not activity")
	}
	if !hasActiveLease([]lock.Holder{{PID: 1, Waiting: true}, {PID: 2, Mode: lock.ModeText}}) {
		t.Error("a live lease means someone is mid-call, even when no extra TCP connection shows")
	}
}

// Running means ready: QEMU alive while Up is still restoring must not read
// as a usable VM.
func TestRunningNeedsTheReadyFile(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	paths := config.Paths()
	if err := os.MkdirAll(paths.Run, 0o700); err != nil {
		t.Fatal(err)
	}
	if Running() {
		t.Fatal("no pidfile: not running")
	}
	pid := fmt.Sprintf(`{"supervisorPid":%d,"qemuPid":%d}`, os.Getpid(), os.Getpid())
	if err := os.WriteFile(paths.PidFile, []byte(pid), 0o600); err != nil {
		t.Fatal(err)
	}
	if Running() {
		t.Error("QEMU alive but not ready is not running")
	}
	if err := writeReadyFile(Ready{SSHPort: 1}); err != nil {
		t.Fatal(err)
	}
	if !Running() {
		t.Error("QEMU alive and ready is running")
	}
}

func TestIsSupervisorCommand(t *testing.T) {
	if !isSupervisorCommand(`/usr/local/bin/microwave __supervise {"args":[]}`) {
		t.Error("supervisor not recognized")
	}
	if isSupervisorCommand("/usr/bin/vim notes.txt") {
		t.Error("a recycled pid must not be taken for the supervisor")
	}
}

func TestClockScript(t *testing.T) {
	script := clockScript(time.Date(2026, 11, 26, 10, 30, 5, 123_000_000, time.FixedZone("x", 3600)))
	if script != "date 11-26-2026 & time 09:30:05.12" {
		t.Errorf("script = %s", script)
	}
}

func TestNewVNCPassword(t *testing.T) {
	a, err := newVNCPassword()
	if err != nil || len(a) != 8 {
		t.Fatalf("password %q err %v", a, err)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{8}$`).MatchString(a) {
		t.Errorf("unexpected characters in %q", a)
	}
	if b, _ := newVNCPassword(); a == b {
		t.Error("passwords should differ")
	}
}

func TestReadyNeverSerializesPassword(t *testing.T) {
	data, err := json.Marshal(Ready{VNCPassword: "secret12", SSHPort: 1})
	if err != nil || strings.Contains(string(data), "secret12") {
		t.Errorf("password leaked: %s (%v)", data, err)
	}
}
