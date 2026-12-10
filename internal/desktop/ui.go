package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Rect is a box in screenshot pixels: (0, 0) is the top-left pixel of a
// `term shot` image.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Point is a screenshot pixel.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Element is one UI Automation element, positioned in screenshot pixels.
type Element struct {
	// Ref names this element in its snapshot ("<snapshot>.<index>"), so a
	// click can act on exactly it.
	Ref          string `json:"ref"`
	Role         string `json:"role"`
	Name         string `json:"name,omitempty"`
	AutomationID string `json:"automationId,omitempty"`
	Class        string `json:"class,omitempty"`
	Value        string `json:"value,omitempty"`
	Enabled      bool   `json:"enabled"`
	Focused      bool   `json:"focused,omitempty"`
	Offscreen    bool   `json:"offscreen,omitempty"`
	Selected     bool   `json:"selected,omitempty"`
	// Toggle is "on", "off" or "indeterminate" for checkboxes and toggles.
	Toggle string `json:"toggle,omitempty"`
	// Actions are the UI Automation patterns a click can use: invoke,
	// toggle, select, expand; value means the element holds editable text.
	Actions []string `json:"actions,omitempty"`
	PID     int      `json:"pid,omitempty"`
	Bounds  *Rect    `json:"bounds,omitempty"`
	// Center is where a mouse click lands: the element's clickable point,
	// else the middle of its visible part. Absent when it is off screen.
	Center *Point `json:"center,omitempty"`
	// Path is the names of the element's ancestors (find results only).
	Path     string     `json:"path,omitempty"`
	Children []*Element `json:"children,omitempty"`

	depth  int
	parent int
}

// Tree is one UI Automation snapshot.
type Tree struct {
	Snapshot int64 `json:"snapshot"`
	// Foreground is the title of the foreground window.
	Foreground string `json:"foreground"`
	// Truncated is true when the walk hit its node or time limit.
	Truncated bool `json:"truncated"`
	// Ms is the guest-side walk time.
	Ms    int64    `json:"ms"`
	Count int      `json:"count"`
	Root  *Element `json:"root"`

	elements []*Element
}

// wireNode is one element as the desktop agent sends it (short keys; see
// BoxUi.Node in guest/desktop-agent.ps1).
type wireNode struct {
	Parent    int       `json:"p"`
	Depth     int       `json:"d"`
	Role      string    `json:"r"`
	Name      string    `json:"n"`
	ID        string    `json:"a"`
	Class     string    `json:"c"`
	Value     string    `json:"v"`
	Bounds    []float64 `json:"b"`
	Clickable []float64 `json:"k"`
	Enabled   *bool     `json:"e"`
	Focused   bool      `json:"f"`
	Offscreen bool      `json:"o"`
	Selected  bool      `json:"s"`
	Toggle    string    `json:"t"`
	PID       int       `json:"pid"`
	Actions   []string  `json:"x"`
}

type wireSnapshot struct {
	Snapshot   int64      `json:"snapshot"`
	Screen     [2]int     `json:"screen"`
	Foreground string     `json:"foreground"`
	Truncated  bool       `json:"truncated"`
	Ms         int64      `json:"ms"`
	Nodes      []wireNode `json:"nodes"`
}

// screenMap scales guest screen coordinates to screenshot pixels. The
// guest reports its screen size in the same space as its bounds (physical
// pixels when DPI-aware, logical otherwise), so one scale fits both.
type screenMap struct {
	scaleX, scaleY float64
	width, height  int
}

func newScreenMap(guest [2]int, width, height int) screenMap {
	m := screenMap{scaleX: 1, scaleY: 1, width: width, height: height}
	if guest[0] > 0 && guest[1] > 0 {
		m.scaleX = float64(width) / float64(guest[0])
		m.scaleY = float64(height) / float64(guest[1])
	}
	return m
}

// point maps a guest point; ok is false outside the screenshot.
func (m screenMap) point(x, y float64) (Point, bool) {
	p := Point{int(math.Floor(x * m.scaleX)), int(math.Floor(y * m.scaleY))}
	return p, p.X >= 0 && p.Y >= 0 && p.X < m.width && p.Y < m.height
}

