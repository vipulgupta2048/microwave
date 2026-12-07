package desktop

import (
	"encoding/base64"
	"fmt"
	"regexp"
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
