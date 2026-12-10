package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"
)

// OCRWord is one recognised word.
type OCRWord struct {
	Text   string `json:"text"`
	Bounds Rect   `json:"bounds"`
}

// OCRLine is one recognised line: its words joined by spaces.
type OCRLine struct {
	Text   string    `json:"text"`
	Bounds Rect      `json:"bounds"`
	Center Point     `json:"center"`
	Words  []OCRWord `json:"words"`
}

// OCRResult is the text on screen, in screenshot pixels.
type OCRResult struct {
	Language string    `json:"language"`
	Width    int       `json:"width"`
	Height   int       `json:"height"`
	Lines    []OCRLine `json:"lines"`
}

// OCRMatch is where a query's text appears on screen: the box spans just
// the matching words of the line.
type OCRMatch struct {
	Text   string `json:"text"`
	Line   string `json:"line"`
	Bounds Rect   `json:"bounds"`
	Center Point  `json:"center"`
}

type wireOCR struct {
	Language string `json:"language"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Lines    []struct {
		Text  string `json:"t"`
		Words []struct {
			Text   string    `json:"t"`
			Bounds []float64 `json:"b"`
		} `json:"w"`
	} `json:"lines"`
}

// parseOCR reads the agent's OCR result, whose boxes are pixels of the
// image it read, and scales them to a width x height screenshot. Pure.
func parseOCR(raw []byte, width, height int) (OCRResult, error) {
	var wire wireOCR
	if err := json.Unmarshal(raw, &wire); err != nil {
		return OCRResult{}, fmt.Errorf("unreadable OCR result: %w", err)
	}
	m := newScreenMap([2]int{wire.Width, wire.Height}, width, height)
	result := OCRResult{Language: wire.Language, Width: width, Height: height, Lines: []OCRLine{}}
	for _, line := range wire.Lines {
		out := OCRLine{Text: line.Text}
		for _, word := range line.Words {
			bounds := m.rect(word.Bounds)
			if bounds == nil {
				continue
			}
			out.Words = append(out.Words, OCRWord{word.Text, *bounds})
		}
		if len(out.Words) == 0 {
			continue
		}
		out.Bounds = union(out.Words)
		out.Center = centerOf(out.Bounds)
		result.Lines = append(result.Lines, out)
	}
	return result, nil
}

// union is the box around every word.
func union(words []OCRWord) Rect {
	x0, y0 := math.MaxInt, math.MaxInt
	x1, y1 := math.MinInt, math.MinInt
	for _, w := range words {
		x0, y0 = min(x0, w.Bounds.X), min(y0, w.Bounds.Y)
		x1, y1 = max(x1, w.Bounds.X+w.Bounds.Width), max(y1, w.Bounds.Y+w.Bounds.Height)
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

func centerOf(r Rect) Point {
	return Point{r.X + r.Width/2, r.Y + r.Height/2}
}

// FindText returns every place query appears, line by line, top to bottom.
// Matching ignores case and runs of spaces. With exact, the match must be
// whole words.
func FindText(r OCRResult, query string, exact bool) []OCRMatch {
	want := []rune(strings.ToLower(strings.Join(strings.Fields(query), " ")))
	if len(want) == 0 {
		return nil
	}
	var matches []OCRMatch
	for _, line := range r.Lines {
		matches = append(matches, findInLine(line, want, exact)...)
	}
	return matches
}

// findInLine matches want against the line's words joined by single spaces
// (rune offsets, so non-ASCII text lines up) and boxes the words each match
// touches.
func findInLine(line OCRLine, want []rune, exact bool) []OCRMatch {
	var text []rune
	starts := make([]int, len(line.Words))
	for i, w := range line.Words {
		if i > 0 {
			text = append(text, ' ')
		}
		starts[i] = len(text)
		text = append(text, []rune(w.Text)...)
	}
	lower := make([]rune, len(text))
	for i, r := range text {
		lower[i] = unicode.ToLower(r)
	}
	var matches []OCRMatch
	for at := 0; at+len(want) <= len(lower); at++ {
		if !runesEqual(lower[at:at+len(want)], want) {
			continue
		}
		end := at + len(want)
		if exact && !wordAligned(lower, at, end) {
			continue
		}
		words := wordsIn(line.Words, starts, at, end)
		bounds := union(words)
		matches = append(matches, OCRMatch{Text: string(text[at:end]), Line: line.Text, Bounds: bounds, Center: centerOf(bounds)})
		at = end - 1
	}
	return matches
}

func runesEqual(a, b []rune) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func wordAligned(text []rune, start, end int) bool {
	return (start == 0 || text[start-1] == ' ') && (end == len(text) || text[end] == ' ')
}

// wordsIn is the words overlapping rune range [start, end).
func wordsIn(words []OCRWord, starts []int, start, end int) []OCRWord {
	var out []OCRWord
	for i, w := range words {
		wordEnd := starts[i] + len([]rune(w.Text))
		if starts[i] < end && wordEnd > start {
			out = append(out, w)
		}
	}
	return out
}