// rect maps guest bounds [x, y, w, h], keeping parts outside the screen.
func (m screenMap) rect(b []float64) *Rect {
	if len(b) != 4 {
		return nil
	}
	x0, y0 := math.Floor(b[0]*m.scaleX), math.Floor(b[1]*m.scaleY)
	x1, y1 := math.Ceil((b[0]+b[2])*m.scaleX), math.Ceil((b[1]+b[3])*m.scaleY)
	return &Rect{int(x0), int(y0), int(x1 - x0), int(y1 - y0)}
}

// visibleCenter is the middle of the part of r on screen; ok is false when
// none of it is.
func (m screenMap) visibleCenter(r *Rect) (Point, bool) {
	if r == nil {
		return Point{}, false
	}
	x0, y0 := max(r.X, 0), max(r.Y, 0)
	x1, y1 := min(r.X+r.Width, m.width), min(r.Y+r.Height, m.height)
	if x1 <= x0 || y1 <= y0 {
		return Point{}, false
	}
	return Point{(x0 + x1 - 1) / 2, (y0 + y1 - 1) / 2}, true
}

// clickPoint is where a click on the element lands: its clickable point
// when on screen, else the middle of its visible part.
func (m screenMap) clickPoint(n wireNode, bounds *Rect) *Point {
	if len(n.Clickable) == 2 {
		if p, ok := m.point(n.Clickable[0], n.Clickable[1]); ok {
			return &p
		}
	}
	if p, ok := m.visibleCenter(bounds); ok {
		return &p
	}
	return nil
}

// parseTree turns the agent's flat snapshot into a tree in screenshot
// pixels of width x height. Pure.
func parseTree(raw []byte, width, height int) (*Tree, error) {
	var wire wireSnapshot
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, fmt.Errorf("unreadable UI snapshot: %w", err)
	}
	m := newScreenMap(wire.Screen, width, height)
	tree := &Tree{Snapshot: wire.Snapshot, Foreground: wire.Foreground, Truncated: wire.Truncated, Ms: wire.Ms, Count: len(wire.Nodes)}
	for i, n := range wire.Nodes {
		e := elementFrom(n, m)
		e.Ref = fmt.Sprintf("%d.%d", wire.Snapshot, i)
		tree.elements = append(tree.elements, e)
		if n.Parent < 0 || n.Parent >= i {
			// A root, or a parent that is not an earlier node: never keep
			// the bad index, path would follow it round in circles.
			e.parent = -1
			tree.Root = cmpOr(tree.Root, e)
			continue
		}
		parent := tree.elements[n.Parent]
		parent.Children = append(parent.Children, e)
	}
	return tree, nil
}

func cmpOr(current, next *Element) *Element {
	if current != nil {
		return current
	}
	return next
}

func elementFrom(n wireNode, m screenMap) *Element {
	bounds := m.rect(n.Bounds)
	return &Element{
		Role: n.Role, Name: n.Name, AutomationID: n.ID, Class: n.Class, Value: n.Value,
		Enabled: n.Enabled == nil || *n.Enabled, Focused: n.Focused, Offscreen: n.Offscreen,
		Selected: n.Selected, Toggle: n.Toggle, Actions: n.Actions, PID: n.PID,
		Bounds: bounds, Center: m.clickPoint(n, bounds),
		depth: n.Depth, parent: n.Parent,
	}
}

// ParseRef reads "<snapshot>.<index>".
func ParseRef(ref string) (snapshot int64, index int, err error) {
	left, right, ok := strings.Cut(ref, ".")
	snapshot, errS := strconv.ParseInt(left, 10, 64)
	index, errI := strconv.Atoi(right)
	if !ok || errS != nil || errI != nil || snapshot < 1 || index < 0 {
		return 0, 0, fmt.Errorf("ref %q must look like 12.34 (the ref of a tree or find result)", ref)
	}
	return snapshot, index, nil
}

// Query selects elements. Every set field must match; text fields compare
// case-insensitively, as substrings unless Exact.
type Query struct {
	// Text matches the name or the automation id.
	Text  string
	Name  string
	Role  string
	ID    string
	Exact bool
}

// Empty is true when the query selects nothing in particular.
func (q Query) Empty() bool {
	return q.Text == "" && q.Name == "" && q.Role == "" && q.ID == ""
}

// String is the query as an agent would read it in a message.
func (q Query) String() string {
	var parts []string
	for _, field := range [][2]string{{"", q.Text}, {"name=", q.Name}, {"role=", q.Role}, {"id=", q.ID}} {
		if field[1] != "" {
			parts = append(parts, field[0]+strconv.Quote(field[1]))
		}
	}
	return strings.Join(parts, " ")
}

