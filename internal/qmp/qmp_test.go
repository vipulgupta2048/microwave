package qmp

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"reflect"
	"strings"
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
