package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vipulgupta2048/microwave/internal/desktop"
	"github.com/vipulgupta2048/microwave/internal/lock"
	"github.com/vipulgupta2048/microwave/internal/ops"
)

// Defaults for UI walks, as in the CLI: a tree of the foreground window
// stays small; a search walks the whole desktop, deep.
const (
	treeDepth   = 8
	treeMax     = 400
	searchDepth = 40
	searchMax   = 5000
	findLimit   = 10
	defaultWait = 30
	maxWait     = 600
)

type scopeInput struct {
	Window string `json:"window,omitempty" jsonschema:"only the top-level window whose title contains this (case-insensitive)"`
	Depth  *int   `json:"depth,omitempty" jsonschema:"levels to walk below the start (default 8 for a tree, 40 for a search)"`
	Max    int    `json:"max,omitempty" jsonschema:"most elements to walk (default 400 for a tree, 5000 for a search)"`
	All    bool   `json:"all,omitempty" jsonschema:"keep offscreen elements, skipped by default"`
}

func (in scopeInput) scope(depth, max int) desktop.Scope {
	walkDepth := depth
	if in.Depth != nil {
		walkDepth = *in.Depth // 0 is a real depth: the start element only
	}
	return desktop.Scope{Window: in.Window, Depth: walkDepth, Max: orInt(in.Max, max), All: in.All}
}

func orInt(value, fallback int) int {
	if value == 0 {
		return fallback
	}
	return value
}

type uiTreeInput struct {
	scopeInput
	Desktop bool `json:"desktop,omitempty" jsonschema:"walk every top-level window instead of the foreground one (depth 1 lists the windows)"`
}

type uiTreeOutput struct {
	Snapshot   int64  `json:"snapshot"`
	Foreground string `json:"foreground" jsonschema:"title of the foreground window"`
	Truncated  bool   `json:"truncated" jsonschema:"the walk hit max or its time limit: narrow it with window or depth"`
	Ms         int64  `json:"ms"`
	Count      int    `json:"count"`
	Root       any    `json:"root" jsonschema:"the start element; each has ref, role, name, automationId, value, enabled, focused, actions, bounds and center (screenshot pixels) and children"`
}

type searchInput struct {
	scopeInput
	Text         string `json:"text,omitempty" jsonschema:"matches the name or the automation id (with ocr: the on-screen text)"`
	Name         string `json:"name,omitempty" jsonschema:"name contains this"`
	Role         string `json:"role,omitempty" jsonschema:"control type, e.g. button, edit, listitem, menuitem, window, checkbox, hyperlink"`
	AutomationID string `json:"automationId,omitempty" jsonschema:"automation id contains this"`
	Exact        bool   `json:"exact,omitempty" jsonschema:"text fields must match whole (still case-insensitive)"`
	Foreground   bool   `json:"foreground,omitempty" jsonschema:"search only the foreground window (default: the whole desktop)"`
	OCR          bool   `json:"ocr,omitempty" jsonschema:"match on-screen text with Windows OCR instead of UI Automation: for apps with no accessibility tree and for UAC prompts"`
}

func (in searchInput) search() (desktop.Search, error) {
	s := desktop.Search{
		Query: desktop.Query{Text: in.Text, Name: in.Name, Role: in.Role, ID: in.AutomationID, Exact: in.Exact},
		Scope: in.scope(searchDepth, searchMax),
		OCR:   in.OCR,
	}
	s.Scope.Desktop = !in.Foreground
	return s, s.Check()
}

type findInput struct {
	searchInput
	Limit int `json:"limit,omitempty" jsonschema:"most matches to return (default 10)"`
}

type uiClickInput struct {
	searchInput
	Index  int    `json:"index,omitempty" jsonschema:"which match to click, 0 (default) is the best"`
	Ref    string `json:"ref,omitempty" jsonschema:"click this element of an earlier windows_ui_tree or windows_ui_find (like 12.34) instead of searching"`
	Mouse  bool   `json:"mouse,omitempty" jsonschema:"always click with the real mouse instead of a UI Automation pattern"`
	Button string `json:"button,omitempty" jsonschema:"left (default), right or middle; anything but left uses the real mouse"`
	Double bool   `json:"double,omitempty" jsonschema:"double-click with the real mouse"`
}

type uiWaitInput struct {
	searchInput
	TimeoutSeconds int  `json:"timeoutSeconds,omitempty" jsonschema:"give up after this many seconds (default 30, max 600)"`
	Gone           bool `json:"gone,omitempty" jsonschema:"wait until nothing matches instead"`
}

type clipboardSetInput struct {
	Text string `json:"text" jsonschema:"text to put on the Windows clipboard"`
}

