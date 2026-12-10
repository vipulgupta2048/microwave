package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

// sampleSnapshot is a Start menu shaped like the agent's output, on a guest
// screen of 1600x1200 (twice the screenshot), so every box is halved.
const sampleSnapshot = `{"snapshot":7,"screen":[1600,1200],"foreground":"Start","truncated":false,"ms":120,"nodes":[
{"p":-1,"d":0,"r":"window","n":"Start","c":"Windows.UI.Core.CoreWindow","b":[0,0,1600,1104],"e":true},
{"p":0,"d":1,"r":"group","n":"Pinned","b":[100,200,1400,600],"e":true},
{"p":1,"d":2,"r":"button","n":"Settings","a":"SettingsTile","b":[200,300,160,120],"k":[280,360],"e":true,"x":["invoke"]},
{"p":1,"d":2,"r":"button","n":"Settings backup","b":[400,300,160,120],"e":false,"x":["invoke"]},
{"p":0,"d":1,"r":"edit","n":"Search box","a":"SearchBox","v":"hello \"x\"","b":[100,40,1400,60],"e":true,"f":true,"x":["value"]},
{"p":0,"d":1,"r":"checkbox","n":"Offscreen thing","b":[-500,-500,100,50],"e":true,"o":true,"t":"on"}
]}`

