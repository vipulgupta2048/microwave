// Package share is the opt-in shared folder between the Mac and the guest.
//
// Why a WebDAV server on the host: the guest is restored from a saved
// running state, so anything that needs new virtual hardware (virtio-fs,
// virtio-9p) cannot be added at `up` time, and neither has a Windows
// client in the image anyway. User-mode networking can already reach the
// host (10.0.2.2 is the host's loopback), and Windows ships a WebDAV
// client (the WebClient service). So: the supervisor serves the folder
// over WebDAV on 127.0.0.1 behind an unguessable path, and `up` maps it
// inside the guest with `net use`. Nothing is added to the image and the
// restore is untouched.
package share

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Spec is one shared folder.
type Spec struct {
	// Dir is the absolute, symlink-resolved folder on the Mac.
	Dir string `json:"dir"`
	// Drive is the guest drive letter ("Z:"), or "" when Path is used.
	Drive string `json:"drive,omitempty"`
	// Path is an absolute guest folder (a link to the share), or "".
	Path     string `json:"path,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

// Target is where the share appears in the guest.
func (s Spec) Target() string {
	if s.Drive != "" {
		return s.Drive
	}
	return s.Path
}

var (
	driveRe = regexp.MustCompile(`^([A-Za-z]):?\\?$`)
	// guestPathRe is an absolute Windows path with at least one folder.
	guestPathRe = regexp.MustCompile(`^[A-Za-z]:\\[^\\/:*?"<>|\r\n"%^&]+(\\[^\\/:*?"<>|\r\n"%^&]+)*\\?$`)
	// reserved drives are never offered or accepted: C is the system disk
	// and A, B are legacy floppy letters.
	reserved = "ABC"
	// autoLetters is the order drive letters are handed out in.
	autoLetters = "ZYXWVUTSRQPONMLKJIHGFED"
)

// Parse reads `<macdir>[:<drive or guest path>]`. The folder must exist.
// A target of "Z", "Z:" or "Z:\" is a drive letter; "C:\work\proj" is a
// guest folder. Without a target the next free letter from Z down is used.
func Parse(arg string, readOnly bool) (Spec, error) {
	dir, rest, hasTarget := strings.Cut(arg, ":")
	if dir == "" {
		return Spec{}, errors.New("share needs a folder on the Mac: <folder>[:<drive or guest path>]")
	}
	abs, err := resolveDir(dir)
	if err != nil {
		return Spec{}, err
	}
	spec := Spec{Dir: abs, ReadOnly: readOnly}
	if !hasTarget || rest == "" {
		return spec, nil // the drive letter is assigned later by Assign
	}
	if m := driveRe.FindStringSubmatch(rest); m != nil {
		letter := strings.ToUpper(m[1])
		if strings.Contains(reserved, letter) {
			return Spec{}, fmt.Errorf("drive %s: is reserved; pick another letter", letter)
		}
		spec.Drive = letter + ":"
		return spec, nil
	}
	if !guestPathRe.MatchString(rest) {
		return Spec{}, fmt.Errorf("guest target %q is not a drive letter (Z:) or an absolute Windows folder (C:\\work\\proj)", rest)
	}
	spec.Path = strings.TrimRight(rest, `\`)
	return spec, nil
}

func resolveDir(dir string) (string, error) {
	if strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", dir, err)
		}
		dir = filepath.Join(home, dir[2:])
	}
	// Resolve symlinks before ".." is collapsed: filepath.Abs would clean
	// "link/.." lexically, so the folder the user named could differ from the
	// one that is shared ("/var/.." is /private on a Mac, not /).
	if !filepath.IsAbs(dir) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", dir, err)
		}
		dir = cwd + string(filepath.Separator) + dir
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("share folder %s: %w", dir, err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", fmt.Errorf("share folder %s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("share %s is not a folder", dir)
	}
	return real, nil
}

// Assign gives every spec without a target the next free drive letter and
// rejects duplicates.
func Assign(specs []Spec) ([]Spec, error) {
	used := map[string]bool{}
	for _, s := range specs {
		key := strings.ToUpper(s.Target())
		if key != "" && used[key] {
			return nil, fmt.Errorf("two shares target %s", s.Target())
		}
		used[key] = true
	}
	out := make([]Spec, len(specs))
	next := 0
	for i, s := range specs {
		if s.Target() == "" {
			for next < len(autoLetters) && used[string(autoLetters[next])+":"] {
				next++
			}
			if next == len(autoLetters) {
				return nil, errors.New("no free drive letter left for the shares")
			}
			s.Drive = string(autoLetters[next]) + ":"
			used[s.Drive] = true
		}
		out[i] = s
	}
	return out, nil
}

// ParseAll reads the read-write and read-only share arguments and hands
// out drive letters.
func ParseAll(readWrite, readOnly []string) ([]Spec, error) {
	var specs []Spec
	for _, arg := range readWrite {
		spec, err := Parse(arg, false)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	for _, arg := range readOnly {
		spec, err := Parse(arg, true)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return Assign(specs)
}

// Same reports whether two lists describe the same shares, ignoring order.
func Same(a, b []Spec) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[Spec]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		if seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}