func (q Query) textMatch(have, want string) bool {
	if want == "" {
		return true
	}
	if q.Exact {
		return strings.EqualFold(have, want)
	}
	return strings.Contains(strings.ToLower(have), strings.ToLower(want))
}

// Matches reports whether e satisfies every set field of q.
func (q Query) Matches(e *Element) bool {
	if q.Role != "" && !strings.EqualFold(e.Role, q.Role) {
		return false
	}
	if !q.textMatch(e.Name, q.Name) || !q.textMatch(e.AutomationID, q.ID) {
		return false
	}
	return q.Text == "" || q.textMatch(e.Name, q.Text) || q.textMatch(e.AutomationID, q.Text)
}

// rank orders matches: exact text before partial, then enabled, then on
// screen; ties keep tree order.
func (q Query) rank(e *Element) int {
	score := 0
	if !q.exactSelected(e) {
		score += 4
	}
	if !e.Enabled {
		score += 2
	}
	if e.Center == nil {
		score++
	}
	return score
}

// exactSelected is true when the field the caller selected equals the
// wanted text exactly: the name for --name, the id for --id, either for the
// positional text.
func (q Query) exactSelected(e *Element) bool {
	switch {
	case q.Name != "":
		return strings.EqualFold(e.Name, q.Name)
	case q.ID != "":
		return strings.EqualFold(e.AutomationID, q.ID)
	case q.Text != "":
		return strings.EqualFold(e.Name, q.Text) || strings.EqualFold(e.AutomationID, q.Text)
	}
	return true
}

func cmpString(first, second string) string {
	if first != "" {
		return first
	}
	return second
}

// Find returns the elements of t matching q, best first, each with its
// ancestor path and without children.
func Find(t *Tree, q Query) []*Element {
	var found []*Element
	for _, e := range t.elements {
		if !q.Matches(e) {
			continue
		}
		match := *e
		match.Children = nil
		match.Path = t.path(e)
		found = append(found, &match)
	}
	slices.SortStableFunc(found, func(a, b *Element) int { return q.rank(a) - q.rank(b) })
	return found
}

// path names e's ancestors, root first: their names, or their roles when
// they have none.
func (t *Tree) path(e *Element) string {
	var names []string
	for i := e.parent; i >= 0 && i < len(t.elements); i = t.elements[i].parent {
		ancestor := t.elements[i]
		names = append(names, cmpString(ancestor.Name, ancestor.Role))
	}
	slices.Reverse(names)
	return strings.Join(names, " > ")
}

// Describe is one human line for an element.
func (e *Element) Describe() string {
	var b strings.Builder
	b.WriteString(e.Role)
	if e.Name != "" {
		b.WriteString(" " + strconv.Quote(e.Name))
	}
	if e.AutomationID != "" {
		b.WriteString(" id=" + strconv.Quote(e.AutomationID))
	}
	if e.Value != "" {
		b.WriteString(" value=" + strconv.Quote(truncate(e.Value, 60)))
	}
	for _, flag := range e.flags() {
		b.WriteString(" " + flag)
	}
	if e.Center != nil {
		fmt.Fprintf(&b, " @%d,%d", e.Center.X, e.Center.Y)
	}
	b.WriteString(" ref=" + e.Ref)
	return b.String()
}

func (e *Element) flags() []string {
	var flags []string
	if !e.Enabled {
		flags = append(flags, "disabled")
	}
	if e.Focused {
		flags = append(flags, "focused")
	}
	if e.Selected {
		flags = append(flags, "selected")
	}
	if e.Toggle != "" {
		flags = append(flags, "toggle="+e.Toggle)
	}
	if e.Offscreen {
		flags = append(flags, "offscreen")
	}
	if len(e.Actions) > 0 {
		flags = append(flags, "["+strings.Join(e.Actions, ",")+"]")
	}
	return flags
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// Lines renders the tree indented, one element per line.
func (t *Tree) Lines() []string {
	var lines []string
	var walk func(e *Element, depth int)
	walk = func(e *Element, depth int) {
		lines = append(lines, strings.Repeat("  ", depth)+e.Describe())
		for _, child := range e.Children {
			walk(child, depth+1)
		}
	}
	if t.Root != nil {
		walk(t.Root, 0)
	}
	return lines
}
