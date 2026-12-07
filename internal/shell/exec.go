package shell

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// inlineLimit is the largest script body sent inside the one SSH call. The
// call carries it base64 (4/3 the size) on a cmd line, and cmd lines top
// out at 8191 characters, so bigger bodies are uploaded first (a second,
// slower call through PowerShell).
const inlineLimit = 5 * 1024

// wrapperFailed is the exit code when the wrapper itself (not the shell)
// failed; the reason is on stderr.
const wrapperFailed = 125

// timedOutCode matches the CLI's "hard deadline hit" exit code.
const timedOutCode = 124

// ErrTimeout is wrapped when the command outlasts ExecOpts.Timeout. It is
// never returned for a caller's own expired or cancelled context: that
// comes back as the context's error, so "my command was too slow" and "the
// whole call ran out of budget" read differently.
var ErrTimeout = errors.New("command timed out")

// ExecOpts configures Exec.
type ExecOpts struct {
	// Cwd is a Windows path (C:\box\work); empty keeps the SSH default.
	Cwd string
	// Env is set inside the script in the shell's own syntax.
	Env            map[string]string
	Stdout, Stderr io.Writer
	// Timeout is final: it is not multiplied by config.Scaled, because it
	// is the user's own limit. Callers with a built-in limit scale it.
	Timeout time.Duration
}

// Exec runs command in shellName (one of config.Shells) and returns the
// shell's exit code. Output streams to o.Stdout / o.Stderr as it is
// produced. A non-zero exit code is not an error.
func Exec(ctx context.Context, shellName, command string, o ExecOpts) (exitCode int, err error) {
	if !slices.Contains(config.Shells, shellName) {
		return 0, fmt.Errorf("unknown shell %q (%s)", shellName, strings.Join(config.Shells, "|"))
	}
	id, err := newID()
	if err != nil {
		return 0, err
	}
	ext, body, launch, err := scriptFor(shellName, command, o.Cwd, o.Env, id)
	if err != nil {
		return 0, err
	}
	guestFile := execDir + `\` + id + "." + ext
	payload := []byte(body)
	if len(payload) > inlineLimit {
		if err := sshx.UploadText(ctx, guestFile, payload); err != nil {
			return 0, fmt.Errorf("upload script: %w", err)
		}
		payload = nil
	}
	line := commandLine(guestFile, payload, launch)
	result := sshx.Run(ctx, line, sshx.Opts{Timeout: o.Timeout, NoScale: true, Stdout: o.Stdout, Stderr: o.Stderr})
	return outcome(ctx, result, o.Timeout)
}

// outcome maps an ssh result to Exec's return: the guest's exit code, or
// an error that says whose limit or which layer failed.
func outcome(ctx context.Context, result sshx.Result, timeout time.Duration) (int, error) {
	switch {
	case result.TimedOut:
		return timedOutCode, fmt.Errorf("%w after %s", ErrTimeout, timeout)
	case ctx.Err() != nil:
		return wrapperFailed, fmt.Errorf("stopped before the command finished: %w", ctx.Err())
	case result.Code < 0 || result.Transport:
		return wrapperFailed, fmt.Errorf("ssh to the guest failed: %s", transportReason(result))
	}
	return result.Code, nil
}

// transportReason explains a failed ssh call, since the exit code alone
// (255 or -1) says nothing.
func transportReason(result sshx.Result) string {
	if text := strings.TrimSpace(result.StderrTail); text != "" {
		return text
	}
	return fmt.Sprintf("ssh exited with %d and no message", result.Code)
}

// commandLine is the cmd line that runs in sshd's DefaultShell (cmd):
// write the base64 payload, decode it with certutil (inbox, ~50 ms), and
// start the shell on the file. `&&` stops at the first failure, so the
// exit code is the shell's, or the failing step's. Script files are left
// in place: they live on the throwaway overlay and go with it on down.
//
// The redirect comes first (`>"file" echo <b64>`) on purpose: cmd reads
// `echo ...7>"file"` as the handle redirect `7>` and writes the payload's
// text to the console instead, and a base64 payload ends in a digit one
// time in five. After a leading redirect, the payload is followed only by
// `&&`.
func commandLine(guestFile string, payload []byte, launch string) string {
	dir := guestFile[:strings.LastIndex(guestFile, `\`)]
	if payload == nil {
		return fmt.Sprintf(`mkdir "%s" 2>nul & %s`, dir, launch)
	}
	encoded := guestFile + ".b64"
	return fmt.Sprintf(`mkdir "%s" 2>nul & >"%s" echo %s&& certutil -f -decode "%s" "%s" >nul&& %s`,
		dir, encoded, base64.StdEncoding.EncodeToString(payload), encoded, guestFile, launch)
}

func newID() (string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("random id: %w", err)
	}
	return fmt.Sprintf("%d-%s", time.Now().UnixMilli(), hex.EncodeToString(raw)), nil
}
