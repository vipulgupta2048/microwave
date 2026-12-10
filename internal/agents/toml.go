package agents

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	gotoml "github.com/pelletier/go-toml/v2"
)

// TOML editing for Codex's config.toml. Same idea as jsonc.go: splice one
// [mcp_servers.<name>] table into the original text, touching nothing else.

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlValue(v any) string {
	switch t := v.(type) {
	case string:
		return tomlString(t)
	case bool:
		return fmt.Sprint(t)
	case []string:
		parts := make([]string, len(t))
		for i, s := range t {
			parts[i] = tomlString(s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return `""`
}

func tomlLines(entry []pair) []string {
	lines := make([]string, len(entry))
	for i, kv := range entry {
		lines[i] = kv.k + " = " + tomlValue(kv.v)
	}
	return lines
}

var tomlHeader = regexp.MustCompile(`^\s*\[`)

func tomlHeaderRe(table string) *regexp.Regexp {
	return regexp.MustCompile(`^\s*\[\s*` + strings.ReplaceAll(regexp.QuoteMeta(table), `\.`, `\s*\.\s*`) + `\s*\]\s*(#.*)?$`)
}

// tomlBlock locates the lines of [table] (header included, sub-tables
// included). It returns an error for layouts it will not touch.
func tomlBlock(lines []string, table string) (start, end int, err error) {
	if !utf8.ValidString(strings.Join(lines, "\n")) {
		return 0, 0, fmt.Errorf("the file is not valid UTF-8")
	}
	parent, name, _ := strings.Cut(table, ".")
	dotted := regexp.MustCompile(`^\s*` + parent + `\s*(=|\.\s*"?` + regexp.QuoteMeta(name) + `"?\s*(\.|=))`)
	header := tomlHeaderRe(table)
	quoted := tomlHeaderRe(parent + `."` + name + `"`)
	sub := regexp.MustCompile(`^\s*\[\s*` + parent + `\s*\.\s*"?` + regexp.QuoteMeta(name) + `"?\s*\.`)
	start = -1
	for i, line := range lines {
		switch {
		case start < 0 && (header.MatchString(line) || quoted.MatchString(line)):
			start, end = i, i+1
		case start < 0 && dotted.MatchString(line):
			return 0, 0, fmt.Errorf("%s is set with dotted keys or an inline table; edit it by hand", table)
		case start >= 0 && tomlHeader.MatchString(line) && !sub.MatchString(line):
			return start, end, nil
		case start >= 0:
			end = i + 1
		}
	}
	if start < 0 {
		return -1, -1, nil
	}
	return start, end, nil
}

func tomlKeyLine(block []string, key string) int {
	re := regexp.MustCompile(`^\s*` + key + `\s*=`)
	for i, l := range block {
		if i > 0 && tomlHeader.MatchString(l) {
			break // keys below a sub-table header belong to that sub-table
		}
		if re.MatchString(l) {
			return i
		}
	}
	return -1
}

func splitLines(src string) []string {
	if src == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(src, "\n"), "\n")
}

func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// upsertTOML sets [table] to the entry's keys, leaving keys it does not
// own (env, timeouts) alone.
func upsertTOML(src, table string, entry []pair) (string, bool, error) {
	lines := splitLines(strings.ReplaceAll(src, "\r\n", "\n"))
	start, end, err := tomlBlock(lines, table)
	if err != nil {
		return "", false, err
	}
	want := tomlLines(entry)
	if start < 0 {
		out := append([]string{}, lines...)
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "["+table+"]")
		out = append(out, want...)
		return joinLines(out), true, nil
	}
	block := append([]string{}, lines[start:end]...)
	changed := false
	for i, kv := range entry {
		at := tomlKeyLine(block, kv.k)
		switch {
		case at < 0:
			block = append(block[:1+i], append([]string{want[i]}, block[1+i:]...)...)
			changed = true
		case strings.TrimSpace(block[at]) != want[i]:
			block[at] = want[i]
			changed = true
		}
	}
	// A server the user switched off is not connected: switch it back on.
	if at := tomlKeyLine(block, "enabled"); at >= 0 && strings.TrimSpace(strings.SplitN(block[at], "#", 2)[0]) == "enabled = false" {
		block[at] = "enabled = true"
		changed = true
	}
	if !changed {
		return src, false, nil
	}
	out := append(append(append([]string{}, lines[:start]...), block...), lines[end:]...)
	return joinLines(out), true, nil
}

func removeTOML(src, table string) (string, bool, error) {
	lines := splitLines(strings.ReplaceAll(src, "\r\n", "\n"))
	start, end, err := tomlBlock(lines, table)
	if err != nil {
		return "", false, err
	}
	if start < 0 {
		return src, false, nil
	}
	// Drop one blank line that separated the table from what follows.
	if end < len(lines) && strings.TrimSpace(lines[end]) == "" {
		end++
	} else if start > 0 && strings.TrimSpace(lines[start-1]) == "" {
		start--
	}
	out := append(append([]string{}, lines[:start]...), lines[end:]...)
	return joinLines(out), true, nil
}

// tomlDoc parses src with a real TOML parser. The line-based editing above
// is only trusted after this parser agrees with it (see checkTOMLEdit).
func tomlDoc(src string) (map[string]any, error) {
	doc := map[string]any{}
	if err := gotoml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, fmt.Errorf("invalid TOML: %s", firstLine(err.Error()))
	}
	return doc, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// tomlServer returns the parsed table at "parent.name".
func tomlServer(doc map[string]any, table string) (map[string]any, bool) {
	parent, name, _ := strings.Cut(table, ".")
	servers, ok := doc[parent].(map[string]any)
	if !ok {
		return nil, false
	}
	entry, ok := servers[name].(map[string]any)
	return entry, ok
}

// tomlEntry returns the server table as JSON (parsed, so inline tables,
// quoted keys and multi-line values all read correctly), if present.
func tomlEntry(src, table string) (string, bool, error) {
	doc, err := tomlDoc(src)
	if err != nil {
		return "", false, err
	}
	entry, ok := tomlServer(doc, table)
	if !ok {
		return "", false, nil
	}
	raw, err := json.Marshal(entry)
	return string(raw), true, err
}

// tomlMatches reports whether the server (as JSON) already launches the
// entry and is not switched off.
func tomlMatches(raw string, entry []pair) bool {
	if !pairsMatch(raw, entry) {
		return false
	}
	var have map[string]any
	_ = json.Unmarshal([]byte(raw), &have)
	return have["enabled"] != false
}

// checkTOMLEdit proves an edit changed only our server: the new text must
// parse, and everything outside the server table must equal the old parse.
// On any mismatch the edit is refused, so a layout the line editor does not
// understand can never corrupt the file.
func checkTOMLEdit(old, edited, table string, entry []pair, remove bool) error {
	before, err := tomlDoc(old)
	if err != nil {
		return err
	}
	after, err := tomlDoc(edited)
	if err != nil {
		return fmt.Errorf("the edit would break the file (%w); edit it by hand", err)
	}
	parent, name, _ := strings.Cut(table, ".")
	srv, found := tomlServer(after, table)
	switch {
	case remove && found:
		return fmt.Errorf("%s is spelled in a way this editor cannot remove; edit it by hand", table)
	case !remove && !(found && tomlMatches(mustJSON(srv), entry)):
		return fmt.Errorf("%s is spelled in a way this editor cannot update; edit it by hand", table)
	}
	dropServer(before, parent, name)
	dropServer(after, parent, name)
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("the edit would change settings outside %s; edit it by hand", table)
	}
	return nil
}

func dropServer(doc map[string]any, parent, name string) {
	if servers, ok := doc[parent].(map[string]any); ok {
		delete(servers, name)
		if len(servers) == 0 {
			delete(doc, parent)
		}
	}
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
