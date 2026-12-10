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
				bad = "name = \"unterminated\n"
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
		"codex": "/c/config.toml", "vscode": "/p/mcp-config.json", "devin": filepath.Join(e.Home, ".config", "devin", "mcp_config.json"),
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

// A valid TOML layout the line editor does not understand must be refused,
// never half-edited.
func TestTOMLLayoutsAreRefusedOrEditedExactly(t *testing.T) {
	a, _ := Find("codex")
	cases := map[string]string{
		"dotted keys":     "mcp_servers.microwave.command = \"x\"\n",
		"inline table":    "[mcp_servers]\nmicrowave = { command = \"x\", args = [\"mcp\"] }\n",
		"quoted header":   "[mcp_servers.'microwave']\ncommand = \"x\"\nargs = [\"mcp\"]\n",
		"multiline args":  "[mcp_servers.microwave]\ncommand = \"x\"\nargs = [\n  \"mcp\",\n]\n",
		"sample in text":  "instructions = '''\n[mcp_servers.microwave]\ncommand = \"x\"\n'''\n",
		"separated child": "[mcp_servers.microwave]\ncommand = \"x\"\n[other]\na = 1\n[mcp_servers.microwave.env]\nK = \"v\"\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			e := testEnv(t)
			path := a.ConfigPath(e)
			put(t, path, src)
			for _, run := range []func() Result{
				func() Result { return a.Add(e, Options{Command: bin}) },
				func() Result { return a.Remove(e, Options{}) },
			} {
				r := run()
				now := get(t, path)
				if r.Error != "" {
					if now != src {
						t.Fatalf("refused but changed the file:\n%s", now)
					}
					continue
				}
				if _, err := tomlDoc(now); err != nil {
					t.Fatalf("wrote invalid TOML: %v\n%s", err, now)
				}
				src = now
			}
		})
	}
}

