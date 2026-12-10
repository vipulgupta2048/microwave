package agents

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// JSONC editing. Agent configs are hand-edited files (comments, trailing
// commas, the user's own key order), so we never parse-and-reserialize them.
// parseJSONC records byte spans and the edits below splice text into the
// original, which leaves every other byte of the file untouched.

type jnode struct {
	kind       byte // 'o' object, 'a' array, 'v' scalar or string
	start, end int
	members    []jmember
}

type jmember struct {
	key        string
	start, end int // from the key's first quote to the end of its value
	val        *jnode
}

func (n *jnode) find(key string) (int, *jmember) {
	for i := range n.members {
		if n.members[i].key == key {
			return i, &n.members[i]
		}
	}
	return -1, nil
}

type jparser struct {
	s string
	i int
}

func (p *jparser) errf(format string, args ...any) error {
	line := 1 + strings.Count(p.s[:min(p.i, len(p.s))], "\n")
	return fmt.Errorf("invalid JSON at line %d: %s", line, fmt.Sprintf(format, args...))
}

// skip passes whitespace, a BOM and // and /* */ comments.
func (p *jparser) skip() error {
	for p.i < len(p.s) {
		switch c := p.s[p.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.i++
		case strings.HasPrefix(p.s[p.i:], "\xef\xbb\xbf"):
			p.i += 3
		case strings.HasPrefix(p.s[p.i:], "//"):
			end := strings.IndexByte(p.s[p.i:], '\n')
			if end < 0 {
				p.i = len(p.s)
			} else {
				p.i += end
			}
		case strings.HasPrefix(p.s[p.i:], "/*"):
			end := strings.Index(p.s[p.i+2:], "*/")
			if end < 0 {
				return p.errf("unterminated comment")
			}
			p.i += end + 4
		default:
			return nil
		}
	}
	return nil
}

func (p *jparser) value(depth int) (*jnode, error) {
	if depth > 200 {
		return nil, p.errf("nested too deeply")
	}
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.i >= len(p.s) {
		return nil, p.errf("unexpected end of file")
	}
	switch p.s[p.i] {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		start := p.i
		if _, err := p.str(); err != nil {
			return nil, err
		}
		return &jnode{kind: 'v', start: start, end: p.i}, nil
	}
	start := p.i
	for p.i < len(p.s) && !strings.ContainsRune(" \t\r\n,]}/:", rune(p.s[p.i])) {
		p.i++
	}
	if start == p.i {
		return nil, p.errf("unexpected character")
	}
	if !json.Valid([]byte(p.s[start:p.i])) {
		return nil, p.errf("not a valid JSON value")
	}
	return &jnode{kind: 'v', start: start, end: p.i}, nil
}

func (p *jparser) str() (string, error) {
	start := p.i
	p.i++
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case '\\':
			p.i++
		case '"':
			p.i++
			var out string
			if err := json.Unmarshal([]byte(p.s[start:p.i]), &out); err != nil {
				return "", p.errf("bad string")
			}
			return out, nil
		case '\n':
			return "", p.errf("unterminated string")
		}
		p.i++
	}
	return "", p.errf("unterminated string")
}

func (p *jparser) object(depth int) (*jnode, error) {
	n := &jnode{kind: 'o', start: p.i}
	p.i++
	for {
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.i >= len(p.s) {
			return nil, p.errf("unterminated object")
		}
		if p.s[p.i] == '}' {
			p.i++
			n.end = p.i
			return n, nil
		}
		if p.s[p.i] != '"' {
			return nil, p.errf("expected a quoted key")
		}
		m := jmember{start: p.i}
		key, err := p.str()
		if err != nil {
			return nil, err
		}
		m.key = key
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return nil, p.errf("expected ':' after a key")
		}
		p.i++
		if m.val, err = p.value(depth + 1); err != nil {
			return nil, err
		}
		m.end = m.val.end
		n.members = append(n.members, m)
		if err := p.skip(); err != nil {
			return nil, err
		}
		switch {
		case p.i < len(p.s) && p.s[p.i] == ',':
			p.i++
		case p.i < len(p.s) && p.s[p.i] == '}':
		default:
			return nil, p.errf("expected ',' or '}'")
		}
	}
}

