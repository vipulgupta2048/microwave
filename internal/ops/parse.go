// Package ops holds the pure helpers and the VM lease wrapper shared by the
// CLI and the MCP server, so both surfaces behave the same.
package ops

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/vipulgupta2048/microwave/internal/config"
)

// GuestPrefix marks the guest side of a copy: "win:C:/box/work/".
const GuestPrefix = "win:"

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseEnv turns ["K=V", ...] into a map. The value may be empty or contain
// "="; the key must be a valid variable name.
func ParseEnv(pairs []string) (map[string]string, error) {
	env := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		key, value, found := strings.Cut(pair, "=")
		if !found {
			return nil, fmt.Errorf("--env %q must look like KEY=VALUE", pair)
		}
		if !envKey.MatchString(key) {
			return nil, fmt.Errorf("--env %q: %q is not a valid variable name", pair, key)
		}
		env[key] = value
	}
	return env, nil
}

// Direction is which way a copy goes.
type Direction string

const (
	// ToGuest copies host files into the guest.
	ToGuest Direction = "in"
	// FromGuest copies guest files to the host.
	FromGuest Direction = "out"
)

// CopyPlan is a parsed `cp` command line.
type CopyPlan struct {
	Direction Direction
	// Sources are host paths (ToGuest) or guest paths (FromGuest).
	Sources []string
	// Dest is a guest directory (ToGuest) or a host path (FromGuest).
	Dest string
}

// IsGuestPath reports whether a cp argument names the guest.
func IsGuestPath(arg string) bool {
	return len(arg) >= len(GuestPrefix) && strings.EqualFold(arg[:len(GuestPrefix)], GuestPrefix)
}

// StripGuest removes the "win:" prefix.
func StripGuest(arg string) string { return arg[len(GuestPrefix):] }

// ParseCopy validates `cp <src>... <dst>`: exactly one side is the guest
// (prefixed "win:") and all sources are on the same side.
func ParseCopy(args []string) (CopyPlan, error) {
	if len(args) < 2 {
		return CopyPlan{}, fmt.Errorf("cp needs a source and a destination, e.g. cp ./app.zip %sC:/box/work/", GuestPrefix)
	}
	sources, dest := args[:len(args)-1], args[len(args)-1]
	guestSources := 0
	for _, source := range sources {
		if IsGuestPath(source) {
			guestSources++
		}
	}
	guestDest := IsGuestPath(dest)
	switch {
	case guestDest && guestSources > 0, !guestDest && guestSources == 0:
		return CopyPlan{}, fmt.Errorf("exactly one side must be the guest: prefix its path with %q", GuestPrefix)
	case guestDest:
		return CopyPlan{ToGuest, sources, StripGuest(dest)}, nil
	case guestSources != len(sources):
		return CopyPlan{}, fmt.Errorf("cannot mix host and guest sources in one cp")
	}
	guest := make([]string, len(sources))
	for i, source := range sources {
		guest[i] = StripGuest(source)
	}
	return CopyPlan{FromGuest, guest, dest}, nil
}

// ValidShell reports whether name is one of config.Shells.
func ValidShell(name string) bool {
	for _, shell := range config.Shells {
		if shell == name {
			return true
		}
	}
	return false
}

// JoinCommand builds one command line from the words after "--". A single
// word is used verbatim (so users can pass a fully quoted string); several
// words are joined, double-quoting any that contain whitespace.
func JoinCommand(words []string) string {
	if len(words) == 1 {
		return words[0]
	}
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = quoteWord(word)
	}
	return strings.Join(quoted, " ")
}

func quoteWord(word string) string {
	if word == "" {
		return `""`
	}
	if !strings.ContainsAny(word, " \t") || strings.Contains(word, `"`) {
		return word
	}
	return `"` + word + `"`
}

// MaxOutput is the cap on captured exec output returned to agents.
const MaxOutput = 200 * 1024

// Cap truncates s to MaxOutput bytes (on a rune boundary) with a note.
func Cap(s string) string {
	if len(s) <= MaxOutput {
		return s
	}
	cut := MaxOutput
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return fmt.Sprintf("%s\n[output truncated: %d of %d bytes shown]", s[:cut], cut, len(s))
}

// CappedBuffer is an io.Writer that keeps only the first MaxOutput bytes
// and remembers how many it dropped.
type CappedBuffer struct {
	buf     []byte
	Dropped int
}

// Write implements io.Writer; it never fails so the guest keeps streaming.
func (c *CappedBuffer) Write(p []byte) (int, error) {
	room := MaxOutput - len(c.buf)
	if room > 0 {
		c.buf = append(c.buf, p[:min(room, len(p))]...)
	}
	if len(p) > room {
		c.Dropped += len(p) - max(room, 0)
	}
	return len(p), nil
}

// String returns the kept bytes plus a truncation note when bytes were dropped.
func (c *CappedBuffer) String() string {
	if c.Dropped == 0 {
		return string(c.buf)
	}
	return fmt.Sprintf("%s\n[output truncated: %d more bytes dropped]", c.buf, c.Dropped)
}
