package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
	"github.com/vipulgupta2048/microwave/internal/shell"
	"github.com/vipulgupta2048/microwave/internal/ui"
	"github.com/vipulgupta2048/microwave/internal/vm"
	"github.com/vipulgupta2048/microwave/internal/winiso"
)

// fakeApp builds an app whose output goes to buffers, in plain-text mode.
func fakeApp(jsonMode bool) (*app, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	out := &ui.Out{JSON: jsonMode, W: &stdout, Err: &stderr}
	return &app{out: out}, &stdout, &stderr
}

func sampleReady() vm.Ready {
	return vm.Ready{PrepareMs: 300, QMPMs: 500, RestoreMs: 3400, SSHReadyMs: 5900, TotalMs: 6200,
		SSHMaster: true, ClockSynced: true, SSHPort: 42122}
}

func TestExecArgs(t *testing.T) {
	got, err := parseExec("powershell", "C:/box", []string{"A=1", "B=two words"}, time.Minute)
	if err != nil || got.env["B"] != "two words" || got.shell != "powershell" || got.cwd != "C:/box" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	for name, args := range map[string]func() error{
		"shell":   func() error { _, err := parseExec("fish", "", nil, time.Minute); return err },
		"env":     func() error { _, err := parseExec("cmd", "", []string{"oops"}, time.Minute); return err },
		"timeout": func() error { _, err := parseExec("cmd", "", nil, 0); return err },
	} {
		if args() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestUpStepsSplitCumulativeTimes(t *testing.T) {
	rows := upSteps(sampleReady())
	want := []time.Duration{300, 3100, 2500, 300}
	for i, row := range rows {
		if row.D != want[i]*time.Millisecond {
			t.Errorf("%s = %v, want %v ms", row.Label, row.D, want[i])
		}
	}
}

func TestUpOutputNoColor(t *testing.T) {
	a, stdout, stderr := fakeApp(false)
	a.out.Steps(upSteps(sampleReady()))
	a.upReceipt(sampleReady(), false)
	t.Logf("\n--- microwave up (stderr) ---\n%s--- (stdout) ---\n%s", stderr, stdout)
	if !strings.HasPrefix(stdout.String(), "⊞ Windows ready in 6.2s\n") {
		t.Fatalf("receipt: %q", stdout)
	}
	if !strings.Contains(stdout.String(), "next: microwave exec -- ver") || !strings.Contains(stderr.String(), "✓ restore") {
		t.Fatalf("missing next hint or step list:\n%s\n%s", stdout, stderr)
	}
}

func TestStatusOutputNoColor(t *testing.T) {
	a, stdout, _ := fakeApp(false)
	now := time.UnixMilli(1_000_000)
	info := vm.StatusInfo{Running: true, Ready: &vm.Ready{SSHPort: 42122}, QEMUPid: 81234,
		StartedAt: now.UnixMilli() - 134_000,
		Users:     []lock.Holder{{PID: 1, Purpose: "exec"}, {PID: 2, Purpose: "term open"}},
		Image:     &vm.ImageMeta{MemMB: 2560, CPUs: 4}}
	a.printStatus(info, true, now)
	t.Logf("\n--- microwave status ---\n%s", stdout)
	for _, want := range []string{"STATE", "● ready", "2m 14s", ":42122", "81234", "2 (exec, term open)", "4 cpu"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("status missing %q:\n%s", want, stdout)
		}
	}
}

func TestStatusJSON(t *testing.T) {
	a, stdout, _ := fakeApp(true)
	a.printStatus(vm.StatusInfo{}, true, time.Now())
	var obj map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &obj); err != nil || obj["running"] != false || obj["users"] == nil {
		t.Fatalf("status json: %v %s", err, stdout)
	}
}

func TestBenchStats(t *testing.T) {
	var values []time.Duration
	for i := 1; i <= 10; i++ {
		values = append(values, time.Duration(i)*time.Second)
	}
	got := summarize(values)
	if got.Median != 5500*time.Millisecond || got.P95 != 10*time.Second || got.Max != 10*time.Second {
		t.Fatalf("stats = %+v", got)
	}
	slow := benchReport{Rounds: []round{{Up: 70 * time.Second}}}
	if slow.verdict() == "" {
		t.Fatal("a 70 s round must fail")
	}
	if (benchReport{Rounds: []round{{Up: time.Second}}, Leftover: []int{9}}).verdict() == "" {
		t.Fatal("leftover QEMU must fail")
	}
	if (benchReport{Rounds: []round{{Up: 8 * time.Second}}}).verdict() != "" {
		t.Fatal("a fast clean run must pass")
	}
}

