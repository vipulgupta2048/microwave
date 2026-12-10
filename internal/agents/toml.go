package agents

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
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

// tomlEntry returns the text of the table if present.
func tomlEntry(src, table string) (string, bool, error) {
	lines := splitLines(strings.ReplaceAll(src, "\r\n", "\n"))
	start, end, err := tomlBlock(lines, table)
	if err != nil || start < 0 {
		return "", false, err
	}
	return strings.Join(lines[start:end], "\n"), true, nil
}

// tomlMatches reports whether the table text already holds the entry.
func tomlMatches(text string, entry []pair) bool {
	block := strings.Split(text, "\n")
	for i, kv := range entry {
		at := tomlKeyLine(block, kv.k)
		if at < 0 || strings.TrimSpace(block[at]) != tomlLines(entry)[i] {
			return false
		}
	}
	return true
}
