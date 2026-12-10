package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServerListsEveryTool(t *testing.T) {
	ctx := context.Background()
	serverSide, clientSide := sdk.NewInMemoryTransports()
	session, err := NewServer().Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	conn, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	listed, err := conn.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range listed.Tools {
		got[tool.Name] = true
	}
	for _, name := range []string{"windows_up", "windows_down", "windows_status", "windows_exec", "windows_copy_in",
		"windows_copy_out", "windows_screenshot", "windows_terminal_open", "windows_type", "windows_key",
		"windows_click", "windows_clipboard"} {
		if !got[name] {
			t.Errorf("tool %s is not registered", name)
		}
	}
}

func TestParseExecInput(t *testing.T) {
	opts, err := parseExecInput(execInput{Command: "ver", Cwd: "C:/box", TimeoutSeconds: 30})
	if err != nil || opts.Timeout != 30*time.Second || opts.Cwd != "C:/box" {
		t.Fatalf("opts %+v err %v", opts, err)
	}
	if opts, _ := parseExecInput(execInput{Command: "ver"}); opts.Timeout != defaultExec*time.Second {
		t.Errorf("default timeout = %v", opts.Timeout)
	}
	for _, bad := range []execInput{{}, {Command: "x", Shell: "fish"}, {Command: "x", TimeoutSeconds: 99999}} {
		if _, err := parseExecInput(bad); err == nil {
			t.Errorf("%+v should fail", bad)
		}
	}
}

func TestRequireAbsolute(t *testing.T) {
	if err := requireAbsolute("/Users/me/a.txt", "/tmp/b"); err != nil {
		t.Errorf("absolute paths: %v", err)
	}
	for _, bad := range []string{"a.txt", "./a", "host:path", "-oProxyCommand=x", ""} {
		if err := requireAbsolute("/ok", bad); err == nil {
			t.Errorf("%q must be rejected: scp would read it as a remote or an option", bad)
		}
	}
}

func TestExplainBudgetOnlyNamesAnExpiredBudget(t *testing.T) {
	boom := errors.New("boom")
	if err := explainBudget(context.Background(), boom); err != boom {
		t.Errorf("a live ctx leaves the error alone: %v", err)
	}
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	err := explainBudget(expired, context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "budget") {
		t.Errorf("err = %v", err)
	}
}
func TestRequireAbsoluteShares(t *testing.T) {
	if err := requireAbsoluteShares([]string{"/Users/me/p", "~/docs:Y:"}, []string{"/x"}); err != nil {
		t.Errorf("absolute paths refused: %v", err)
	}
	for _, bad := range []string{".", "./p", "p:Y:", ".."} {
		if err := requireAbsoluteShares(nil, []string{bad}); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}