func registerUI(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{Name: "windows_ui_tree",
		Description: "Read the Windows UI as structured elements (UI Automation): the foreground window by default, or a window by title, or the whole desktop. " +
			"Every element has a role, name, automation id, value, state, the actions a click can use, and bounds and center in windows_screenshot pixels (click them directly). Pass an element's ref to windows_ui_click."},
		uiTree)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_ui_find",
		Description: "Find UI elements by name, role or automation id (case-insensitive substrings; exact for whole matches), best first, each with its ancestor path. " +
			"With ocr, finds on-screen text instead (Windows OCR), for apps with no accessibility tree and for UAC prompts."},
		uiFind)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_ui_click",
		Description: "Click a UI element by name, role or automation id, or by ref from windows_ui_tree / windows_ui_find. Uses the element's UI Automation pattern (invoke, toggle, select, expand) when it has one, " +
			"else the real mouse at its center; with ocr, clicks the matched on-screen text with the mouse. Returns how it clicked and what."},
		uiClick)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_ui_wait",
		Description: "Wait until a UI element (or with ocr, on-screen text) appears, or with gone, disappears. met is false on timeout; that is a result, not an error."},
		uiWait)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_ocr",
		Description: "Read the text on the Windows screen with Windows' own OCR: lines and words with bounds and centers in windows_screenshot pixels. Works on any app and on UAC prompts."},
		ocrTool)
	sdk.AddTool(s, &sdk.Tool{Name: "windows_clipboard_set",
		Description: "Put text on the Windows desktop clipboard (then paste it with windows_key ctrl+v)."},
		clipboardSet)
}

func uiTree(ctx context.Context, _ *sdk.CallToolRequest, in uiTreeInput) (*sdk.CallToolResult, uiTreeOutput, error) {
	scope := in.scope(treeDepth, treeMax)
	scope.Desktop = in.Desktop
	if err := desktop.CheckScope(scope); err != nil {
		return nil, uiTreeOutput{}, err
	}
	var tree *desktop.Tree
	err := desktopCall(ctx, "ui_tree", lock.ModeText, func(ctx context.Context) error {
		var walkErr error
		tree, walkErr = desktop.Snapshot(ctx, scope)
		return walkErr
	})
	if err != nil {
		return nil, uiTreeOutput{}, err
	}
	return nil, uiTreeOutput{tree.Snapshot, tree.Foreground, tree.Truncated, tree.Ms, tree.Count, tree.Root}, nil
}

func uiFind(ctx context.Context, _ *sdk.CallToolRequest, in findInput) (*sdk.CallToolResult, desktop.Found, error) {
	search, err := in.search()
	if err != nil {
		return nil, desktop.Found{}, err
	}
	limit := orInt(in.Limit, findLimit)
	if limit < 1 {
		return nil, desktop.Found{}, errors.New("limit must be 1 or more")
	}
	var found desktop.Found
	err = desktopCall(ctx, "ui_find", lock.ModeText, func(ctx context.Context) error {
		var findErr error
		found, findErr = search.Run(ctx, limit)
		return findErr
	})
	return nil, found, err
}

func uiClick(ctx context.Context, _ *sdk.CallToolRequest, in uiClickInput) (*sdk.CallToolResult, desktop.Clicked, error) {
	button := orDefault(in.Button, "left")
	if err := desktop.CheckButton(button); err != nil {
		return nil, desktop.Clicked{}, err
	}
	opts := desktop.ClickOpts{Mouse: in.Mouse, Button: button, Double: in.Double}
	if in.Ref != "" {
		return clickRef(ctx, in.Ref, opts)
	}
	search, err := in.search()
	if err != nil {
		return nil, desktop.Clicked{}, err
	}
	var clicked desktop.Clicked
	err = desktopCall(ctx, "ui_click", lock.ModeDesktop, func(ctx context.Context) error {
		var clickErr error
		clicked, clickErr = search.Click(ctx, in.Index, opts)
		return clickErr
	})
	return nil, clicked, err
}

func clickRef(ctx context.Context, ref string, opts desktop.ClickOpts) (*sdk.CallToolResult, desktop.Clicked, error) {
	if _, _, err := desktop.ParseRef(ref); err != nil {
		return nil, desktop.Clicked{}, err
	}
	var result desktop.ClickResult
	err := desktopCall(ctx, "ui_click", lock.ModeDesktop, func(ctx context.Context) error {
		var clickErr error
		result, clickErr = desktop.ClickElement(ctx, ref, opts)
		return clickErr
	})
	return nil, desktop.Clicked{ClickResult: result, Target: ref}, err
}

func uiWait(ctx context.Context, _ *sdk.CallToolRequest, in uiWaitInput) (*sdk.CallToolResult, desktop.Waited, error) {
	search, err := in.search()
	if err != nil {
		return nil, desktop.Waited{}, err
	}
	seconds := orInt(in.TimeoutSeconds, defaultWait)
	if seconds < 1 || seconds > maxWait {
		return nil, desktop.Waited{}, fmt.Errorf("timeoutSeconds must be 1-%d", maxWait)
	}
	timeout := time.Duration(seconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout+upLimit)
	defer cancel()
	var waited desktop.Waited
	err = ops.WithVM(ctx, leaseFor("ui_wait", lock.ModeText), func(ctx context.Context) error {
		if err := desktop.EnsureAgent(ctx); err != nil {
			return err
		}
		var waitErr error
		waited, waitErr = search.Wait(ctx, timeout, in.Gone)
		return waitErr
	})
	return nil, waited, err
}

func ocrTool(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, desktop.OCRResult, error) {
	var result desktop.OCRResult
	err := desktopCall(ctx, "ocr", lock.ModeText, func(ctx context.Context) error {
		var ocrErr error
		result, ocrErr = desktop.OCR(ctx)
		return ocrErr
	})
	return nil, result, err
}

func clipboardSet(ctx context.Context, _ *sdk.CallToolRequest, in clipboardSetInput) (*sdk.CallToolResult, doneOutput, error) {
	err := desktopCall(ctx, "clipboard_set", lock.ModeDesktop, func(ctx context.Context) error {
		return desktop.ClipboardSet(ctx, in.Text)
	})
	return nil, doneOutput{err == nil}, err
}
