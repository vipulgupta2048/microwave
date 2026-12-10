package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vipulgupta2048/microwave/skill"
)

const bin = "/opt/microwave/bin/microwave"

func testEnv(t *testing.T) Env {
	t.Helper()
	home := t.TempDir()
	return Env{
		Home: home, Apps: []string{filepath.Join(home, "Applications")},
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Getenv:   func(string) string { return "" },
	}
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// seed is a config with another server and comments, per format.
func seed(a Agent) string {
	if a.format == toml {
		return "# my codex\nmodel = \"x\"\n\n[mcp_servers.other]\ncommand = \"other\"\nargs = [\"a\"]\n"
	}
	return "{\n  // keep me\n  \"theme\": \"dark\",\n  \"" + a.key + "\": {\n    \"other\": {\"command\": \"other\"}, // trailing\n  },\n}\n"
}

func TestEveryAgent(t *testing.T) {
	for _, a := range All() {
		t.Run(a.ID, func(t *testing.T) {
			e := testEnv(t)
			path := a.ConfigPath(e)
			opts := Options{Command: bin}

			// Missing config: created, connected, idempotent.
			r := a.Add(e, opts)
			if r.Error != "" || r.MCP.Action != Added {
				t.Fatalf("first add: %+v", r)
			}
			if st := a.Inspect(e, bin); st.MCP != Connected {
				t.Fatalf("state %q", st.MCP)
			}
			first := get(t, path)
			if !strings.Contains(first, bin) || !strings.Contains(first, `"mcp"`) {
				t.Fatalf("entry missing:\n%s", first)
			}
			if a.format == jsonc && !json.Valid([]byte(first)) {
				t.Fatalf("invalid JSON:\n%s", first)
			}
			if r := a.Add(e, opts); r.MCP.Action != Unchanged || get(t, path) != first {
				t.Fatalf("second add not idempotent: %+v", r.MCP)
			}
			if exists(path + ".bak") {
				t.Fatal("no .bak expected for a file we created")
			}

			// Skill.
			if skillPath := a.SkillPath(e); skillPath != "" {
				if get(t, skillPath) != skill.Markdown || r.Skill.Action != Added {
					t.Fatal("skill not installed")
				}
			} else if a.Hint() == "" {
				t.Fatal("no skills folder and no hint")
			}

			// Stale entry gets updated, then remove cleans up.
			if st := a.Inspect(e, "/elsewhere/microwave"); st.MCP != Stale {
				t.Fatalf("want stale, got %q", st.MCP)
			}
			if r := a.Add(e, Options{Command: "/elsewhere/microwave"}); r.MCP.Action != Updated {
				t.Fatalf("update: %+v", r.MCP)
			}
			if r := a.Remove(e, opts); r.Error != "" || r.MCP.Action != Removed {
				t.Fatalf("remove: %+v", r)
			}
			if st := a.Inspect(e, bin); st.MCP != Missing || st.Skill == "current" {
				t.Fatalf("after remove: %+v", st)
			}
			if r := a.Remove(e, opts); r.MCP.Action != Absent {
				t.Fatalf("second remove: %+v", r.MCP)
			}
		})
	}
}

func TestPreservesUserContentAndBacksUp(t *testing.T) {
	for _, a := range All() {
		t.Run(a.ID, func(t *testing.T) {
			e := testEnv(t)
			path := a.ConfigPath(e)
			orig := seed(a)
			put(t, path, orig)

			if r := a.Add(e, Options{Command: bin, DryRun: true}); r.Error != "" || r.MCP.Action != Added || len(r.MCP.Diff) == 0 {
				t.Fatalf("dry run: %+v", r)
			}
			if get(t, path) != orig || exists(path+".bak") {
				t.Fatal("dry run wrote something")
			}

			if r := a.Add(e, Options{Command: bin}); r.Error != "" {
				t.Fatal(r.Error)
			}
			got := get(t, path)
			if get(t, path+".bak") != orig {
				t.Fatal(".bak does not hold the original")
			}
			for _, keep := range []string{"other", "keep me", "my codex", "trailing"} {
				if strings.Contains(orig, keep) && !strings.Contains(got, keep) {
					t.Errorf("lost %q:\n%s", keep, got)
				}
			}
			if a.format == jsonc && strings.Index(got, `"theme"`) > strings.Index(got, `"`+a.key+`"`) {
				t.Errorf("key order changed:\n%s", got)
			}
			if st := a.Inspect(e, bin); st.MCP != Connected {
				t.Fatalf("state %q\n%s", st.MCP, got)
			}

			// A later change must not clobber the first backup.
			a.Add(e, Options{Command: "/other/microwave"})
			if get(t, path+".bak") != orig {
				t.Fatal(".bak was overwritten")
			}

			a.Remove(e, Options{})
			after := get(t, path)
			if strings.Contains(after, ServerName) {
				t.Fatalf("entry left behind:\n%s", after)
			}
			if st := a.Inspect(e, bin); st.MCP != Missing || st.Error != "" {
				t.Fatalf("after remove: %+v\n%s", st, after)
			}
			if !strings.Contains(after, "other") {
				t.Fatalf("remove lost the user's server:\n%s", after)
			}
		})
	}
}

func TestInvalidConfigIsLeftAlone(t *testing.T) {
	for _, a := range All() {
		t.Run(a.ID, func(t *testing.T) {
			e := testEnv(t)
			path := a.ConfigPath(e)
			bad := "{ not json"
			if a.format == toml {
				bad = "mcp_servers.microwave.command = \"x\"\n"
			}
			put(t, path, bad)
			for _, r := range []Result{a.Add(e, Options{Command: bin}), a.Remove(e, Options{})} {
				if r.Error == "" || !strings.Contains(r.Error, path) {
					t.Fatalf("want an error naming the file, got %+v", r)
				}
			}
			if get(t, path) != bad || exists(path+".bak") {
				t.Fatal("invalid file was modified")
			}
			if st := a.Inspect(e, bin); st.MCP != Unreadable {
				t.Fatalf("state %q", st.MCP)
			}
		})
	}
}

func TestSymlinkedConfigIsWrittenThrough(t *testing.T) {
	a, _ := Find("cursor")
	e := testEnv(t)
	real := filepath.Join(t.TempDir(), "dotfiles", "mcp.json")
	put(t, real, "{}\n")
	link := a.ConfigPath(e)
	_ = os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if r := a.Add(e, Options{Command: bin}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced")
	}
	if !strings.Contains(get(t, real), bin) {
		t.Fatal("link target not updated")
	}
}

func TestEditedSkillIsNotDeleted(t *testing.T) {
	a, _ := Find("claude")
	e := testEnv(t)
	a.Add(e, Options{Command: bin})
	put(t, a.SkillPath(e), "my own notes")
	if st := a.Inspect(e, bin); st.Skill != "outdated" {
		t.Fatalf("skill %q", st.Skill)
	}
	if r := a.Remove(e, Options{}); r.Skill.Action != Unchanged || get(t, a.SkillPath(e)) != "my own notes" {
		t.Fatalf("%+v", r.Skill)
	}
	a.Add(e, Options{Command: bin})
	if get(t, a.SkillPath(e)) != skill.Markdown || get(t, a.SkillPath(e)+".bak") != "my own notes" {
		t.Fatal("skill not refreshed with a backup")
	}
}

func TestDetection(t *testing.T) {
	e := testEnv(t)
	for _, a := range All() {
		if a.Detected(e) {
			t.Errorf("%s detected on an empty home", a.ID)
		}
	}
	put(t, e.path(".codex", "config.toml"), "")
	if err := os.MkdirAll(filepath.Join(e.Apps[0], "Cursor.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(name string) (string, error) {
		if name == "gemini" {
			return "/bin/gemini", nil
		}
		return "", os.ErrNotExist
	}
	var got []string
	for _, a := range All() {
		if a.Detected(e) {
			got = append(got, a.ID)
		}
	}
	if strings.Join(got, ",") != "codex,cursor,gemini" {
		t.Fatalf("detected %v", got)
	}
}

func TestConfigPathOverrides(t *testing.T) {
	e := testEnv(t)
	e.Getenv = func(k string) string {
		return map[string]string{"CODEX_HOME": "/c", "COPILOT_HOME": "/p", "XDG_CONFIG_HOME": "/x"}[k]
	}
	want := map[string]string{
		"codex": "/c/config.toml", "vscode": "/p/mcp-config.json", "devin": "/x/devin/mcp_config.json",
	}
	for id, path := range want {
		a, _ := Find(id)
		if got := a.ConfigPath(e); got != path {
			t.Errorf("%s: %s, want %s", id, got, path)
		}
	}
}

func TestEntryShapes(t *testing.T) {
	want := map[string]string{
		"claude":      `{"type": "stdio", "command": "/m", "args": ["mcp"]}`,
		"cursor":      `{"type": "stdio", "command": "/m", "args": ["mcp"]}`,
		"commandcode": `{"transport": "stdio", "enabled": true, "command": "/m", "args": ["mcp"]}`,
		"zed":         `{"command": "/m", "args": ["mcp"]}`,
	}
	for id, shape := range want {
		a, _ := Find(id)
		if got := renderJSON(a.entry("/m"), "", "  ", true); got != shape {
			t.Errorf("%s: %s", id, got)
		}
	}
}

func TestJSONCEdits(t *testing.T) {
	entry := stdio("/m")
	cases := map[string]struct{ in, contains string }{
		"empty file":      {"", `"mcpServers"`},
		"only comment":    {"// settings\n", "// settings"},
		"empty object":    {"{}", `"command": "/m"`},
		"empty container": {`{"mcpServers": {}}`, `"microwave"`},
		"tabs":            {"{\n\t\"a\": 1\n}\n", "\t\"mcpServers\""},
		"compact":         {`{"mcpServers":{"x":{"command":"y"}}}`, `"x":{"command":"y"}`},
		"block comment":   {"{ /* hi */ \"mcpServers\": { \"x\": 1 /* c */ } }", "/* c */"},
		"bom":             {"\xef\xbb\xbf{\"a\": 1}", `"a": 1`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			out, changed, err := upsertJSONC(c.in, "mcpServers", ServerName, entry)
			if err != nil || !changed {
				t.Fatalf("%v %v", changed, err)
			}
			if !strings.Contains(out, c.contains) {
				t.Errorf("missing %q:\n%s", c.contains, out)
			}
			raw, ok, err := jsonEntry(out, "mcpServers", ServerName)
			if err != nil || !ok || !pairsMatch(raw, entry) {
				t.Fatalf("not readable back (%v %v):\n%s", ok, err, out)
			}
			again, changed, _ := upsertJSONC(out, "mcpServers", ServerName, entry)
			if changed || again != out {
				t.Error("not idempotent")
			}
			gone, ok, err := removeJSONC(out, "mcpServers", ServerName)
			if err != nil || !ok {
				t.Fatal(err)
			}
			if _, found, err := jsonEntry(gone, "mcpServers", ServerName); found || err != nil {
				t.Fatalf("still there (%v):\n%s", err, gone)
			}
		})
	}
}

func TestJSONCRejects(t *testing.T) {
	for name, in := range map[string]string{
		"array root":      "[]",
		"garbage":         "hello",
		"unterminated":    `{"a": `,
		"missing colon":   `{"a" 1}`,
		"trailing text":   `{} x`,
		"bad comment":     `{ /* }`,
		"container array": `{"mcpServers": []}`,
	} {
		if _, _, err := upsertJSONC(in, "mcpServers", ServerName, stdio("/m")); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestTOMLEdits(t *testing.T) {
	entry := stdio("/m")
	in := "[mcp_servers.microwave]\ncommand = \"/old\"\nstartup_timeout_sec = 30\n\n[mcp_servers.microwave.env]\nK = \"v\"\n\n[other]\nx = 1\n"
	out, changed, err := upsertTOML(in, "mcp_servers.microwave", entry)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	for _, want := range []string{`command = "/m"`, `args = ["mcp"]`, "startup_timeout_sec = 30", `K = "v"`, "[other]"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	gone, ok, err := removeTOML(out, "mcp_servers.microwave")
	if err != nil || !ok || strings.Contains(gone, "microwave") || strings.Contains(gone, `K = "v"`) || !strings.Contains(gone, "[other]") {
		t.Fatalf("%v %v:\n%s", ok, err, gone)
	}
	if got := tomlString("a\"b\\c\n"); got != `"a\"b\\c\u000A"` {
		t.Error(got)
	}
	if _, _, err := upsertTOML("mcp_servers = { microwave = {} }\n", "mcp_servers.microwave", entry); err == nil {
		t.Error("inline table should be refused")
	}
}

func TestDiffShowsOnlyChangedLines(t *testing.T) {
	got := strings.Join(diff("a\nb\nc\n", "a\nX\nY\nc\n"), "|")
	if got != "- b|+ X|+ Y" {
		t.Error(got)
	}
	if got := strings.Join(diff("", "a\nb"), "|"); got != "+ a|+ b" {
		t.Error(got)
	}
}
