package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestTermHasUICommands(t *testing.T) {
	a, _, _ := fakeApp(false)
	root := a.root()
	for _, path := range [][]string{
		{"term", "ui", "tree"}, {"term", "ui", "find"}, {"term", "ui", "click"}, {"term", "ui", "wait"},
		{"term", "ui", "ocr"}, {"term", "clipboard", "set"}, {"term", "clipboard"},
	} {
		cmd, _, err := root.Find(path)
		if err != nil || cmd.Name() != path[len(path)-1] {
			t.Errorf("missing command %v", path)
		}
	}
}

func TestUIFlagsResolve(t *testing.T) {
	a, _, _ := fakeApp(false)
	find, _, _ := a.root().Find([]string{"term", "ui", "find"})
	if find.Flags().Lookup("ocr") == nil || find.Flags().Lookup("depth").DefValue != "40" {
		t.Error("find needs --ocr and a deep default walk")
	}
	f := uiFlags{}
	f.search.Scope.Depth, f.search.Scope.Max = 3, 10
	if err := f.resolve([]string{"Start", "menu"}); err != nil || f.search.Query.Text != "Start menu" || !f.search.Scope.Desktop {
		t.Errorf("text %q desktop %v err %v", f.search.Query.Text, f.search.Scope.Desktop, err)
	}
	f.foreground = true
	if err := f.resolve(nil); err == nil {
		t.Error("an empty query must fail")
	}
	f.search.Query.Role = "button"
	if err := f.resolve(nil); err != nil || f.search.Scope.Desktop {
		t.Errorf("role alone is a query; --foreground narrows: %v", err)
	}
}

func TestClipboardTextFromArgsOrStdin(t *testing.T) {
	if text, err := clipboardText([]string{"a", "b"}, strings.NewReader("ignored")); err != nil || text != "a b" {
		t.Errorf("args: %q %v", text, err)
	}
	if text, err := clipboardText(nil, strings.NewReader("line 1\nline 2\n")); err != nil || text != "line 1\nline 2\n" {
		t.Errorf("stdin: %q %v", text, err)
	}
	big := strings.NewReader(strings.Repeat("x", maxClipboard+1))
	if _, err := clipboardText(nil, big); err == nil {
		t.Error("over the cap must fail")
	}
	if _, err := clipboardText(nil, failingReader{}); err == nil {
		t.Error("a read error must fail")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestWaitState(t *testing.T) {
	got := []string{waitState(false, true), waitState(false, false), waitState(true, true), waitState(true, false)}
	if strings.Join(got, ",") != "found,still missing,gone,still there" {
		t.Errorf("%v", got)
	}
}
