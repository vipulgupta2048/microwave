package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// Scope is where a UI walk starts and how far it goes.
type Scope struct {
	// Window picks the first top-level window whose title contains it
	// (case-insensitive). It wins over Desktop.
	Window string
	// Desktop walks every top-level window; the default is the foreground
	// window only.
	Desktop bool
	// Depth is how many levels below the start to walk (0: the start only).
	Depth int
	// Max caps the elements returned.
	Max int
	// All keeps offscreen elements, which are skipped (with their
	// subtrees) by default.
	All bool
}

// Walk limits: the guest stops early (Truncated) past MaxNodes elements
// or walkBudget.
const (
	MaxNodes   = 20000
	MaxDepth   = 64
	walkBudget = 15 * time.Second
)

// CheckScope rejects depths and caps outside their ranges.
func CheckScope(s Scope) error {
	if s.Depth < 0 || s.Depth > MaxDepth {
		return fmt.Errorf("depth %d must be 0-%d", s.Depth, MaxDepth)
	}
	if s.Max < 1 || s.Max > MaxNodes {
		return fmt.Errorf("max %d must be 1-%d", s.Max, MaxNodes)
	}
	return nil
}

// Snapshot walks the UI Automation tree of the guest desktop.
func Snapshot(ctx context.Context, s Scope) (*Tree, error) {
	if err := CheckScope(s); err != nil {
		return nil, err
	}
	scope := "foreground"
	if s.Desktop {
		scope = "desktop"
	}
	budget := config.Scaled(walkBudget)
	raw, err := call(ctx, map[string]any{
		"op": "tree", "scope": scope, "window": s.Window, "depth": s.Depth, "max": s.Max,
		"all": s.All, "budgetMs": budget.Milliseconds(),
	}, agentLimit(budget))
	if err != nil {
		return nil, err
	}
	return parseTree(raw, Screen.Width, Screen.Height)
}

// ClickOpts says how Click acts.
type ClickOpts struct {
	// Mouse always clicks with the real mouse, never a UI Automation pattern.
	Mouse bool
	// Button and Double are for mouse clicks; anything but a single left
	// click implies Mouse.
	Button string
	Double bool
}

// ClickResult says how a click was done.
type ClickResult struct {
	// Method is invoke, toggle, select, expand or collapse (a UI
	// Automation pattern) or mouse.
	Method string `json:"method"`
	// Point is where the mouse clicked, in screenshot pixels.
	Point *Point `json:"point,omitempty"`
	// Returned is false when the pattern call had not returned after a few
	// seconds (an app opening a modal dialog does that); the action was sent.
	Returned *bool `json:"returned,omitempty"`
}

type actReply struct {
	Method   string    `json:"method"`
	Point    []float64 `json:"point"`
	Returned *bool     `json:"returned"`
	Screen   [2]int    `json:"screen"`
}

// patternWait is how long a pattern call may run before Click reports it
// as sent but not returned.
const patternWait = 5 * time.Second

// ClickElement clicks the element ref ("<snapshot>.<index>" from
// Snapshot): with its UI Automation pattern when it has one (works even
// when the element is covered), else with the real mouse at its clickable
// point.
func ClickElement(ctx context.Context, ref string, o ClickOpts) (ClickResult, error) {
	snapshot, index, err := ParseRef(ref)
	if err != nil {
		return ClickResult{}, err
	}
	button := cmpString(o.Button, "left")
	if err := CheckButton(button); err != nil {
		return ClickResult{}, err
	}
	action := "click"
	if o.Mouse || o.Double || button != "left" {
		action = "point"
	}
	raw, err := call(ctx, map[string]any{
		"op": "act", "snapshot": snapshot, "index": index, "action": action, "waitMs": patternWait.Milliseconds(),
	}, agentLimit(patternWait))
	if err != nil {
		return ClickResult{}, err
	}
	var reply actReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ClickResult{}, fmt.Errorf("unreadable click reply: %w", err)
	}
	if reply.Method != "point" {
		return ClickResult{Method: reply.Method, Returned: reply.Returned}, nil
	}
	point, err := replyPoint(reply)
	if err != nil {
		return ClickResult{}, err
	}
	if err := Click(ctx, point.X, point.Y, button, o.Double); err != nil {
		return ClickResult{}, err
	}
	return ClickResult{Method: "mouse", Point: &point}, nil
}