func sampleTree(t *testing.T) *Tree {
	t.Helper()
	tree, err := parseTree([]byte(sampleSnapshot), 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestParseTreeNestsAndScalesToScreenshotPixels(t *testing.T) {
	tree := sampleTree(t)
	if tree.Root == nil || tree.Root.Name != "Start" || tree.Count != 6 || tree.Snapshot != 7 {
		t.Fatalf("root %+v count %d", tree.Root, tree.Count)
	}
	if len(tree.Root.Children) != 3 || len(tree.Root.Children[0].Children) != 2 {
		t.Fatalf("nesting wrong: %d children, %d grandchildren", len(tree.Root.Children), len(tree.Root.Children[0].Children))
	}
	settings := tree.Root.Children[0].Children[0]
	if settings.Ref != "7.2" || settings.AutomationID != "SettingsTile" || !settings.Enabled {
		t.Errorf("settings %+v", settings)
	}
	if *settings.Bounds != (Rect{100, 150, 80, 60}) {
		t.Errorf("bounds %+v, want halved", *settings.Bounds)
	}
	if *settings.Center != (Point{140, 180}) {
		t.Errorf("center %+v, want the clickable point halved", *settings.Center)
	}
	backup := tree.Root.Children[0].Children[1]
	if backup.Enabled || *backup.Center != (Point{239, 179}) {
		t.Errorf("no clickable point: center of the bounds, got %+v enabled=%v", backup.Center, backup.Enabled)
	}
	search := tree.Root.Children[1]
	if search.Value != `hello "x"` || !search.Focused || search.Actions[0] != "value" {
		t.Errorf("search %+v", search)
	}
	offscreen := tree.Root.Children[2]
	if offscreen.Center != nil || !offscreen.Offscreen || offscreen.Toggle != "on" {
		t.Errorf("an element entirely off screen has no click point: %+v", offscreen)
	}
}

func TestParseTreeRejectsGarbage(t *testing.T) {
	if _, err := parseTree([]byte("not json"), 800, 600); err == nil {
		t.Error("garbage must fail")
	}
}

func TestTreeJSONIsNestedAndCompact(t *testing.T) {
	data, err := json.Marshal(sampleTree(t))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"ref":"7.2"`, `"center":{"x":140,"y":180}`, `"children":[`, `"automationId":"SettingsTile"`} {
		if !strings.Contains(text, want) {
			t.Errorf("tree JSON lacks %s: %s", want, text)
		}
	}
	if strings.Contains(text, `"path"`) || strings.Contains(text, `"name":""`) {
		t.Errorf("empty fields must be omitted: %s", text)
	}
}

func TestScreenMap(t *testing.T) {
	same := newScreenMap([2]int{800, 600}, 800, 600)
	if p, ok := same.point(799.9, 599.9); !ok || p != (Point{799, 599}) {
		t.Errorf("edge point %v %v", p, ok)
	}
	if _, ok := same.point(800, 10); ok {
		t.Error("x 800 is outside an 800-wide screenshot")
	}
	if _, ok := same.point(-0.5, 10); ok {
		t.Error("negative x is outside")
	}
	unknown := newScreenMap([2]int{0, 0}, 800, 600)
	if r := unknown.rect([]float64{10.4, 20.6, 30, 40}); *r != (Rect{10, 20, 31, 41}) {
		t.Errorf("unknown guest size maps 1:1 with outward rounding: %+v", *r)
	}
	if same.rect([]float64{1, 2}) != nil {
		t.Error("short bounds give no rect")
	}
	if p, ok := same.visibleCenter(&Rect{-100, -100, 200, 200}); !ok || p != (Point{49, 49}) {
		t.Errorf("a partly visible element is clicked in its visible part: %v %v", p, ok)
	}
	if _, ok := same.visibleCenter(&Rect{900, 0, 10, 10}); ok {
		t.Error("an element right of the screen has no visible center")
	}
}

func TestFindMatchesAndRanks(t *testing.T) {
	tree := sampleTree(t)
	tests := []struct {
		query Query
		want  []string
	}{
		{Query{Text: "settings"}, []string{"7.2", "7.3"}},
		{Query{Text: "settings backup"}, []string{"7.3"}},
		{Query{Text: "Settings", Exact: true}, []string{"7.2"}},
		{Query{Text: "searchbox"}, []string{"7.4"}},
		{Query{Role: "BUTTON"}, []string{"7.2", "7.3"}},
		{Query{Role: "button", Name: "backup"}, []string{"7.3"}},
		{Query{ID: "tile"}, []string{"7.2"}},
		{Query{ID: "tile", Exact: true}, nil},
		{Query{Text: "nothing like it"}, nil},
	}
	for _, tc := range tests {
		var got []string
		for _, e := range Find(tree, tc.query) {
			got = append(got, e.Ref)
		}
		if strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("%s: got %v want %v", tc.query, got, tc.want)
		}
	}
}

func TestFindPrefersExactEnabledVisible(t *testing.T) {
	tree := sampleTree(t)
	// "Settings backup" comes first in a reversed tree, but the exact,
	// enabled "Settings" must still win.
	tree.elements[2], tree.elements[3] = tree.elements[3], tree.elements[2]
	found := Find(tree, Query{Text: "settings"})
	if len(found) != 2 || found[0].Name != "Settings" {
		t.Fatalf("got %v", found)
	}
	if found[0].Path != "Start > Pinned" || found[0].Children != nil {
		t.Errorf("path %q children %v", found[0].Path, found[0].Children)
	}
}

func TestParseRef(t *testing.T) {
	snapshot, index, err := ParseRef("12.34")
	if err != nil || snapshot != 12 || index != 34 {
		t.Errorf("12.34 -> %d %d %v", snapshot, index, err)
	}
	for _, bad := range []string{"", "12", "12.", ".3", "a.b", "0.1", "1.-1", "1.2.3"} {
		if _, _, err := ParseRef(bad); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestQueryEmptyAndString(t *testing.T) {
	if !(Query{Exact: true}).Empty() || (Query{Role: "button"}).Empty() {
		t.Error("Empty is about the fields that select")
	}
	if got := (Query{Text: "OK", Role: "button"}).String(); got != `"OK" role="button"` {
		t.Errorf("String() = %s", got)
	}
}

func TestDescribe(t *testing.T) {
	tree := sampleTree(t)
	got := tree.Root.Children[0].Children[0].Describe()
	if got != `button "Settings" id="SettingsTile" [invoke] @140,180 ref=7.2` {
		t.Errorf("Describe() = %s", got)
	}
	lines := tree.Lines()
	if len(lines) != 6 || !strings.HasPrefix(lines[2], "    button") {
		t.Errorf("Lines() = %q", lines)
	}
}

func TestAgentCurrent(t *testing.T) {
	want := "abc123"
	list := "\"powershell.exe\",\"4242\",\"Console\",\"1\",\"80,000 K\"\r\n\"powershell.exe\",\"77\",\"Services\",\"0\",\"9 K\"\r\n"
	tests := []struct {
		out  string
		want bool
	}{
		{"abc123 4242\r\n" + list, true},
		{"abc123 77\r\n" + list, true},
		{"abc123 999\r\n" + list, false},
		{"old999 4242\r\n" + list, false},
		{list, false},
		{"", false},
		{"abc123 4242\r\nINFO: No tasks are running which match the specified criteria.\r\n", false},
	}
	for _, tc := range tests {
		if got := agentCurrent(tc.out, want); got != tc.want {
			t.Errorf("agentCurrent(%q) = %v", tc.out, got)
		}
	}
}

func TestAgentHashIsStableHex(t *testing.T) {
	if hash := agentHash(); len(hash) != 64 || strings.ToLower(hash) != hash || hash != agentHash() {
		t.Errorf("hash %q", hash)
	}
	if !strings.Contains(string(agentScript()), "agent.ver") {
		t.Error("the shipped agent must write agent.ver, or EnsureAgent restarts it every call")
	}
}

func TestParseReply(t *testing.T) {
	raw, err := parseReply(`{"ok":true,"result":{"a":1}}`)
	if err != nil || string(raw) != `{"a":1}` {
		t.Errorf("ok reply: %s %v", raw, err)
	}
	if _, err := parseReply(`{"ok":false,"error":"no window titled like \"x\""}`); err == nil || !strings.Contains(err.Error(), "no window") {
		t.Errorf("error reply: %v", err)
	}
	if _, err := parseReply(`<garbage`); err == nil {
		t.Error("garbage must fail")
	}
}

func TestReplyPoint(t *testing.T) {
	p, err := replyPoint(actReply{Method: "point", Point: []float64{800, 600}, Screen: [2]int{1600, 1200}})
	if err != nil || p != (Point{400, 300}) {
		t.Errorf("scaled point %v %v", p, err)
	}
	if _, err := replyPoint(actReply{Method: "point", Point: []float64{2000, 10}, Screen: [2]int{1600, 1200}}); err == nil || !strings.Contains(err.Error(), "off screen") {
		t.Errorf("off-screen point: %v", err)
	}
	if _, err := replyPoint(actReply{Method: "point"}); err == nil {
		t.Error("missing point must fail")
	}
}

func TestCheckScopeAndSearch(t *testing.T) {
	if err := CheckScope(Scope{Depth: 0, Max: 1}); err != nil {
		t.Error(err)
	}
	for _, bad := range []Scope{{Depth: -1, Max: 10}, {Depth: MaxDepth + 1, Max: 10}, {Depth: 1, Max: 0}, {Depth: 1, Max: MaxNodes + 1}} {
		if CheckScope(bad) == nil {
			t.Errorf("%+v must fail", bad)
		}
	}
	scope := Scope{Depth: 5, Max: 100}
	bad := []Search{
		{Scope: scope},
		{Query: Query{Role: "button"}, Scope: scope, OCR: true},
		{Query: Query{Text: "OK", ID: "x"}, Scope: scope, OCR: true},
	}
	for _, s := range bad {
		if s.Check() == nil {
			t.Errorf("%+v must fail", s)
		}
	}
	if err := (Search{Query: Query{Text: "OK"}, Scope: scope, OCR: true}).Check(); err != nil {
		t.Error(err)
	}
}

func TestBatchRequestFitsCmd(t *testing.T) {
	if maxEchoRequest+200 > 8191 {
		t.Error("an echoed request must fit cmd's 8191-character line with the paths around it")
	}
}

func TestParseTreeNeverKeepsABadParent(t *testing.T) {
	// A root that names itself as its parent (a missing "p" decodes to 0)
	// and a node whose parent comes later: find must end, not follow them.
	raw := `{"snapshot":1,"screen":[800,600],"nodes":[
{"d":0,"r":"window","n":"Root"},
{"p":5,"d":1,"r":"button","n":"Orphan"}]}`
	tree, err := parseTree([]byte(raw), 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range Find(tree, Query{Text: "o"}) {
		if strings.Count(e.Path, ">") > 1 {
			t.Errorf("path of %q loops: %q", e.Name, e.Path)
		}
	}
}

func TestFindRanksExactnessOnTheSelectedField(t *testing.T) {
	raw := `{"snapshot":1,"screen":[800,600],"nodes":[
{"p":-1,"d":0,"r":"window","n":"W","b":[0,0,800,600]},
{"p":0,"d":1,"r":"button","n":"Save As","a":"SaveAs","b":[0,0,10,10],"e":true},
{"p":0,"d":1,"r":"button","n":"Save","a":"Save","b":[20,0,10,10],"e":true}]}`
	tree, err := parseTree([]byte(raw), 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []Query{{ID: "Save"}, {Name: "Save"}, {Text: "Save"}} {
		if got := Find(tree, q); len(got) == 0 || got[0].AutomationID != "Save" {
			t.Errorf("%+v: best match is %+v, want the exact one", q, got[0])
		}
	}
}

func TestSearchRefusesOCRInsideAWindow(t *testing.T) {
	s := Search{Query: Query{Text: "OK"}, OCR: true, Scope: Scope{Window: "Notepad", Depth: 1, Max: 10}}
	if err := s.Check(); err == nil {
		t.Error("OCR cannot honour a window, so it must be refused")
	}
	s.Scope.Window = ""
	if err := s.Check(); err != nil {
		t.Errorf("OCR of the whole screen is fine: %v", err)
	}
}

func TestWaitBoundsEachCheckByTheTimeout(t *testing.T) {
	slow := func(ctx context.Context) (bool, error) {
		<-ctx.Done()
		return true, ctx.Err()
	}
	start := time.Now()
	met, _, err := Wait(context.Background(), 50*time.Millisecond, slow)
	if met || err != nil || time.Since(start) > 2*time.Second {
		t.Errorf("met=%v err=%v after %v: a slow check must end as a timeout", met, err, time.Since(start))
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Wait(cancelled, time.Minute, slow); err == nil {
		t.Error("the caller's own cancellation is still an error")
	}
}

func TestClickIndexIsBounded(t *testing.T) {
	_, err := Search{Query: Query{Text: "x"}}.Click(context.Background(), math.MaxInt, ClickOpts{})
	if err == nil {
		t.Error("an index past the walk limit must be refused before searching")
	}
}

func TestNoWindowErrorIsRecognised(t *testing.T) {
	if !isNoWindow(errors.New(noWindowPrefix+` "Save As"; open windows: "Notepad"`)) || isNoWindow(errors.New("boom")) || isNoWindow(nil) {
		t.Error("isNoWindow")
	}
}

func TestFastCheckUsesTheSystemTasklist(t *testing.T) {
	if !strings.Contains(fastCheck, `System32\tasklist.exe`) {
		t.Errorf("fastCheck runs a bare tasklist: %s", fastCheck)
	}
}

func TestWaitMetNeedsACompleteWalkToConfirmGone(t *testing.T) {
	tests := []struct {
		found Found
		gone  bool
		want  bool
	}{
		{Found{Count: 1}, false, true},
		{Found{}, false, false},
		{Found{}, true, true},
		{Found{Count: 1}, true, false},
		{Found{Truncated: true}, true, false},
		{Found{Count: 1, Truncated: true}, false, true},
	}
	for _, tc := range tests {
		if got := waitMet(tc.found, tc.gone); got != tc.want {
			t.Errorf("waitMet(%+v, gone=%v) = %v", tc.found, tc.gone, got)
		}
	}
}
