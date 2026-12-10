// Package agents connects microwave to the coding agents on this Mac: it
// adds the MCP server to each agent's own config file and installs the
// skill where the agent reads Agent Skills.
//
// Every location below was checked against the agent's documentation (URLs
// per agent), and the three agents that ship an `mcp add` command (Claude
// Code, Codex, Command Code) were also run in a scratch HOME to confirm the
// file they write. We edit the files ourselves so the result does not
// depend on which agent CLI is installed or its version.
package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ServerName is the key microwave's entry gets in every agent's config.
const ServerName = "microwave"

// Env is everything detection and path lookup read from the machine, so
// tests can point it at a temp HOME.
type Env struct {
	Home     string
	Apps     []string // directories holding .app bundles
	LookPath func(string) (string, error)
	Getenv   func(string) string
}

// DefaultEnv reads the real machine.
func DefaultEnv() (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Env{}, err
	}
	return Env{
		Home:     home,
		Apps:     []string{"/Applications", filepath.Join(home, "Applications")},
		LookPath: exec.LookPath,
		Getenv:   os.Getenv,
	}, nil
}

func (e Env) path(rel ...string) string { return filepath.Join(append([]string{e.Home}, rel...)...) }

// dir returns $VAR when set, else ~/rel.
func (e Env) dir(variable string, rel ...string) string {
	if v := e.Getenv(variable); v != "" {
		return v
	}
	return e.path(rel...)
}

