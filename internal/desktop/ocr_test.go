package desktop

import (
	"testing"
)

// sampleOCR is an agent OCR reply for a 1600x1200 screen read into an
// 800x600 screenshot space: every box is halved.
const sampleOCR = `{"width":1600,"height":1200,"language":"en-US","lines":[
{"t":"Do you want to allow this app","w":[
 {"t":"Do","b":[100,100,40,20]},{"t":"you","b":[150,100,60,20]},{"t":"want","b":[220,100,80,20]},
 {"t":"to","b":[310,100,30,20]},{"t":"allow","b":[350,100,90,20]},{"t":"this","b":[450,100,60,20]},{"t":"app","b":[520,100,60,20]}]},
{"t":"Yes No","w":[{"t":"Yes","b":[200,800,80,40]},{"t":"No","b":[600,800,60,40]}]},
{"t":"Zoë café","w":[{"t":"Zoë","b":[0,1000,60,20]},{"t":"café","b":[80,1000,80,20]}]},
{"t":"","w":[]}
]}`

func sampleOCRResult(t *testing.T) OCRResult {
	t.Helper()
	result, err := parseOCR([]byte(sampleOCR), 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestParseOCRScalesAndDropsEmptyLines(t *testing.T) {
	result := sampleOCRResult(t)
	if result.Width != 800 || result.Height != 600 || result.Language != "en-US" || len(result.Lines) != 3 {
		t.Fatalf("result %+v", result)
	}
	first := result.Lines[0]
	if first.Words[0].Bounds != (Rect{50, 50, 20, 10}) {
		t.Errorf("word box %+v, want halved", first.Words[0].Bounds)
	}
	if first.Bounds != (Rect{50, 50, 240, 10}) || first.Center != (Point{170, 55}) {
		t.Errorf("line box %+v center %+v", first.Bounds, first.Center)
	}
	if _, err := parseOCR([]byte("{"), 800, 600); err == nil {
		t.Error("garbage must fail")
	}
}

func TestFindTextBoxesOnlyTheMatchedWords(t *testing.T) {
	result := sampleOCRResult(t)
	tests := []struct {
		query  string
		exact  bool
		count  int
		bounds Rect
	}{
		{"yes", false, 1, Rect{100, 400, 40, 20}},
		{"ALLOW  this", false, 1, Rect{175, 50, 80, 10}},
		{"llow th", false, 1, Rect{175, 50, 80, 10}},
		{"llow", true, 0, Rect{}},
		{"allow", true, 1, Rect{175, 50, 45, 10}},
		{"café", false, 1, Rect{40, 500, 40, 10}},
		{"zoë café", true, 1, Rect{0, 500, 80, 10}},
		{"o", false, 6, Rect{}},
		{"", false, 0, Rect{}},
		{"cancel", false, 0, Rect{}},
	}
	for _, tc := range tests {
		got := FindText(result, tc.query, tc.exact)
		if len(got) != tc.count {
			t.Errorf("%q exact=%v: %d matches %+v, want %d", tc.query, tc.exact, len(got), got, tc.count)
			continue
		}
		if tc.count == 1 && got[0].Bounds != tc.bounds {
			t.Errorf("%q: bounds %+v want %+v", tc.query, got[0].Bounds, tc.bounds)
		}
	}
	yes := FindText(result, "Yes", true)[0]
	if yes.Center != (Point{120, 410}) || yes.Line != "Yes No" || yes.Text != "Yes" {
		t.Errorf("yes %+v", yes)
	}
}