func TestClassify(t *testing.T) {
	parent := context.Background()
	expired, cancel := context.WithTimeout(parent, time.Nanosecond)
	defer cancel()
	<-expired.Done()
	var exit *exitError
	if err := classify(parent, expired, "up", time.Second, errors.New("x")); !errors.As(err, &exit) || exit.code != exitDeadline {
		t.Errorf("deadline: %v", err)
	}
	cancelled, stop := context.WithCancel(parent)
	stop()
	if err := classify(cancelled, cancelled, "up", time.Second, errors.New("x")); !errors.As(err, &exit) || exit.code != exitSignal {
		t.Errorf("signal: %v", err)
	}
	if err := classify(parent, parent, "up", time.Second, errors.New("x")); !errors.As(err, &exit) || exit.code != exitFailed {
		t.Errorf("failure: %v", err)
	}
	if err := classify(parent, parent, "up", time.Second, usagef("bad")); !errors.As(err, &exit) || exit.code != exitUsage {
		t.Errorf("usage: %v", err)
	}
}

func TestCopyCommandParsing(t *testing.T) {
	plan, err := ops.ParseCopy([]string{"./app.zip", "win:C:/box/work/"})
	if err != nil || plan.Direction != ops.ToGuest || plan.Dest != "C:/box/work/" {
		t.Fatalf("plan %+v err %v", plan, err)
	}
}

func TestClassifyISOInput(t *testing.T) {
	url, file := classifyISOInput(" \"https://example.com/win.iso\"\n")
	if url != "https://example.com/win.iso" || file != "" {
		t.Errorf("url: %q %q", url, file)
	}
	url, file = classifyISOInput("/tmp/win.iso\n")
	if url != "" || file != "/tmp/win.iso" {
		t.Errorf("file: %q %q", url, file)
	}
	if url, file = classifyISOInput("  \n"); url != "" || file != "" {
		t.Error("blank input must be empty")
	}
}

func TestParsePointAndKeys(t *testing.T) {
	if x, y, err := parsePoint("400", "300"); err != nil || x != 400 || y != 300 {
		t.Fatalf("%d %d %v", x, y, err)
	}
	for _, bad := range [][2]string{{"a", "1"}, {"-1", "0"}, {"9999", "0"}} {
		if _, _, err := parsePoint(bad[0], bad[1]); err == nil {
			t.Errorf("%v should fail", bad)
		}
	}
}

func TestRootHasEveryCommand(t *testing.T) {
	a, _, _ := fakeApp(false)
	root := a.root()
	for _, name := range []string{"setup", "doctor", "up", "down", "status", "reset", "exec", "shell", "cp", "screenshot", "vnc", "term", "bench", "mcp", "skill", "version", "__supervise"} {
		if cmd, _, err := root.Find([]string{name}); err != nil || cmd.Name() != name {
			t.Errorf("missing command %q", name)
		}
	}
	if !hasArg([]string{"up", "--json"}, "--json") || hasArg([]string{"exec", "--", "--json"}, "--json") {
		t.Error("hasArg must stop at --")
	}
}

// jsonObjects decodes every JSON object a command wrote to stdout.
func jsonObjects(t *testing.T, raw *bytes.Buffer) []map[string]any {
	t.Helper()
	var objects []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw.Bytes()))
	for decoder.More() {
		var object map[string]any
		if err := decoder.Decode(&object); err != nil {
			t.Fatalf("stdout is not JSON objects: %v\n%s", err, raw)
		}
		objects = append(objects, object)
	}
	return objects
}

func TestExecTimeoutKeepsPartialOutputAndExits124(t *testing.T) {
	a, stdout, _ := fakeApp(true)
	timeout := fmt.Errorf("%w after 1s", shell.ErrTimeout)
	err := a.reportExec("cmd", 124, timeout, "half of the output", "warning", time.Second)
	var exit *exitError
	if !errors.As(err, &exit) || exit.code != exitDeadline || !exit.silent {
		t.Fatalf("err = %v, want a silent exit 124 (the JSON object is the report)", err)
	}
	objects := jsonObjects(t, stdout)
	if len(objects) != 1 {
		t.Fatalf("--json must print exactly one object, got %d: %s", len(objects), stdout)
	}
	got := objects[0]
	if got["stdout"] != "half of the output" || got["stderr"] != "warning" || got["timedOut"] != true || got["exitCode"] != float64(124) || got["ok"] != false {
		t.Errorf("result = %v", got)
	}
}