// geminiDir is the .gemini folder: GEMINI_CLI_HOME holds it when set.
func (e Env) geminiDir(rel ...string) string {
	base := e.Home
	if v := e.Getenv("GEMINI_CLI_HOME"); v != "" {
		base = v
	}
	return filepath.Join(append([]string{base, ".gemini"}, rel...)...)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

type format int

const (
	jsonc format = iota
	toml
)

// Agent describes one target.
type Agent struct {
	ID, Name string
	// Docs is where the config location and format were verified.
	Docs string
	// Detection: any of these means the agent is on this Mac.
	Marks []string // paths under HOME
	Apps  []string // .app bundle names
	Bins  []string // executables on PATH

	format format
	// config is the user-level MCP file; key is the JSON object holding
	// servers (or the TOML table prefix).
	config func(Env) string
	key    string
	entry  func(command string) []pair
	// skills is the user skills folder; nil when the agent has none we
	// could verify, in which case hint says how to use the skill instead.
	skills func(Env) string
	hint   string
}

func stdio(command string) []pair {
	return []pair{{"command", command}, {"args", []string{"mcp"}}}
}

func typed(command string) []pair {
	return append([]pair{{"type", "stdio"}}, stdio(command)...)
}

// All is the registry, in display order.
func All() []Agent {
	return []Agent{
		{
			ID: "claude", Name: "Claude Code",
			// https://code.claude.com/docs/en/mcp (user scope lives in ~/.claude.json)
			// https://code.claude.com/docs/en/skills (~/.claude/skills/<name>/SKILL.md)
			Docs:  "https://code.claude.com/docs/en/mcp",
			Marks: []string{".claude", ".claude.json"}, Bins: []string{"claude"},
			format: jsonc, key: "mcpServers", entry: typed,
			config: func(e Env) string { return e.path(".claude.json") },
			skills: func(e Env) string { return e.path(".claude", "skills") },
		},
		{
			ID: "codex", Name: "Codex",
			// https://learn.chatgpt.com/docs/extend/mcp (config.toml, [mcp_servers.<name>])
			// https://learn.chatgpt.com/docs/build-skills ($HOME/.agents/skills)
			Docs:  "https://learn.chatgpt.com/docs/extend/mcp?surface=cli",
			Marks: []string{".codex"}, Bins: []string{"codex"},
			format: toml, key: "mcp_servers", entry: stdio,
			config: func(e Env) string { return filepath.Join(e.dir("CODEX_HOME", ".codex"), "config.toml") },
			skills: func(e Env) string { return e.path(".agents", "skills") },
		},
		{
			ID: "cursor", Name: "Cursor",
			// Cursor's docs now redirect to docs.grok.com (Grok Build), which keeps the
			// same ~/.cursor paths, so this target covers both.
			// https://docs.grok.com/build/agents-window/mcp (~/.cursor/mcp.json)
			// https://docs.grok.com/build/agents-window/skills (~/.cursor/skills)
			Docs:  "https://docs.grok.com/build/agents-window/mcp",
			Marks: []string{".cursor"}, Apps: []string{"Cursor.app"}, Bins: []string{"cursor"},
			format: jsonc, key: "mcpServers", entry: typed,
			config: func(e Env) string { return e.path(".cursor", "mcp.json") },
			skills: func(e Env) string { return e.path(".cursor", "skills") },
		},
		{
			ID: "vscode", Name: "VS Code (Copilot)",
			// https://code.visualstudio.com/docs/agents/reference/mcp-configuration
			//   ($COPILOT_HOME/mcp-config.json, else ~/.copilot/mcp-config.json)
			// https://code.visualstudio.com/docs/agents/reference/agent-skills-reference (~/.copilot/skills;
			//   the page does not say COPILOT_HOME moves it, so the skill path ignores it)
			Docs:  "https://code.visualstudio.com/docs/agents/reference/mcp-configuration",
			Marks: []string{".copilot"}, Apps: []string{"Visual Studio Code.app"}, Bins: []string{"code"},
			format: jsonc, key: "mcpServers", entry: typed,
			config: func(e Env) string { return filepath.Join(e.dir("COPILOT_HOME", ".copilot"), "mcp-config.json") },
			skills: func(e Env) string { return e.path(".copilot", "skills") },
		},
		{
			ID: "gemini", Name: "Gemini CLI",
			// https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md
			// https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/skills.md
			// https://github.com/google-gemini/gemini-cli/blob/main/docs/reference/configuration.md
			//   (GEMINI_CLI_HOME holds the .gemini folder when set)
			Docs:  "https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md",
			Marks: []string{".gemini/settings.json"}, Bins: []string{"gemini"},
			format: jsonc, key: "mcpServers", entry: stdio,
			config: func(e Env) string { return e.geminiDir("settings.json") },
			skills: func(e Env) string { return e.geminiDir("skills") },
		},
		{
			ID: "antigravity", Name: "Antigravity",
			// https://antigravity.google/docs/mcp (~/.gemini/config/mcp_config.json, CLI and IDE)
			// https://antigravity.google/docs/skills (~/.gemini/config/skills)
			Docs:  "https://antigravity.google/docs/mcp",
			Marks: []string{".gemini/config", ".gemini/antigravity", ".gemini/antigravity-cli"},
			Apps:  []string{"Antigravity.app"}, Bins: []string{"agy"},
			format: jsonc, key: "mcpServers", entry: stdio,
			config: func(e Env) string { return e.path(".gemini", "config", "mcp_config.json") },
			skills: func(e Env) string { return e.path(".gemini", "config", "skills") },
		},
		{
			ID: "zed", Name: "Zed",
			// https://zed.dev/docs/ai/mcp (context_servers), https://zed.dev/docs/configuring-zed
			//   (~/.config/zed/settings.json on macOS and Linux)
			Docs:  "https://zed.dev/docs/ai/mcp",
			Marks: []string{".config/zed"}, Apps: []string{"Zed.app"}, Bins: []string{"zed"},
			format: jsonc, key: "context_servers", entry: stdio,
			config: func(e Env) string { return e.path(".config", "zed", "settings.json") },
			// https://zed.dev/docs/ai/skills (~/.agents/skills, shared with Codex)
			skills: func(e Env) string { return e.path(".agents", "skills") },
		},
		{
			ID: "kiro", Name: "Kiro",
			// https://kiro.dev/docs/mcp/configuration/ (~/.kiro/settings/mcp.json)
			// https://kiro.dev/docs/skills/ (~/.kiro/skills)
			Docs:  "https://kiro.dev/docs/mcp/configuration/",
			Marks: []string{".kiro"}, Apps: []string{"Kiro.app"}, Bins: []string{"kiro", "kiro-cli"},
			format: jsonc, key: "mcpServers", entry: stdio,
			config: func(e Env) string { return e.path(".kiro", "settings", "mcp.json") },
			skills: func(e Env) string { return e.path(".kiro", "skills") },
		},
		{
			ID: "commandcode", Name: "Command Code",
			// https://commandcode.ai/docs/mcp/manage (user scope: ~/.commandcode/mcp.json;
			//   stdio shape confirmed by running `cmd mcp add --scope user` in a scratch HOME)
			// https://commandcode.ai/docs/skills (~/.commandcode/skills)
			Docs:  "https://commandcode.ai/docs/mcp/manage",
			Marks: []string{".commandcode"}, Bins: []string{"commandcode", "cmd"},
			format: jsonc, key: "mcpServers",
			entry: func(command string) []pair {
				return append([]pair{{"transport", "stdio"}, {"enabled", true}}, stdio(command)...)
			},
			config: func(e Env) string { return e.path(".commandcode", "mcp.json") },
			skills: func(e Env) string { return e.path(".commandcode", "skills") },
		},
		{
			ID: "devin", Name: "Devin CLI",
			// https://docs.devin.ai/cli/extensibility/mcp/configuration.md
			//   (~/.config/devin/mcp_config.json; the page documents no XDG override)
			Docs:  "https://docs.devin.ai/cli/extensibility/mcp/configuration.md",
			Marks: []string{".config/devin"}, Bins: []string{"devin"},
			format: jsonc, key: "mcpServers", entry: stdio,
			config: func(e Env) string { return e.path(".config", "devin", "mcp_config.json") },
			// https://docs.devin.ai/cli/extensibility/skills.md (~/.config/devin/skills)
			skills: func(e Env) string { return e.path(".config", "devin", "skills") },
		},
	}
}

// Find looks an agent up by id.
func Find(id string) (Agent, bool) {
	for _, a := range All() {
		if a.ID == strings.ToLower(id) {
			return a, true
		}
	}
	return Agent{}, false
}

// IDs lists every agent id.
func IDs() []string {
	var ids []string
	for _, a := range All() {
		ids = append(ids, a.ID)
	}
	return ids
}

// Detected reports whether the agent is on this Mac.
func (a Agent) Detected(e Env) bool {
	if exists(a.config(e)) {
		return true
	}
	for _, m := range a.Marks {
		if exists(e.path(m)) {
			return true
		}
	}
	for _, app := range a.Apps {
		for _, dir := range e.Apps {
			if exists(filepath.Join(dir, app)) {
				return true
			}
		}
	}
	for _, bin := range a.Bins {
		if _, err := e.LookPath(bin); err == nil {
			return true
		}
	}
	return false
}

// ConfigPath is the MCP file microwave edits for this agent.
func (a Agent) ConfigPath(e Env) string { return a.config(e) }

// SkillPath is where SKILL.md is installed, or "" without a skills folder.
func (a Agent) SkillPath(e Env) string {
	if a.skills == nil {
		return ""
	}
	return filepath.Join(a.skills(e), ServerName, "SKILL.md")
}

// Hint is how to use the skill when the agent has no skills folder.
func (a Agent) Hint() string { return a.hint }

// brewBins are the stable launcher directories Homebrew links into.
var brewBins = []string{"/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin"}

// Executable is the absolute path agents should launch: the running binary
// with symlinks resolved, except that a Homebrew Cellar path (which changes
// on every upgrade) keeps the stable symlink in Homebrew's own bin folder.
// Any other symlink (a project-local link, say) is resolved, so what gets
// written into user-wide configs is the real file.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return exe, nil
	}
	return stableExecutable(exe, resolved), nil
}

func stableExecutable(exe, resolved string) string {
	if !strings.Contains(resolved, "/Cellar/") || strings.Contains(exe, "/Cellar/") {
		return resolved
	}
	for _, dir := range brewBins {
		if filepath.Dir(exe) == dir {
			return exe
		}
	}
	return resolved
}
