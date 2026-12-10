package qmp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCharToKeys(t *testing.T) {
	tests := []struct {
		in      rune
		want    []string
		wantErr bool
	}{
		{'a', []string{"a"}, false},
		{'7', []string{"7"}, false},
		{'A', []string{"shift", "a"}, false},
		{' ', []string{"spc"}, false},
		{'\n', []string{"ret"}, false},
		{'\t', []string{"tab"}, false},
		{'-', []string{"minus"}, false},
		{'_', []string{"shift", "minus"}, false},
		{'!', []string{"shift", "1"}, false},
		{'~', []string{"shift", "grave_accent"}, false},
		{'é', nil, true},
	}
	for _, tc := range tests {
		got, err := CharToKeys(tc.in)
		if (err != nil) != tc.wantErr || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("CharToKeys(%q) = %v, %v", tc.in, got, err)
		}
	}
}

// fakeQMP serves a greeting, an event, then replies per command.
func fakeQMP(t *testing.T, handle func(cmd string) string) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "q.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.Write([]byte(`{"QMP":{"version":{}}}` + "\n"))
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			var req struct {
				Execute string `json:"execute"`
			}
			json.Unmarshal(sc.Bytes(), &req)
			conn.Write([]byte(`{"event":"STOP"}` + "\n"))
			conn.Write([]byte(handle(req.Execute) + "\n"))
		}
	}()
	return sock
}

