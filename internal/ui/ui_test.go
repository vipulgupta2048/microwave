package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func fake(jsonMode bool) (*Out, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	return &Out{JSON: jsonMode, W: &stdout, Err: &stderr, Command: "up"}, &stdout, &stderr
}

func TestDuration(t *testing.T) {
	cases := map[time.Duration]string{
		0:                       "0ms",
		850 * time.Millisecond:  "850ms",
		8400 * time.Millisecond: "8.4s",
		59 * time.Second:        "59.0s",
		125 * time.Second:       "2m 05s",
		90 * time.Minute:        "1h 30m",
		-time.Second:            "0ms",
	}
	for in, want := range cases {
		if got := Duration(in); got != want {
			t.Errorf("Duration(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestBytesAndRate(t *testing.T) {
	if got := Bytes(1_400_000_000); got != "1.4 GB" {
		t.Errorf("Bytes = %q", got)
	}
	if got := Rate(38_200_000, time.Second); got != "38.2 MB/s" {
		t.Errorf("Rate = %q", got)
	}
	if got := Rate(0, time.Second); got != "-" {
		t.Errorf("zero rate = %q", got)
	}
}

func TestReceiptPlainText(t *testing.T) {
	o, stdout, _ := fake(false)
	o.Receipt("Windows ready in 6.2s", [][2]string{{"ssh", "127.0.0.1:42122"}, {"user", "agent"}}, "microwave exec -- ver")
	want := "⊞ Windows ready in 6.2s\n  ssh   127.0.0.1:42122\n  user  agent\n\n  next: microwave exec -- ver\n"
	if stdout.String() != want {
		t.Fatalf("receipt:\n%q\nwant:\n%q", stdout.String(), want)
	}
	if strings.Contains(stdout.String(), "\x1b") {
		t.Fatal("no-color receipt contains escape codes")
	}
}

func TestJSONModeEmitsOneObject(t *testing.T) {
	o, stdout, stderr := fake(true)
	o.Receipt("ignored", nil, "")
	o.Table([]string{"a"}, [][]string{{"b"}})
	o.Step("work").Done("detail")
	o.Emit("up", struct {
		Total int64 `json:"totalMs"`
	}{6200})
	var obj map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &obj); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout.String())
	}
	if obj["ok"] != true || obj["command"] != "up" || obj["totalMs"] != float64(6200) || obj["schema"] != float64(1) {
		t.Fatalf("unexpected object: %v", obj)
	}
	if strings.Count(stdout.String(), "\n") != 1 || stderr.Len() != 0 {
		t.Fatalf("expected a single line and a silent stderr: %q / %q", stdout.String(), stderr.String())
	}
}

func TestErrorShapes(t *testing.T) {
	o, _, stderr := fake(false)
	o.Error(Explain("VM did not start", "port 42122 is in use", "microwave down --force"), "")
	want := "✗ VM did not start\n  port 42122 is in use\n  fix: microwave down --force\n"
	if stderr.String() != want {
		t.Fatalf("error text:\n%q", stderr.String())
	}

	j, stdout, _ := fake(true)
	j.Error(errors.New("boom"), "try again")
	var obj struct {
		OK    bool `json:"ok"`
		Error struct{ Message, Hint string }
	}
	if err := json.Unmarshal(stdout.Bytes(), &obj); err != nil || obj.OK || obj.Error.Message != "boom" || obj.Error.Hint != "try again" {
		t.Fatalf("json error: %v %+v", err, obj)
	}
}

func TestTableAligns(t *testing.T) {
	o, stdout, _ := fake(false)
	o.Table([]string{"NAME", "STATE"}, [][]string{{"vm", "● ready"}, {"longer-name", "○ stopped"}})
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[2], "  longer-name  ") || !strings.HasPrefix(lines[1], "  vm           ") {
		t.Fatalf("table not aligned:\n%s", stdout.String())
	}
}

func TestStepNonLiveLine(t *testing.T) {
	o, _, stderr := fake(false)
	o.Step("restore").Done("warm state")
	if !strings.HasPrefix(stderr.String(), "  ✓ restore") || !strings.Contains(stderr.String(), "warm state") {
		t.Fatalf("step line: %q", stderr.String())
	}
}

func TestSetupRenderNoEstimates(t *testing.T) {
	start := time.Unix(0, 0)
	tr := newTracker([]string{"doctor", "download", "install"}, start)
	tr.apply(Progress{Step: "doctor"}, start)
	tr.apply(Progress{Step: "download", Detail: "fetching virtio-win.iso", Done: 1_000_000_000, Total: 2_000_000_000}, start.Add(time.Second))
	tr.apply(Progress{Step: "download", Done: 1_500_000_000, Total: 2_000_000_000, Frame: "/tmp/f.png"}, start.Add(11*time.Second))
	tr.now = start.Add(12 * time.Second)
	out := renderSetup(tr, palette{}, (&Out{}).glyphs(), 0)
	for _, want := range []string{"✓ doctor", "75%", "1.5 GB / 2.0 GB", "45.5 MB/s", "fetching virtio-win.iso", "/tmp/f.png", "12.0s"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, banned := range []string{"ETA", "remaining", "left"} {
		if strings.Contains(out, banned) {
			t.Errorf("render contains an estimate (%q)", banned)
		}
	}
}
