package agents

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/vipulgupta2048/microwave/skill"
)

// Actions reported per file.
const (
	Added     = "added"
	Updated   = "updated"
	Unchanged = "unchanged"
	Removed   = "removed"
	Absent    = "absent"
)

// MCP states reported by Inspect.
const (
	Connected  = "connected"
	Stale      = "stale" // an entry exists but launches something else
	Missing    = "missing"
	Unreadable = "unreadable"
)

// Change is what happened (or, in a dry run, would happen) to one file.
type Change struct {
	Path   string   `json:"path"`
	Action string   `json:"action"`
	Diff   []string `json:"diff,omitempty"`
}

// Result is the outcome for one agent.
type Result struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	MCP   *Change `json:"mcp,omitempty"`
	Skill *Change `json:"skill,omitempty"`
	// Hint says how to use the skill when the agent has no skills folder.
	Hint  string `json:"hint,omitempty"`
	Error string `json:"error,omitempty"`
}

// Options control Add and Remove.
type Options struct {
	Command string // absolute path of the microwave binary (Add)
	DryRun  bool
}

// Status is the read-only view of one agent.
type Status struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Detected bool   `json:"detected"`
	Config   string `json:"config"`
	MCP      string `json:"mcp"`
	Skill    string `json:"skill"` // current, outdated, missing, none
	SkillAt  string `json:"skillPath,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Error    string `json:"error,omitempty"`
}

// read returns the file's text. A missing file is empty text, not an error.
func read(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

// Inspect reports whether microwave is connected to the agent.
func (a Agent) Inspect(e Env, command string) Status {
	st := Status{ID: a.ID, Name: a.Name, Detected: a.Detected(e), Config: a.config(e), Hint: a.hint}
	src, err := read(st.Config)
	if err == nil {
		st.MCP, err = a.state(src, command)
	}
	if err != nil {
		st.MCP, st.Error = Unreadable, err.Error()
	}
	st.Skill, st.SkillAt = "none", a.SkillPath(e)
	if st.SkillAt == "" {
		return st
	}
	body, err := read(st.SkillAt)
	switch {
	case err != nil || body == "":
		st.Skill = "missing"
	case body == skill.Markdown:
		st.Skill = "current"
	default:
		st.Skill = "outdated"
	}
	return st
}

// entryText returns the raw text of our entry, if the file has one.
func (a Agent) entryText(src string) (string, bool, error) {
	if a.format == toml {
		return tomlEntry(src, a.key+"."+ServerName)
	}
	return jsonEntry(src, a.key, ServerName)
}

func (a Agent) state(src, command string) (string, error) {
	raw, ok, err := a.entryText(src)
	switch {
	case err != nil:
		return "", err
	case !ok:
		return Missing, nil
	case a.matches(raw, command):
		return Connected, nil
	}
	return Stale, nil
}

func (a Agent) matches(raw, command string) bool {
	if a.format == toml {
		return tomlMatches(raw, a.entry(command))
	}
	return pairsMatch(raw, a.entry(command))
}

// Add connects microwave to the agent: MCP entry, then skill.
func (a Agent) Add(e Env, o Options) Result {
	r := Result{ID: a.ID, Name: a.Name, Hint: a.hint}
	var err error
	if r.MCP, err = a.editMCP(e, o, false); err != nil {
		r.Error = err.Error()
		return r
	}
	if path := a.SkillPath(e); path != "" {
		if r.Skill, err = writeSkill(path, o.DryRun); err != nil {
			r.Error = err.Error()
		}
	}
	return r
}

// Remove disconnects microwave from the agent. A skill file is deleted
// only when it still holds exactly what we installed.
func (a Agent) Remove(e Env, o Options) Result {
	r := Result{ID: a.ID, Name: a.Name}
	var err error
	if r.MCP, err = a.editMCP(e, o, true); err != nil {
		r.Error = err.Error()
		return r
	}
	if path := a.SkillPath(e); path != "" {
		if r.Skill, err = removeSkill(path, o.DryRun); err != nil {
			r.Error = err.Error()
		}
	}
	return r
}

func (a Agent) editMCP(e Env, o Options, remove bool) (*Change, error) {
	path := a.config(e)
	src, err := read(path)
	if err != nil {
		return nil, err
	}
	unusable := func(err error) (*Change, error) {
		return nil, fmt.Errorf("%s is not usable (%w); fix it by hand and run again, nothing was changed", path, err)
	}
	_, existed, err := a.entryText(src)
	if err != nil {
		return unusable(err)
	}
	var out string
	var changed bool
	switch {
	case remove && a.format == toml:
		out, changed, err = removeTOML(src, a.key+"."+ServerName)
	case remove:
		out, changed, err = removeJSONC(src, a.key, ServerName)
	case a.format == toml:
		out, changed, err = upsertTOML(src, a.key+"."+ServerName, a.entry(o.Command))
	default:
		out, changed, err = upsertJSONC(src, a.key, ServerName, a.entry(o.Command))
	}
	if err != nil {
		return unusable(err)
	}
	c := &Change{Path: path, Action: Unchanged}
	switch {
	case remove && !changed:
		c.Action = Absent
	case remove:
		c.Action = Removed
	case changed && existed:
		c.Action = Updated
	case changed:
		c.Action = Added
	}
	if !changed {
		return c, nil
	}
	c.Diff = diff(src, out)
	if o.DryRun {
		return c, nil
	}
	return c, writeFile(path, out)
}

func writeSkill(path string, dry bool) (*Change, error) {
	old, err := read(path)
	if err != nil {
		return nil, err
	}
	c := &Change{Path: path, Action: Added}
	switch {
	case old == skill.Markdown:
		c.Action = Unchanged
		return c, nil
	case old != "":
		c.Action = Updated
	}
	if dry {
		return c, nil
	}
	return c, writeFile(path, skill.Markdown)
}

func removeSkill(path string, dry bool) (*Change, error) {
	old, err := read(path)
	if err != nil {
		return nil, err
	}
	c := &Change{Path: path, Action: Absent}
	if old == "" {
		return c, nil
	}
	if old != skill.Markdown {
		// Someone edited it: not ours to delete.
		c.Action = Unchanged
		return c, nil
	}
	c.Action = Removed
	if dry {
		return c, nil
	}
	if err := os.Remove(path); err != nil {
		return c, err
	}
	_ = os.Remove(filepath.Dir(path)) // only succeeds when empty
	return c, nil
}

// writeFile replaces path atomically. The first time it overwrites an
// existing file it keeps a copy at path+".bak". Symlinked files (dotfile
// managers) are written through the link.
func writeFile(path, content string) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
		if err := backup(path, mode); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".microwave-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func backup(path string, mode fs.FileMode) error {
	bak := path + ".bak"
	if exists(bak) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(bak, data, mode)
}

// diff lists the lines that differ: the common head and tail are dropped, so
// unrelated parts of a config (tokens included) never appear.
func diff(old, new string) []string {
	a, b := strings.Split(old, "\n"), strings.Split(new, "\n")
	if old == "" {
		a = nil
	}
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	var out []string
	for _, l := range a[head : len(a)-tail] {
		out = append(out, "- "+l)
	}
	for _, l := range b[head : len(b)-tail] {
		out = append(out, "+ "+l)
	}
	return out
}