// replyPoint maps an act reply's point to screenshot pixels. Pure.
func replyPoint(reply actReply) (Point, error) {
	if len(reply.Point) != 2 {
		return Point{}, errors.New("the desktop agent sent no point to click")
	}
	point, ok := newScreenMap(reply.Screen, Screen.Width, Screen.Height).point(reply.Point[0], reply.Point[1])
	if !ok {
		return Point{}, fmt.Errorf("the element is off screen (at %.0f,%.0f); scroll it into view or bring its window forward", reply.Point[0], reply.Point[1])
	}
	return point, nil
}

// Focus gives the element ref keyboard focus.
func Focus(ctx context.Context, ref string) error {
	snapshot, index, err := ParseRef(ref)
	if err != nil {
		return err
	}
	_, err = call(ctx, map[string]any{
		"op": "act", "snapshot": snapshot, "index": index, "action": "focus", "waitMs": patternWait.Milliseconds(),
	}, agentLimit(patternWait))
	return err
}

// ocrScale is how much the agent enlarges the screenshot before OCR: small
// UI text is read far more reliably at 2x.
const ocrScale = 2

// OCR reads the text on the guest screen with Windows' own OCR engine
// (Windows.Media.Ocr). It reads the same QMP screendump `term shot` takes,
// so boxes are exactly screenshot pixels, and it reads whatever the screen
// shows, including a secure desktop (UAC) that UI Automation cannot reach.
func OCR(ctx context.Context) (OCRResult, error) {
	dir, err := os.MkdirTemp("", "ocr-")
	if err != nil {
		return OCRResult{}, err
	}
	defer os.RemoveAll(dir)
	id, err := requestID()
	if err != nil {
		return OCRResult{}, err
	}
	local := filepath.Join(dir, id+".png")
	if err := Screenshot(ctx, local); err != nil {
		return OCRResult{}, err
	}
	if err := sshx.CopyTo(ctx, []string{local}, agentDir, config.Scaled(30*time.Second)); err != nil {
		return OCRResult{}, fmt.Errorf("send screenshot for OCR: %w", err)
	}
	raw, err := call(ctx, map[string]any{"op": "ocr", "path": agentDir + `\` + id + ".png", "scale": ocrScale},
		agentLimit(config.Scaled(20*time.Second)))
	if err != nil {
		return OCRResult{}, err
	}
	return parseOCR(raw, Screen.Width, Screen.Height)
}

// pollGap is the pause between checks of Wait.
const pollGap = 300 * time.Millisecond

// Wait checks until check reports done or timeout passes; it returns
// whether it was done and the time spent. A failing check ends the wait.
func Wait(ctx context.Context, timeout time.Duration, check func(ctx context.Context) (bool, error)) (bool, time.Duration, error) {
	start := time.Now()
	for {
		left := max(timeout-time.Since(start), time.Millisecond)
		inner, cancel := context.WithTimeout(ctx, left)
		done, err := check(inner)
		expired := inner.Err() != nil && ctx.Err() == nil
		cancel()
		if expired {
			return false, time.Since(start), nil
		}
		if err != nil || done {
			return done, time.Since(start), err
		}
		if time.Since(start)+pollGap > timeout {
			return false, time.Since(start), nil
		}
		if err := sleepCtx(ctx, pollGap); err != nil {
			return false, time.Since(start), err
		}
	}
}

// Search finds elements with UI Automation, or on-screen text with OCR.
type Search struct {
	Query Query
	Scope Scope
	// OCR matches Query.Text against the text on screen instead.
	OCR bool
}

// Check rejects a search that selects nothing or mixes OCR with element
// fields.
func (s Search) Check() error {
	if s.Query.Empty() {
		return errors.New("say what to look for: a name or automation id, or name, role, id")
	}
	if s.OCR && s.Scope.Window != "" {
		return errors.New("OCR reads the whole screen and cannot be limited to a window: drop the window, or use a UI Automation search")
	}
	if s.OCR && (s.Query.Text == "" || s.Query.Role != "" || s.Query.Name != "" || s.Query.ID != "") {
		return errors.New("OCR matches on-screen text only: give the text, without role, name or id")
	}
	return CheckScope(s.Scope)
}

// Found is the outcome of one search.
type Found struct {
	// Count is every match; Matches holds the best of them.
	Count int `json:"count"`
	// Matches is []*Element (UI Automation) or []OCRMatch (OCR).
	Matches any `json:"matches"`
	// Source is "uia" or "ocr".
	Source string `json:"source"`
	// Truncated is true when the UI walk stopped early (node or time limit),
	// so no match does not mean there is none.
	Truncated bool `json:"truncated,omitempty"`
}

// Run searches once and keeps the best limit matches.
func (s Search) Run(ctx context.Context, limit int) (Found, error) {
	if s.OCR {
		result, err := OCR(ctx)
		if err != nil {
			return Found{}, err
		}
		hits := FindText(result, s.Query.Text, s.Query.Exact)
		return Found{Count: len(hits), Matches: append([]OCRMatch{}, hits[:min(limit, len(hits))]...), Source: "ocr"}, nil
	}
	tree, err := Snapshot(ctx, s.Scope)
	if err != nil {
		return Found{}, err
	}
	hits := Find(tree, s.Query)
	return Found{Count: len(hits), Matches: append([]*Element{}, hits[:min(limit, len(hits))]...), Source: "uia", Truncated: tree.Truncated}, nil
}

// Clicked is the outcome of Search.Click.
type Clicked struct {
	ClickResult
	// Target is the element (or OCR match) that was clicked.
	Target any `json:"target"`
	// Matches is how many matched; the click took match Index.
	Matches int `json:"matches"`
	// Label names the target for a human.
	Label string `json:"-"`
}

// Click searches and clicks match index (0 is the best). OCR matches are
// clicked with the real mouse at the middle of the matched words.
func (s Search) Click(ctx context.Context, index int, o ClickOpts) (Clicked, error) {
	if index < 0 || index >= MaxNodes {
		return Clicked{}, fmt.Errorf("index %d must be 0-%d", index, MaxNodes-1)
	}
	found, err := s.Run(ctx, index+1)
	if err != nil {
		return Clicked{}, err
	}
	if found.Count <= index {
		return Clicked{}, fmt.Errorf("%d match %s, so there is no match %d; look with find or tree", found.Count, s.Query, index)
	}
	if hits, ok := found.Matches.([]OCRMatch); ok {
		hit := hits[index]
		err := Click(ctx, hit.Center.X, hit.Center.Y, cmpString(o.Button, "left"), o.Double)
		return Clicked{ClickResult{Method: "mouse", Point: &hit.Center}, hit, found.Count, strconv.Quote(hit.Text)}, err
	}
	element := found.Matches.([]*Element)[index]
	result, err := ClickElement(ctx, element.Ref, o)
	return Clicked{result, element, found.Count, element.Describe()}, err
}

// Waited is the outcome of Search.Wait.
type Waited struct {
	Found
	// Met is true when the element appeared (or, with Gone, disappeared).
	Met  bool  `json:"met"`
	Gone bool  `json:"gone"`
	Ms   int64 `json:"ms"`
}

// Wait searches until something matches (or, with gone, nothing does) or
// timeout passes.
func (s Search) Wait(ctx context.Context, timeout time.Duration, gone bool) (Waited, error) {
	var out Waited
	met, spent, err := Wait(ctx, timeout, func(ctx context.Context) (bool, error) {
		found, err := s.Run(ctx, findLimit)
		if isNoWindow(err) {
			// The named window is not there (yet, or any more): nothing matches.
			found, err = Found{Matches: []*Element{}, Source: "uia"}, nil
		}
		out.Found = found
		return waitMet(found, gone), err
	})
	out.Met, out.Gone, out.Ms = met, gone, spent.Milliseconds()
	return out, err
}

// findLimit is how many matches a wait reports.
const findLimit = 10

// noWindowPrefix starts the agent's error when no top-level window has the
// requested title.
const noWindowPrefix = "no window titled like"

// isNoWindow reports whether err is the agent saying the window is missing.
func isNoWindow(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), noWindowPrefix)
}

// waitMet says whether a search satisfies a wait. Something is gone only
// when a complete walk found no match: one that stopped early (node or time
// limit) may simply not have reached it.
func waitMet(found Found, gone bool) bool {
	if gone {
		return found.Count == 0 && !found.Truncated
	}
	return found.Count > 0
}
