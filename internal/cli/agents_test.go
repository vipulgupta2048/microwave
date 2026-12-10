package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vipulgupta2048/microwave/internal/agents"
)

func agentsApp(t *testing.T, jsonMode bool) (*app, func() string) {
	t.Helper()
	a, stdout, _ := fakeApp(jsonMode)
	home := t.TempDir()
	a.agentEnv = &agents.Env{
		Home: home, Apps: []string{filepath.Join(home, "Applications")},
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Getenv:   func(string) string { return "" },
	}
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	return a, stdout.String
}

func TestAgentsAddDryRunWritesNothing(t *testing.T) {
	a, out := agentsApp(t, false)
	if err := a.changeAgents(nil, false, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out(), "would be added") || !strings.Contains(out(), "Cursor") {
		t.Fatalf("output:\n%s", out())
	}
	if _, err := os.Stat(filepath.Join(a.agentEnv.Home, ".cursor", "mcp.json")); err == nil {
		t.Fatal("dry run wrote the config")
	}
}

func TestAgentsAddThenListJSON(t *testing.T) {
	a, _ := agentsApp(t, true)
	if err := a.changeAgents([]string{"cursor", "cursor"}, false, false, false); err != nil {
		t.Fatal(err)
	}
	b, stdout, _ := fakeApp(true)
	b.agentEnv = a.agentEnv
	if err := b.listAgents(); err != nil {
		t.Fatal(err)
	}
	var got struct {
		OK     bool
		Agents []struct{ ID, MCP string }
	}
	if err := json.NewDecoder(stdout).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for _, ag := range got.Agents {
		if (ag.ID == "cursor") != (ag.MCP == "connected") {
			t.Errorf("%s is %s", ag.ID, ag.MCP)
		}
	}
}

func TestAgentsRejectsBadInput(t *testing.T) {
	a, _ := agentsApp(t, false)
	if err := a.changeAgents([]string{"nope"}, false, true, false); err == nil || !strings.Contains(err.Error(), "unknown agent") {
		t.Errorf("unknown agent: %v", err)
	}
	if err := a.changeAgents([]string{"claude"}, true, true, false); err == nil {
		t.Error("names with --all should be refused")
	}
}