func TestDisabledCodexServerIsReEnabled(t *testing.T) {
	a, _ := Find("codex")
	e := testEnv(t)
	path := a.ConfigPath(e)
	put(t, path, "[mcp_servers.microwave]\ncommand = \""+bin+"\"\nargs = [\"mcp\"]\nenabled = false\n")
	if st := a.Inspect(e, bin); st.MCP != Stale {
		t.Fatalf("disabled server reported %q", st.MCP)
	}
	if r := a.Add(e, Options{Command: bin}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if st := a.Inspect(e, bin); st.MCP != Connected {
		t.Fatalf("after add: %q\n%s", st.MCP, get(t, path))
	}
}

func TestJSONUpdateKeepsUserSettingsAndComments(t *testing.T) {
	a, _ := Find("gemini")
	e := testEnv(t)
	path := a.ConfigPath(e)
	src := `{
  "mcpServers": {
    // keep this
    "microwave": {
      "command": "/old/microwave", // old path
      "args": ["mcp"],
      "includeTools": ["windows_status"],
      "env": {"K": "v"},
    },
    // about builder
    "builder": {"command": "b"}
  }
}
`
	put(t, path, src)
	if r := a.Add(e, Options{Command: bin}); r.Error != "" {
		t.Fatal(r.Error)
	}
	got := get(t, path)
	for _, want := range []string{"// keep this", "// old path", `"includeTools": ["windows_status"]`, `"K": "v"`, `"command": "` + bin + `"`, "// about builder"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if st := a.Inspect(e, bin); st.MCP != Connected {
		t.Fatalf("%q\n%s", st.MCP, got)
	}
	// Idempotent, and a commented entry that already matches is not rewritten.
	if r := a.Add(e, Options{Command: bin}); r.MCP.Action != Unchanged || get(t, path) != got {
		t.Fatalf("second add changed things: %+v", r.MCP)
	}
	// A remote transport next to our command is not a local connection.
	put(t, path, `{"mcpServers": {"microwave": {"command": "`+bin+`", "args": ["mcp"], "httpUrl": "https://x.test"}}}`)
	if st := a.Inspect(e, bin); st.MCP != Stale {
		t.Fatalf("remote entry reported %q", st.MCP)
	}
}

func TestRemoveKeepsNeighbouringComments(t *testing.T) {
	a, _ := Find("gemini")
	e := testEnv(t)
	path := a.ConfigPath(e)
	put(t, path, "{\n  \"mcpServers\": {\n    \"microwave\": {\"command\": \"x\", \"args\": [\"mcp\"]},\n    // about builder\n    \"builder\": {\"command\": \"b\"}\n  }\n}\n")
	if r := a.Remove(e, Options{}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if got := get(t, path); !strings.Contains(got, "// about builder") || strings.Contains(got, "microwave") {
		t.Fatalf("%s", got)
	}
	put(t, path, "{\n  \"mcpServers\": {\n    \"builder\": {\"command\": \"b\"}, // about builder\n    \"microwave\": {\"command\": \"x\", \"args\": [\"mcp\"]}\n  }\n}\n")
	if r := a.Remove(e, Options{}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if got := get(t, path); !strings.Contains(got, "// about builder") || strings.Contains(got, "microwave") {
		t.Fatalf("%s", got)
	}
}

func TestDuplicateServerKeysAreRefused(t *testing.T) {
	a, _ := Find("cursor")
	e := testEnv(t)
	path := a.ConfigPath(e)
	src := `{"mcpServers": {"microwave": {"command": "a"}, "microwave": {"command": "b"}}}`
	put(t, path, src)
	if r := a.Remove(e, Options{}); r.Error == "" || get(t, path) != src {
		t.Fatalf("want a refusal, got %+v", r)
	}
}

func TestPreviewNeverEchoesOtherSettings(t *testing.T) {
	a, _ := Find("cursor")
	e := testEnv(t)
	put(t, a.ConfigPath(e), `{"mcpServers":{"other":{"headers":{"Authorization":"Bearer SECRET"}}}}`)
	for _, o := range []Options{{Command: bin, DryRun: true}} {
		r := a.Add(e, o)
		if r.Error != "" || strings.Contains(strings.Join(r.MCP.Diff, "\n"), "SECRET") {
			t.Fatalf("%+v", r)
		}
	}
	if r := a.Add(e, Options{Command: bin}); len(r.MCP.Diff) != 0 {
		t.Fatalf("a real write should not carry a preview: %+v", r.MCP.Diff)
	}
	if r := a.Remove(e, Options{DryRun: true}); strings.Contains(strings.Join(r.MCP.Diff, "\n"), "SECRET") {
		t.Fatal("remove preview leaked")
	}
}

func TestParseErrorsDoNotQuoteTheFile(t *testing.T) {
	_, err := parseJSONC(`{"k": sk-live-SECRET123}`)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("%v", err)
	}
}

func TestNewConfigIsPrivateAndBackupExclusive(t *testing.T) {
	a, _ := Find("cursor")
	e := testEnv(t)
	if r := a.Add(e, Options{Command: bin}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if info, _ := os.Stat(a.ConfigPath(e)); info.Mode().Perm() != 0o600 {
		t.Fatalf("new config mode %v", info.Mode().Perm())
	}
	// A dangling .bak symlink must not be followed.
	b, _ := Find("kiro")
	put(t, b.ConfigPath(e), "{}\n")
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, b.ConfigPath(e)+".bak"); err != nil {
		t.Fatal(err)
	}
	b.Add(e, Options{Command: bin})
	if exists(target) {
		t.Fatal("backup followed a symlink")
	}
}

func TestEditDuringWriteIsNotLost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	put(t, path, "new\n")
	if err := writeFile(path, "old\n", "edited\n", 0o600); err == nil {
		t.Fatal("want a conflict error")
	}
	if get(t, path) != "new\n" {
		t.Fatal("the other writer's change was overwritten")
	}
}

func TestSkillSymlinkIsNotFollowed(t *testing.T) {
	a, _ := Find("claude")
	e := testEnv(t)
	other := filepath.Join(t.TempDir(), "keep.md")
	put(t, other, "mine\n")
	path := a.SkillPath(e)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	if r := a.Add(e, Options{Command: bin}); r.Error == "" || get(t, other) != "mine\n" {
		t.Fatalf("%+v", r)
	}
}

func TestStableExecutableOnlyTrustsHomebrewBin(t *testing.T) {
	cellar := "/opt/homebrew/Cellar/microwave/1.0/bin/microwave"
	if got := stableExecutable("/opt/homebrew/bin/microwave", cellar); got != "/opt/homebrew/bin/microwave" {
		t.Error(got)
	}
	if got := stableExecutable("/Users/me/project/microwave", cellar); got != cellar {
		t.Error(got)
	}
}

func TestSharedSkillFolderSurvivesRemovingOneAgent(t *testing.T) {
	e := testEnv(t)
	codex, _ := Find("codex")
	zed, _ := Find("zed")
	for _, a := range []Agent{codex, zed} {
		if r := a.Add(e, Options{Command: bin}); r.Error != "" {
			t.Fatal(r.Error)
		}
	}
	path := zed.SkillPath(e)
	if path != codex.SkillPath(e) || !exists(path) {
		t.Fatalf("expected one shared skill file, got %s", path)
	}
	zed.Remove(e, Options{KeepSkills: map[string]bool{path: true}})
	if !exists(path) {
		t.Fatal("Codex lost its skill")
	}
}

func TestDanglingConfigSymlinkKeepsItsLink(t *testing.T) {
	a, _ := Find("cursor")
	e := testEnv(t)
	target := filepath.Join(t.TempDir(), "dotfiles", "mcp.json")
	link := a.ConfigPath(e)
	_ = os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if r := a.Add(e, Options{Command: bin}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced")
	}
	if !strings.Contains(get(t, target), ServerName) {
		t.Fatal("target not written")
	}
}

func TestGeminiHomeOverride(t *testing.T) {
	a, _ := Find("gemini")
	e := testEnv(t)
	e.Getenv = func(k string) string {
		if k == "GEMINI_CLI_HOME" {
			return "/g"
		}
		return ""
	}
	if got := a.ConfigPath(e); got != "/g/.gemini/settings.json" {
		t.Fatal(got)
	}
}

func TestDisabledJSONServerIsSwitchedOn(t *testing.T) {
	a, _ := Find("devin")
	e := testEnv(t)
	path := a.ConfigPath(e)
	put(t, path, `{"mcpServers":{"microwave":{"command":"`+bin+`","args":["mcp"],"disabled":true}}}`)
	if st := a.Inspect(e, bin); st.MCP != Stale {
		t.Fatalf("%q", st.MCP)
	}
	if r := a.Add(e, Options{Command: bin}); r.Error != "" {
		t.Fatal(r.Error)
	}
	if st := a.Inspect(e, bin); st.MCP != Connected {
		t.Fatalf("%q\n%s", st.MCP, get(t, path))
	}
}