func (p *jparser) array(depth int) (*jnode, error) {
	n := &jnode{kind: 'a', start: p.i}
	p.i++
	for {
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.i >= len(p.s) {
			return nil, p.errf("unterminated array")
		}
		if p.s[p.i] == ']' {
			p.i++
			n.end = p.i
			return n, nil
		}
		if _, err := p.value(depth + 1); err != nil {
			return nil, err
		}
		if err := p.skip(); err != nil {
			return nil, err
		}
		switch {
		case p.i < len(p.s) && p.s[p.i] == ',':
			p.i++
		case p.i < len(p.s) && p.s[p.i] == ']':
		default:
			return nil, p.errf("expected ',' or ']'")
		}
	}
}

// parseJSONC parses a document whose root must be an object. A file with
// only whitespace is an empty object.
func parseJSONC(src string) (*jnode, error) {
	p := &jparser{s: src}
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.i >= len(src) {
		return &jnode{kind: 'o', start: 0, end: 0}, nil
	}
	if src[p.i] != '{' {
		return nil, p.errf("the top level must be an object")
	}
	root, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.i < len(src) {
		return nil, p.errf("unexpected content after the top-level object")
	}
	return root, nil
}

// pair is one ordered key/value of an MCP entry: string, bool or []string.
type pair struct {
	k string
	v any
}

