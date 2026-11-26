package ui

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// kind names a semantic style. The palette is deliberately tiny: one accent,
// dim greys, green and red (plus yellow for warnings).
type kind int

const (
	kindPlain kind = iota
	kindAccent
	kindDim
	kindOK
	kindFail
	kindWarn
	kindBold
)

// palette paints strings for one output stream. A palette that is off
// returns text untouched, so no-color output is plain text by construction.
type palette struct {
	on      bool
	light   bool // light terminal background; zero value means dark
	profile colorprofile.Profile
}

// colorSet is one semantic colour in three fidelities.
type colorSet struct {
	ansi        color.Color
	light, dark string
}

var colors = map[kind]colorSet{
	// Windows-blue-ish accent.
	kindAccent: {lipgloss.BrightBlue, "#0067C0", "#4CC2FF"},
	kindDim:    {lipgloss.BrightBlack, "#6B7280", "#8B93A1"},
	kindOK:     {lipgloss.Green, "#15803D", "#4ADE80"},
	kindFail:   {lipgloss.Red, "#B91C1C", "#F87171"},
	kindWarn:   {lipgloss.Yellow, "#A16207", "#FACC15"},
}

// paint styles s with the semantic kind, or returns it unchanged when off.
func (p palette) paint(k kind, s string) string {
	if !p.on || s == "" || k == kindPlain {
		return s
	}
	style := lipgloss.NewStyle()
	if k == kindBold {
		return style.Bold(true).Render(s)
	}
	set, ok := colors[k]
	if !ok {
		return s
	}
	style = style.Foreground(p.pick(set))
	if k == kindAccent {
		style = style.Bold(true)
	}
	return style.Render(s)
}

// pick chooses the colour for the profile and background.
func (p palette) pick(set colorSet) color.Color {
	if p.profile == colorprofile.ANSI {
		return set.ansi
	}
	if p.light {
		return lipgloss.Color(set.light)
	}
	return lipgloss.Color(set.dark)
}

// colorWanted reports whether the environment allows colour at all.
// NO_COLOR (any non-empty value), TERM=dumb and MICROWAVE_NO_COLOR turn it off.
func colorWanted(env func(string) string) bool {
	if env("NO_COLOR") != "" || env("TERM") == "dumb" {
		return false
	}
	return env(noColorVar) == ""
}

// lightBackground reads COLORFGBG ("fg;bg"): backgrounds 7 and 15 are light.
// Without a hint we assume dark, the common case.
func lightBackground(env func(string) string) bool {
	parts := strings.Split(env("COLORFGBG"), ";")
	bg := parts[len(parts)-1]
	return bg == "7" || bg == "15"
}

// newPalette builds the palette for a stream.
func newPalette(stream *os.File, wantColor bool) palette {
	if !wantColor || !isTTY(stream) {
		return palette{}
	}
	profile := colorprofile.Detect(stream, os.Environ())
	if profile <= colorprofile.ASCII {
		return palette{}
	}
	return palette{on: true, light: lightBackground(os.Getenv), profile: profile}
}