func TestExecute(t *testing.T) {
	sock := fakeQMP(t, func(cmd string) string {
		switch cmd {
		case "bad":
			return `{"error":{"class":"GenericError","desc":"nope"}}`
		case "query-status":
			return `{"return":{"status":"running"}}`
		}
		return `{"return":{}}`
	})
	ctx := context.Background()
	c, err := Dial(ctx, sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Execute(ctx, "bad", nil); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("want error with desc, got %v", err)
	}
	raw, err := c.Execute(ctx, "query-status", nil)
	if err != nil || !strings.Contains(string(raw), "running") {
		t.Fatalf("got %s, %v", raw, err)
	}
	if err := WaitRunning(ctx, c, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestDialMissingSocket(t *testing.T) {
	_, err := Dial(context.Background(), filepath.Join(t.TempDir(), "none"), 0)
	if err == nil {
		t.Fatal("expected error")
	}
}

// recordQMP is a fake QMP server that keeps the raw request lines.
func recordQMP(t *testing.T) (sock string, requests func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	sock = filepath.Join(t.TempDir(), "r.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.Write([]byte(`{"QMP":{"version":{}}}` + "\n"))
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			mu.Lock()
			got = append(got, sc.Text())
			mu.Unlock()
			conn.Write([]byte(`{"return":{}}` + "\n"))
		}
	}()
	return sock, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// pointerTrace reduces input-send-event requests to "abs:x=..,y=.." and
// "btn:<button>:down|up" tokens.
func pointerTrace(t *testing.T, requests []string) []string {
	t.Helper()
	var trace []string
	for _, line := range requests {
		var req struct {
			Execute   string `json:"execute"`
			Arguments struct {
				Events []struct {
					Type string         `json:"type"`
					Data map[string]any `json:"data"`
				} `json:"events"`
			} `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		if req.Execute != "input-send-event" {
			continue
		}
		var abs []string
		for _, ev := range req.Arguments.Events {
			switch ev.Type {
			case "abs":
				abs = append(abs, fmt.Sprintf("%s=%v", ev.Data["axis"], ev.Data["value"]))
			case "btn":
				state := "up"
				if ev.Data["down"] == true {
					state = "down"
				}
				trace = append(trace, "btn:"+ev.Data["button"].(string)+":"+state)
			}
		}
		if len(abs) > 0 {
			trace = append(trace, "abs:"+strings.Join(abs, ","))
		}
	}
	return trace
}

func TestAbsScale(t *testing.T) {
	if absScale(0, 800) != 0 || absScale(800, 800) != 0x7fff || absScale(400, 800) != 16384 {
		t.Errorf("absScale: %d %d %d", absScale(0, 800), absScale(800, 800), absScale(400, 800))
	}
}

func TestPointerActions(t *testing.T) {
	cases := []struct {
		name string
		do   func(ctx context.Context, c *Client) error
		want []string
	}{
		{"move", func(ctx context.Context, c *Client) error { return MoveTo(ctx, c, 400, 300, 800, 600) },
			[]string{"abs:x=16384,y=16384"}},
		{"right click", func(ctx context.Context, c *Client) error { return ClickAt(ctx, c, 0, 0, 800, 600, "right", 1) },
			[]string{"abs:x=0,y=0", "btn:right:down", "btn:right:up"}},
		{"double click", func(ctx context.Context, c *Client) error { return ClickAt(ctx, c, 0, 0, 800, 600, "left", 2) },
			[]string{"abs:x=0,y=0", "btn:left:down", "btn:left:up", "btn:left:down", "btn:left:up"}},
		{"scroll", func(ctx context.Context, c *Client) error { return ScrollAt(ctx, c, 0, 0, 800, 600, "down", 2) },
			[]string{"abs:x=0,y=0", "btn:wheel-down:down", "btn:wheel-down:up", "btn:wheel-down:down", "btn:wheel-down:up"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sock, requests := recordQMP(t)
			ctx := context.Background()
			c, err := Dial(ctx, sock, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := tc.do(ctx, c); err != nil {
				t.Fatal(err)
			}
			if got := pointerTrace(t, requests()); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v\nwant %v", got, tc.want)
			}
		})
	}
}

func TestDragPressesMovesThenReleases(t *testing.T) {
	sock, requests := recordQMP(t)
	ctx := context.Background()
	c, err := Dial(ctx, sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := DragFrom(ctx, c, 0, 0, 100, 100, 800, 600); err != nil {
		t.Fatal(err)
	}
	got := pointerTrace(t, requests())
	if got[0] != "abs:x=0,y=0" || got[1] != "btn:left:down" || got[len(got)-1] != "btn:left:up" {
		t.Fatalf("trace %v", got)
	}
	if len(got) != 2+dragSteps+1 {
		t.Errorf("want %d events, got %d: %v", 2+dragSteps+1, len(got), got)
	}
	if want := "abs:x=" + fmt.Sprint(absScale(100, 800)) + ",y=" + fmt.Sprint(absScale(100, 600)); got[len(got)-2] != want {
		t.Errorf("drag ends at %s, want %s", got[len(got)-2], want)
	}
}

func TestPointerRejectsBadDisplay(t *testing.T) {
	if err := MoveTo(context.Background(), nil, 1, 1, 0, 600); err == nil {
		t.Error("zero-width display must fail")
	}
}

// A gesture cut short after a button went down must still let it go.
func TestCutShortGesturesRelease(t *testing.T) {
	cases := map[string]struct {
		timeout time.Duration // lands after the button went down
		do      func(ctx context.Context, c *Client) error
	}{
		"click": {pressGap / 2, func(ctx context.Context, c *Client) error { return ClickAt(ctx, c, 0, 0, 800, 600, "right", 1) }},
		"drag":  {pressGap * 3 / 2, func(ctx context.Context, c *Client) error { return DragFrom(ctx, c, 0, 0, 100, 100, 800, 600) }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sock, requests := recordQMP(t)
			c, err := Dial(context.Background(), sock, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			if err := tc.do(ctx, c); err == nil {
				t.Fatal("the gesture should have timed out")
			}
			got := pointerTrace(t, requests())
			downs, ups := 0, 0
			for _, ev := range got {
				switch {
				case strings.HasSuffix(ev, ":down"):
					downs++
				case strings.HasSuffix(ev, ":up"):
					ups++
				}
			}
			if downs == 0 || ups < downs || !strings.HasSuffix(got[len(got)-1], ":up") {
				t.Errorf("button left held: %v", got)
			}
		})
	}
}

func TestLastPressIsNotFollowedByAGap(t *testing.T) {
	sock, _ := recordQMP(t)
	c, err := Dial(context.Background(), sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := time.Now()
	if err := ClickAt(context.Background(), c, 0, 0, 800, 600, "left", 1); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took >= 2*pressGap {
		t.Errorf("one click took %v, want about one gap (%v)", took, pressGap)
	}
}