func TestExecTimeoutOutsideJSONExplainsAndExits124(t *testing.T) {
	a, stdout, _ := fakeApp(false)
	err := a.reportExec("cmd", 124, fmt.Errorf("%w after 1s", shell.ErrTimeout), "", "", time.Second)
	var exit *exitError
	if !errors.As(err, &exit) || exit.code != exitDeadline || exit.silent {
		t.Fatalf("err = %v, want exit 124 with a message", err)
	}
	if !strings.Contains(err.Error(), "timed out") || stdout.Len() != 0 {
		t.Errorf("message %q stdout %q", err, stdout)
	}
}

func TestExecOtherErrorsAreNotReportedAsResults(t *testing.T) {
	a, stdout, _ := fakeApp(true)
	boom := errors.New("ssh to the guest failed")
	if err := a.reportExec("cmd", 125, boom, "", "", time.Second); !errors.Is(err, boom) || stdout.Len() != 0 {
		t.Errorf("err %v stdout %q", err, stdout)
	}
	if err := a.reportExec("cmd", 7, nil, "", "", time.Second); err == nil {
		t.Error("a guest exit code passes through")
	}
}

func TestScreenshotOpenFailureIsOneJSONObject(t *testing.T) {
	a, stdout, _ := fakeApp(true)
	a.reportShot("screenshot", "/tmp/shot.png", errors.New("open: no such app"))
	objects := jsonObjects(t, stdout)
	if len(objects) != 1 {
		t.Fatalf("got %d objects: %s", len(objects), stdout)
	}
	if objects[0]["ok"] != true || objects[0]["path"] != "/tmp/shot.png" || objects[0]["openError"] != "open: no such app" {
		t.Errorf("object = %v", objects[0])
	}
}

func TestDownJSONAlwaysHasLeftover(t *testing.T) {
	a, stdout, _ := fakeApp(true)
	a.out.Emit("down", downResult{TeardownMs: 5, Leftover: nonNil(nil)})
	if !strings.Contains(stdout.String(), `"leftover":[]`) {
		t.Errorf("down json lacks leftover: %s", stdout)
	}
}

func TestDownLeftoverIsReportedInTheOneJSONObject(t *testing.T) {
	a, stdout, _ := fakeApp(true)
	cause := errors.New("1 leftover process(es)")
	err := a.downFailed(downResult{TeardownMs: 9, Leftover: []int{4242}, WasRunning: true}, cause)
	var exit *exitError
	if !errors.As(err, &exit) || !exit.silent || exit.code != exitFailed {
		t.Fatalf("err = %v, want a silent exit 1 (no second error object)", err)
	}
	objects := jsonObjects(t, stdout)
	if len(objects) != 1 || objects[0]["ok"] != false {
		t.Fatalf("objects = %v", objects)
	}
	if left, _ := objects[0]["leftover"].([]any); len(left) != 1 || left[0] != float64(4242) {
		t.Errorf("leftover = %v", objects[0]["leftover"])
	}
	plain, plainOut, _ := fakeApp(false)
	if err := plain.downFailed(downResult{Leftover: []int{1}}, cause); !errors.Is(err, cause) || plainOut.Len() != 0 {
		t.Errorf("text mode: err %v stdout %q", err, plainOut)
	}
	if err := a.downFailed(downResult{}, cause); !errors.Is(err, cause) {
		t.Errorf("a failure without leftovers passes through: %v", err)
	}
}

func TestVNCURLCarriesNoPassword(t *testing.T) {
	if got := vncURL(5953); got != "vnc://127.0.0.1:5953" {
		t.Errorf("vncURL = %q", got)
	}
	where := passwordWhere(true, "/h/run/vnc-password")
	if !strings.Contains(where, "clipboard") || !strings.Contains(where, "/h/run/vnc-password") {
		t.Errorf("where = %q", where)
	}
	if !strings.Contains(passwordWhere(false, "/h/p"), "/h/p") {
		t.Error("without a clipboard the file is the only place")
	}
}

func TestUpStepsCold(t *testing.T) {
	r := sampleReady()
	r.Cold = true
	rows := upSteps(r)
	for _, row := range rows {
		if row.Label == "restore" || row.Label == "clock" {
			t.Errorf("a cold boot has no %s step: %+v", row.Label, rows)
		}
	}
	if len(rows) != 3 || rows[1].Label != "boot" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestAutoISOFailureIsAnErrorTheCallerFallsBackFrom(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer server.Close()
	client := winiso.NewClient()
	client.HTTP = server.Client()
	client.Tags = server.URL + "/tags"
	a, _, stderr := fakeApp(true)
	if _, err := a.autoISO(context.Background(), client); err == nil {
		t.Fatal("want an error so setup falls back to --iso-url / --iso-file")
	}
	if stderr.Len() != 0 {
		t.Fatalf("autoISO must not print on failure; the caller explains: %q", stderr.String())
	}
}