func jsonScalar(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// renderJSON writes an entry at the given indent. Compact keeps one line.
func renderJSON(pairs []pair, indent, unit string, compact bool) string {
	parts := make([]string, len(pairs))
	for i, kv := range pairs {
		parts[i] = jsonScalar(kv.k) + ": " + jsonScalar(kv.v)
	}
	if compact {
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "{\n" + indent + unit + strings.Join(parts, ",\n"+indent+unit) + "\n" + indent + "}"
}

// conflictKeys switch a server to a remote transport. An entry that has one
// next to our command is not the local server we want.
var conflictKeys = []string{"url", "httpUrl", "serverUrl"}

// pairsMatch reports whether raw (the existing entry text, comments and
// trailing commas allowed) holds every desired key with the desired value
// and no remote-transport key. Other keys the user added are fine.
func pairsMatch(raw string, want []pair) bool {
	node, err := parseJSONC(raw)
	if err != nil || node.kind != 'o' {
		return false
	}
	for _, k := range conflictKeys {
		if _, m := node.find(k); m != nil {
			return false
		}
	}
	if switchedOff(raw, node) {
		return false
	}
	for _, kv := range want {
		_, m := node.find(kv.k)
		if m == nil {
			return false
		}
		var have, wantV any
		if json.Unmarshal([]byte(raw[m.val.start:m.val.end]), &have) != nil {
			return false
		}
		_ = json.Unmarshal([]byte(jsonScalar(kv.v)), &wantV)
		if !reflect.DeepEqual(have, wantV) {
			return false
		}
	}
	return true
}

func lineIndent(src string, pos int) string {
	start := strings.LastIndexByte(src[:pos], '\n') + 1
	end := start
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	return src[start:end]
}

// detectUnit finds the file's indent step from its first top-level member.
func detectUnit(src string, root *jnode) string {
	if len(root.members) > 0 {
		if ind := lineIndent(src, root.members[0].start); ind != "" && strings.TrimSpace(src[strings.LastIndexByte(src[:root.members[0].start], '\n')+1:root.members[0].start]) == "" {
			return ind
		}
	}
	return "  "
}

// upsertJSONC sets container[name] to the entry, creating container (a
// top-level object) when it is missing. It returns the new text and whether
// anything changed. A different existing entry is replaced.
func upsertJSONC(src, container, name string, entry []pair) (string, bool, error) {
	root, err := parseJSONC(src)
	if err != nil {
		return "", false, err
	}
	if len(root.members) == 0 && root.end == 0 {
		// Nothing but whitespace or comments: add an object after them.
		if strings.TrimSpace(src) == "" {
			src = "{}"
		} else {
			src = strings.TrimRight(src, " \t\r\n") + "\n{}\n"
		}
		if root, err = parseJSONC(src); err != nil {
			return "", false, err
		}
	}
	unit := detectUnit(src, root)
	_, cm := root.find(container)
	if cm == nil {
		text := jsonScalar(container) + ": " + renderObject(name, entry, unit, unit, false)
		return insertMember(src, root, text, "", unit), true, nil
	}
	if cm.val.kind != 'o' {
		return "", false, fmt.Errorf("%q is not an object, so there is nowhere to add the server", container)
	}
	if err := uniqueKey(cm.val, name); err != nil {
		return "", false, err
	}
	_, em := cm.val.find(name)
	if em != nil {
		raw := src[em.val.start:em.val.end]
		if pairsMatch(raw, entry) {
			return src, false, nil
		}
		indent := lineIndent(src, em.start)
		if out, ok := patchEntry(src, container, name, entry, unit); ok {
			return out, true, nil
		}
		return src[:em.val.start] + renderJSON(entry, indent, unit, false) + src[em.val.end:], true, nil
	}
	indent := lineIndent(src, cm.start)
	text := jsonScalar(name) + ": " + renderJSON(entry, indent+unit, unit, false)
	return insertMember(src, cm.val, text, indent, unit), true, nil
}

// uniqueKey refuses an object that holds the key twice: parsers disagree
// on which copy wins, so we could not tell what the agent will launch.
func uniqueKey(obj *jnode, key string) error {
	n := 0
	for _, m := range obj.members {
		if m.key == key {
			n++
		}
	}
	if n > 1 {
		return fmt.Errorf("%q appears %d times in the same object", key, n)
	}
	return nil
}

// locate finds container[name] in src.
func locate(src, container, name string) (*jnode, *jmember, error) {
	root, err := parseJSONC(src)
	if err != nil {
		return nil, nil, err
	}
	_, cm := root.find(container)
	if cm == nil || cm.val.kind != 'o' {
		return nil, nil, fmt.Errorf("%q is not an object", container)
	}
	_, em := cm.val.find(name)
	if em == nil {
		return nil, nil, fmt.Errorf("%q is missing", name)
	}
	return cm.val, em, nil
}

// switchedOff reports "disabled": true or "enabled": false in an entry.
func switchedOff(raw string, node *jnode) bool {
	for key, off := range map[string]string{"disabled": "true", "enabled": "false"} {
		if _, m := node.find(key); m != nil && raw[m.val.start:m.val.end] == off {
			return true
		}
	}
	return false
}

type edit struct {
	at, end int
	text    string
}

func hasEdit(edits []edit, at int) bool {
	for _, e := range edits {
		if e.at == at {
			return true
		}
	}
	return false
}

// patchEntry updates container[name] key by key, so the user's other
// settings in it (env, tool allowlists, comments) survive. It reports false
// when the entry cannot be patched safely (not an object, a duplicated key,
// or a remote-transport key), and the caller replaces it whole.
func patchEntry(src, container, name string, entry []pair, unit string) (string, bool) {
	_, em, err := locate(src, container, name)
	if err != nil || em.val.kind != 'o' {
		return "", false
	}
	obj := em.val
	for _, k := range conflictKeys {
		if _, m := obj.find(k); m != nil {
			return "", false
		}
	}
	var edits []edit
	var missing []pair
	for _, kv := range entry {
		if uniqueKey(obj, kv.k) != nil {
			return "", false
		}
		_, m := obj.find(kv.k)
		if m == nil {
			missing = append(missing, kv)
			continue
		}
		var have, want any
		if json.Unmarshal([]byte(src[m.val.start:m.val.end]), &have) == nil {
			_ = json.Unmarshal([]byte(jsonScalar(kv.v)), &want)
			if reflect.DeepEqual(have, want) {
				continue
			}
		}
		edits = append(edits, edit{m.val.start, m.val.end, jsonScalar(kv.v)})
	}
	// A server the user switched off is not connected: switch it back on.
	for key, on := range map[string]string{"disabled": "false", "enabled": "true"} {
		if _, m := obj.find(key); m != nil && switchedOff(src, obj) {
			if cur := src[m.val.start:m.val.end]; cur != on && !hasEdit(edits, m.val.start) {
				edits = append(edits, edit{m.val.start, m.val.end, on})
			}
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].at < edits[j].at })
	// Last edit first, so earlier offsets stay valid.
	out := src
	for i := len(edits) - 1; i >= 0; i-- {
		out = out[:edits[i].at] + edits[i].text + out[edits[i].end:]
	}
	for _, kv := range missing {
		_, em2, err := locate(out, container, name)
		if err != nil {
			return "", false
		}
		out = insertMember(out, em2.val, jsonScalar(kv.k)+": "+jsonScalar(kv.v), lineIndent(out, em2.start), unit)
	}
	return out, true
}

func renderObject(name string, entry []pair, indent, unit string, compact bool) string {
	inner := indent + unit
	return "{\n" + inner + jsonScalar(name) + ": " + renderJSON(entry, inner, unit, compact) + "\n" + indent + "}"
}

// insertMember appends text as the last member of obj. parentIndent is the
// indent of the line that holds obj's opening brace.
func insertMember(src string, obj *jnode, text, parentIndent, unit string) string {
	inner := parentIndent + unit
	if len(obj.members) == 0 {
		between := src[obj.start+1 : obj.end-1]
		if strings.TrimSpace(between) == "" {
			return src[:obj.start+1] + "\n" + inner + text + "\n" + parentIndent + src[obj.end-1:]
		}
		return src[:obj.start+1] + "\n" + inner + text + src[obj.start+1:]
	}
	last := obj.members[len(obj.members)-1]
	sameLine := !strings.Contains(src[obj.start:obj.members[0].start], "\n")
	sep := ",\n" + inner
	if sameLine {
		sep = ", "
	}
	// A trailing comma after the last member: keep that style.
	probe := &jparser{s: src, i: last.end}
	if err := probe.skip(); err == nil && probe.i < len(src) && src[probe.i] == ',' {
		if sameLine {
			return src[:probe.i+1] + " " + text + "," + src[probe.i+1:]
		}
		return src[:probe.i+1] + "\n" + inner + text + "," + src[probe.i+1:]
	}
	return src[:last.end] + sep + text + src[last.end:]
}

// removeJSONC deletes container[name]. It reports whether it was present.
// Comments next to the member stay; only its own line, its comma and (when
// it was last) the comma of the member before it go.
func removeJSONC(src, container, name string) (string, bool, error) {
	root, err := parseJSONC(src)
	if err != nil {
		return "", false, err
	}
	_, cm := root.find(container)
	if cm == nil {
		return src, false, nil
	}
	if cm.val.kind != 'o' {
		return "", false, fmt.Errorf("%q is not an object", container)
	}
	if err := uniqueKey(cm.val, name); err != nil {
		return "", false, err
	}
	idx, em := cm.val.find(name)
	if em == nil {
		return src, false, nil
	}
	start, end := em.start, trailEnd(src, em.end)
	hadComma := end != em.end
	// When the member owns its line, take the whole line.
	ls := strings.LastIndexByte(src[:start], '\n') + 1
	if strings.TrimSpace(src[ls:start]) == "" {
		le := end
		for le < len(src) && (src[le] == ' ' || src[le] == '\t' || src[le] == '\r') {
			le++
		}
		if le < len(src) && src[le] == '\n' {
			start, end = ls, le+1
		}
	} else {
		for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
			end++
		}
	}
	out := src[:start] + src[end:]
	if !hadComma && idx > 0 {
		// It was the last member: the member before it must lose its comma.
		prev := cm.val.members[idx-1]
		p := &jparser{s: src, i: prev.end}
		if p.skip() == nil && p.i < len(src) && src[p.i] == ',' && p.i < start {
			out = src[:p.i] + src[p.i+1:start] + src[end:]
		}
	}
	return out, true, nil
}

// trailEnd is the end of a member including a comma that follows it.
func trailEnd(src string, end int) int {
	p := &jparser{s: src, i: end}
	if p.skip() == nil && p.i < len(src) && src[p.i] == ',' {
		return p.i + 1
	}
	return end
}

// jsonEntry returns the raw text of container[name], if present.
func jsonEntry(src, container, name string) (string, bool, error) {
	root, err := parseJSONC(src)
	if err != nil {
		return "", false, err
	}
	_, cm := root.find(container)
	if cm == nil {
		return "", false, nil
	}
	if cm.val.kind != 'o' {
		return "", false, fmt.Errorf("%q is not an object", container)
	}
	if err := uniqueKey(cm.val, name); err != nil {
		return "", false, err
	}
	_, em := cm.val.find(name)
	if em == nil {
		return "", false, nil
	}
	return src[em.val.start:em.val.end], true, nil
}
