package ops

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
)

func TestParseCopy(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want CopyPlan
		fail bool
	}{
		{"in", []string{"./app.zip", "win:C:/box/work/"}, CopyPlan{ToGuest, []string{"./app.zip"}, "C:/box/work/"}, false},
		{"in many", []string{"a", "b", "WIN:C:/box/"}, CopyPlan{ToGuest, []string{"a", "b"}, "C:/box/"}, false},
		{"out", []string{"win:C:/box/out.txt", "./out.txt"}, CopyPlan{FromGuest, []string{"C:/box/out.txt"}, "./out.txt"}, false},
		{"both guest", []string{"win:C:/a", "win:C:/b"}, CopyPlan{}, true},
		{"neither", []string{"a", "b"}, CopyPlan{}, true},
		{"mixed sources", []string{"win:C:/a", "b", "./dst"}, CopyPlan{}, true},
		{"too few", []string{"a"}, CopyPlan{}, true},
	}
	for _, c := range cases {
		got, err := ParseCopy(c.args)
		if (err != nil) != c.fail {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if !c.fail && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestParseEnv(t *testing.T) {
	env, err := ParseEnv([]string{"MODE=test", "EMPTY=", "URL=a=b"})
	if err != nil || env["MODE"] != "test" || env["EMPTY"] != "" || env["URL"] != "a=b" || len(env) != 3 {
		t.Fatalf("env = %v, err = %v", env, err)
	}
	for _, bad := range []string{"NOEQUALS", "1BAD=x", "A-B=x", "=x"} {
		if _, err := ParseEnv([]string{bad}); err == nil {
			t.Errorf("ParseEnv(%q) should fail", bad)
		}
	}
}

func TestJoinCommand(t *testing.T) {
	if got := JoinCommand([]string{`dir "C:\a b"`}); got != `dir "C:\a b"` {
		t.Errorf("single word must pass verbatim, got %q", got)
	}
	if got := JoinCommand([]string{"echo", "hello world", `"q"`}); got != `echo "hello world" "q"` {
		t.Errorf("got %q", got)
	}
}

func TestCappedBuffer(t *testing.T) {
	var buf CappedBuffer
	chunk := strings.Repeat("x", 150*1024)
	buf.Write([]byte(chunk))
	buf.Write([]byte(chunk))
	out := buf.String()
	if !strings.Contains(out, "truncated") || len(out) > MaxOutput+100 || buf.Dropped != 100*1024 {
		t.Fatalf("len=%d dropped=%d", len(out), buf.Dropped)
	}
	if got := Cap("short"); got != "short" {
		t.Fatal("short strings must pass through")
	}
	if !strings.Contains(Cap(strings.Repeat("é", MaxOutput)), "truncated") {
		t.Fatal("long strings must be noted")
	}
}

func writeHolder(t *testing.T, name, body string) {
	t.Helper()
	dir := config.Paths().Holders
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestExecBudgetKeepsTheUserTimeoutExact(t *testing.T) {
	t.Setenv("MICROWAVE_TIME_SCALE", "3")
	if got := ExecBudget(10 * time.Minute); got != 10*time.Minute+3*UpBudget {
		t.Errorf("budget = %s, want the timeout plus a scaled start budget", got)
	}
	t.Setenv("MICROWAVE_TIME_SCALE", "1")
	if got := ExecBudget(time.Minute); got != time.Minute+UpBudget {
		t.Errorf("budget = %s", got)
	}
}

func TestRequireNoAdmin(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	if err := RequireNoAdmin(); err != nil {
		t.Fatalf("no holders: %v", err)
	}
	other := os.Getppid() // a live process that is not us
	text := `{"pid":` + strconv.Itoa(other) + `,"seq":1,"purpose":"exec","mode":"text","at":1}`
	writeHolder(t, strconv.Itoa(other)+"-1.json", text)
	if err := RequireNoAdmin(); err != nil {
		t.Errorf("a text lease must not stop `up`: %v", err)
	}
	waiting := `{"pid":` + strconv.Itoa(other) + `,"seq":2,"purpose":"bench","mode":"admin","at":1,"waiting":true}`
	writeHolder(t, strconv.Itoa(other)+"-2.json", waiting)
	if err := RequireNoAdmin(); err != nil {
		t.Errorf("a waiting admin does not own the VM yet: %v", err)
	}
	admin := `{"pid":` + strconv.Itoa(other) + `,"seq":3,"purpose":"setup","mode":"admin","at":1}`
	writeHolder(t, strconv.Itoa(other)+"-3.json", admin)
	err := RequireNoAdmin()
	if err == nil || !strings.Contains(err.Error(), "setup") {
		t.Errorf("an admin lease must refuse the start, naming it: %v", err)
	}
}

// Another call of the same MCP process is another user: `down` must see it.
func TestOtherHoldersCountsOurOwnProcessLeases(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	me := strconv.Itoa(os.Getpid())
	writeHolder(t, me+"-1.json", `{"pid":`+me+`,"seq":1,"purpose":"mcp exec","mode":"text","at":1}`)
	if got := OtherHolders(); len(got) != 1 {
		t.Errorf("OtherHolders = %+v, want the in-process lease", got)
	}
}
