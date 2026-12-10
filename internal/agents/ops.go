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
	// KeepSkills lists skill files Remove must leave: another agent that
	// stays connected reads the same file.
	KeepSkills map[string]bool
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
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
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
	if path := a.SkillPath(e); path != "" && !o.KeepSkills[path] {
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
	if changed {
		if err := a.verify(src, out, o, remove); err != nil {
			return unusable(err)
		}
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
	if o.DryRun {
		c.Diff = a.preview(o.Command, remove)
		return c, nil
	}
	return c, writeFile(path, src, out, 0o600)
}

// preview shows only what microwave itself writes or removes. It never
// echoes the rest of the file, which may hold other servers' credentials.
func (a Agent) preview(command string, remove bool) []string {
	if remove {
		return []string{"- the " + ServerName + " entry"}
	}
	var body string
	if a.format == toml {
		body = "[" + a.key + "." + ServerName + "]\n" + strings.Join(tomlLines(a.entry(command)), "\n")
	} else {
		body = jsonScalar(ServerName) + ": " + renderJSON(a.entry(command), "", "  ", false)
	}
	var out []string
	for _, l := range strings.Split(body, "\n") {
		out = append(out, "+ "+l)
	}
	return out
}

// verify checks the edited text before anything is written: it must still
// parse, and our entry must be exactly present or absent.
func (a Agent) verify(src, out string, o Options, remove bool) error {
	if a.format == toml {
		return checkTOMLEdit(src, out, a.key+"."+ServerName, a.entry(o.Command), remove)
	}
	raw, present, err := jsonEntry(out, a.key, ServerName)
	switch {
	case err != nil:
		return fmt.Errorf("the edit would break the file (%w)", err)
	case remove && present:
		return errors.New("the entry could not be removed cleanly")
	case !remove && !(present && pairsMatch(raw, a.entry(o.Command))):
		return errors.New("the entry could not be written cleanly")
	}
	return nil
}

// notLink refuses a skill file that is a symlink: the skill folder is not
// ours, so we do not write through a link to somewhere else.
func notLink(path string) error {
	for _, p := range []string{path, filepath.Dir(path)} {
		if info, err := os.Lstat(p); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink; not touching it", p)
		}
	}
	return nil
}

func writeSkill(path string, dry bool) (*Change, error) {
	if err := notLink(path); err != nil {
		return nil, err
	}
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
	return c, writeFile(path, old, skill.Markdown, 0o644)
}

func removeSkill(path string, dry bool) (*Change, error) {
	if err := notLink(path); err != nil {
		return nil, err
	}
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
	_ = os.Remove(filepath.Dir(path)) // only succeeds when empty; notLink ruled out a symlinked folder
	return c, nil
}

// writeFile replaces path atomically. expected is the text the edit was
// built from: if the file changed since (an agent saving its own config),
// nothing is written. The first time it overwrites an existing file it keeps
// a copy at path+".bak". Symlinked config files (dotfile managers) are
// written through the link. New files get perm; existing files keep theirs.
func writeFile(path, expected, content string, perm fs.FileMode) error {
	path = resolveLink(path)
	mode := perm
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
		if err := backup(path, mode); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), dirPerm(perm)); err != nil {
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
	if now, err := read(path); err != nil || now != expected {
		return fmt.Errorf("%s changed while microwave was editing it; nothing was written, run the command again", path)
	}
	return os.Rename(tmp.Name(), path)
}

// resolveLink follows symlinks, including one whose target does not exist
// yet (a dotfile manager's placeholder), so we write the target and leave
// the link in place.
func resolveLink(path string) string {
	for i := 0; i < 16; i++ {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			break
		}
		next, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(path), next)
		}
		path = next
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func dirPerm(perm fs.FileMode) fs.FileMode {
	if perm&0o077 == 0 {
		return 0o700
	}
	return 0o755
}

// backup keeps the original beside the config the first time we change it.
// The copy is created exclusively (never through a planted symlink) and a
// half-written copy is removed, so a retry cannot mistake it for a backup.
func backup(path string, mode fs.FileMode) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path+".bak", os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode&0o600|0o400)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path + ".bak")
		return werr
	}
	return nil
}
