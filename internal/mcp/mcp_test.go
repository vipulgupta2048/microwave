package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vipulgupta2048/microwave/internal/desktop"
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
		"windows_click", "windows_move", "windows_scroll", "windows_drag", "windows_clipboard", "windows_terminal_close",
		"windows_ui_tree", "windows_ui_find", "windows_ui_click", "windows_ui_wait", "windows_ocr", "windows_clipboard_set"} {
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

func TestClickButtonValidatesWhatWasSupplied(t *testing.T) {
	empty, right, bogus := "", "right", "side"
	if b, err := clickButton(clickInput{}); err != nil || b != "left" {
		t.Errorf("omitted button: %q %v", b, err)
	}
	if b, err := clickButton(clickInput{Button: &right}); err != nil || b != "right" {
		t.Errorf("right button: %q %v", b, err)
	}
	for _, bad := range []*string{&empty, &bogus} {
		if _, err := clickButton(clickInput{Button: bad}); err == nil {
			t.Errorf("button %q must be rejected", *bad)
		}
	}
}

func TestScrollAmountValidatesWhatWasSupplied(t *testing.T) {
	zero, five, tooMany := 0, 5, desktop.MaxScroll+1
	if n, err := scrollAmount(scrollInput{Direction: "up"}); err != nil || n != 3 {
		t.Errorf("omitted amount: %d %v", n, err)
	}
	if n, err := scrollAmount(scrollInput{Direction: "down", Amount: &five}); err != nil || n != 5 {
		t.Errorf("amount 5: %d %v", n, err)
	}
	for _, bad := range []*int{&zero, &tooMany} {
		if _, err := scrollAmount(scrollInput{Direction: "up", Amount: bad}); err == nil {
			t.Errorf("amount %d must be rejected", *bad)
		}
	}
	if _, err := scrollAmount(scrollInput{Direction: "left"}); err == nil {
		t.Error("direction left must be rejected")
	}
}

func TestScopeKeepsAnExplicitZeroDepth(t *testing.T) {
	zero := 0
	if got := (scopeInput{Depth: &zero}).scope(8, 400).Depth; got != 0 {
		t.Errorf("depth 0 became %d", got)
	}
	if got := (scopeInput{}).scope(8, 400).Depth; got != 8 {
		t.Errorf("omitted depth = %d, want the default 8", got)
	}
}
