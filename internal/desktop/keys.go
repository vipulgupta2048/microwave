package desktop

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

func base64Std(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// keyCodes maps friendly key names to QMP qcodes.
var keyCodes = map[string]string{
	"enter":     "ret",
	"esc":       "esc",
	"tab":       "tab",
	"space":     "spc",
	"backspace": "backspace",
	"up":        "up",
	"down":      "down",
	"left":      "left",
	"right":     "right",
}

var (
	ctrlKey = regexp.MustCompile(`^ctrl\+([a-z])$`)
	rawKey  = regexp.MustCompile(`^[a-z0-9_]+(-[a-z0-9_]+)*$`)
)

// KeyChord turns `enter`, `ctrl+c`, or a raw QMP chord like `meta_l-up`
// into a QMP qcode chord. Pure.
func KeyChord(name string) (string, error) {
	if code, ok := keyCodes[name]; ok {
		return code, nil
	}
	if m := ctrlKey.FindStringSubmatch(name); m != nil {
		return "ctrl-" + m[1], nil
	}
	if rawKey.MatchString(name) {
		return name, nil
	}
	return "", fmt.Errorf("unknown key %q", name)
}

// CheckPoint rejects a pixel outside the screen. Coordinates are in the
// screenshot's space: (0, 0) is its top-left pixel.
func CheckPoint(x, y int) error {
	if x < 0 || y < 0 || x >= Screen.Width || y >= Screen.Height {
		return fmt.Errorf("(%d, %d) is outside the %dx%d screen (x 0-%d, y 0-%d)",
			x, y, Screen.Width, Screen.Height, Screen.Width-1, Screen.Height-1)
	}
	return nil
}

// Buttons are the mouse buttons a click can use.
var Buttons = []string{"left", "right", "middle"}

// CheckButton rejects an unknown mouse button.
func CheckButton(button string) error {
	if slices.Contains(Buttons, button) {
		return nil
	}
	return fmt.Errorf("unknown button %q (%s)", button, strings.Join(Buttons, "|"))
}

// MaxScroll is the most wheel notches one scroll can turn.
const MaxScroll = 50

// CheckScroll rejects a direction other than up or down and an amount
// outside 1..MaxScroll.
func CheckScroll(direction string, amount int) error {
	if direction != "up" && direction != "down" {
		return fmt.Errorf("unknown scroll direction %q (up|down)", direction)
	}
	if amount < 1 || amount > MaxScroll {
		return fmt.Errorf("scroll amount %d must be 1-%d", amount, MaxScroll)
	}
	return nil
}
