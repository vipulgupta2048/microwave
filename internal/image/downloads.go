package image

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/config"
)

const progressInterval = 500 * time.Millisecond

// ErrHashMismatch is returned (wrapped) when a file is not the pinned one.
var ErrHashMismatch = errors.New("sha256 mismatch")

// ErrNoISO is returned (wrapped) when no Windows ISO source was given.
var ErrNoISO = errors.New("windows iso not found")

// VerifyDownloads makes sure the Windows ISO and every pinned download are
// in Downloads with the expected sha256, fetching what is missing. The ISO
// comes from isoFile (cloned when the filesystem allows) or isoURL; the
// download link is per-session (24 h) from Microsoft's page, so the user
// brings the link or the file. It returns the ISO path.
func VerifyDownloads(ctx context.Context, isoURL, isoFile string, p Progress) (string, error) {
	paths := config.Paths()
	// Before anything below creates Home as a side effect with 0755.
	if err := config.EnsureHome(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(paths.Downloads, 0o755); err != nil {
		return "", fmt.Errorf("create downloads dir: %w", err)
	}
	isoPath := config.ISOPath()
	if err := os.MkdirAll(filepath.Dir(isoPath), 0o755); err != nil {
		return "", fmt.Errorf("create ISO dir: %w", err)
	}
	if err := ensureISO(ctx, isoPath, isoURL, isoFile, p); err != nil {
		return "", err
	}
	items := append([]config.Download{config.WindowsISO}, config.Downloads...)
	for _, item := range items {
		path := filepath.Join(paths.Downloads, item.Name)
		if item.Name == config.WindowsISO.Name {
			path = isoPath
		} else {
			if err := ensureFile(ctx, item, path, p); err != nil {
				return "", err
			}
		}
		if err := verifyFile(ctx, item, path, p); err != nil {
			return "", err
		}
	}
	return isoPath, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func ensureISO(ctx context.Context, isoPath, isoURL, isoFile string, p Progress) error {
	name := config.WindowsISO.Name
	private := filepath.Join(config.Paths().Downloads, name)
	if exists(isoPath) {
		// The shared copy wins; a private one from before is redundant.
		_ = os.Remove(private)
		return nil
	}
	// A copy from before the shared location moves there (APFS clone: no
	// extra disk).
	if exists(private) {
		if err := cloneOrCopy(ctx, private, isoPath, name, p); err != nil {
			return err
		}
		return os.Remove(private)
	}
	if isoFile != "" {
		return cloneOrCopy(ctx, isoFile, isoPath, name, p)
	}
	if seed, ok := seedFile(name); ok {
		return cloneOrCopy(ctx, seed, isoPath, name, p)
	}
	if isoURL == "" {
		return fmt.Errorf("%w: missing %s. Get a link from %s (%s) and pass it with --iso-url, pass the file with --iso-file, or save the ISO there",
			ErrNoISO, isoPath, config.WindowsISO.URL, config.WindowsISO.Note)
	}
	return fetch(ctx, isoURL, isoPath, name, p)
}

func ensureFile(ctx context.Context, item config.Download, path string, p Progress) error {
	if exists(path) {
		return nil
	}
	if seed, ok := seedFile(item.Name); ok {
		return cloneOrCopy(ctx, seed, path, item.Name, p)
	}
	return fetch(ctx, item.URL, path, item.Name, p)
}

// seedFile finds a same-named file in <PREFIX>SEED_DOWNLOADS (a local mirror
// that saves a re-download). It is still sha256-verified like any other.
func seedFile(name string) (string, bool) {
	dir := config.Env("SEED_DOWNLOADS")
	if dir == "" {
		return "", false
	}
	path := filepath.Join(dir, name)
	return path, exists(path)
}

// fetch downloads url to target through a .part file, polling its size for
// progress events. curl resumes a partial .part and retries dropped
// connections (large downloads like the WSL rootfs get cut off mid-transfer).
func fetch(ctx context.Context, url, target, name string, p Progress) error {
	part := target + ".part"
	cmd := exec.CommandContext(ctx, "curl",
		"-fsSL", "-C", "-", "--retry", "8", "--retry-all-errors", "--retry-delay", "3",
		"--proto", "=https", "-o", part, url)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start curl for %s: %w", name, err)
	}
	finished := make(chan struct{})
	go pollSize(part, name, "download", p, finished)
	err := cmd.Wait()
	close(finished)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("download %s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	if err := os.Rename(part, target); err != nil {
		return fmt.Errorf("finish download %s: %w", name, err)
	}
	return nil
}

func pollSize(path, name, step string, p Progress, finished <-chan struct{}) {
	ticker := time.NewTicker(progressInterval)
	defer ticker.Stop()
	for {
		select {
		case <-finished:
			return
		case <-ticker.C:
			if info, err := os.Stat(path); err == nil {
				p.emit(Event{Step: step, Detail: name, Done: info.Size()})
			}
		}
	}
}

// cloneOrCopy places src at dst through a .part file: an APFS clone
// (`cp -c`, instant and no extra space) when possible, else a streamed copy.
func cloneOrCopy(ctx context.Context, src, dst, name string, p Progress) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", src, err)
	}
	part := dst + ".part"
	_ = os.Remove(part)
	if err := exec.CommandContext(ctx, "cp", "-c", src, part).Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = os.Remove(part)
		if err := copyStream(ctx, src, part, name, info.Size(), p); err != nil {
			_ = os.Remove(part)
			return err
		}
	}
	if err := os.Rename(part, dst); err != nil {
		return fmt.Errorf("finish copy of %s: %w", name, err)
	}
	return nil
}

func copyStream(ctx context.Context, src, dst, name string, total int64, p Progress) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	reporter := &progressWriter{ctx: ctx, w: out, step: "copy", name: name, total: total, p: p}
	if _, err := io.Copy(reporter, in); err != nil {
		out.Close()
		return fmt.Errorf("copy %s: %w", name, err)
	}
	return out.Close()
}

// progressWriter counts bytes and emits at most one event per interval. It
// also stops a long copy or hash when ctx is cancelled.
type progressWriter struct {
	ctx   context.Context
	w     io.Writer
	step  string
	name  string
	total int64
	done  int64
	last  time.Time
	p     Progress
}

func (w *progressWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.w.Write(b)
	w.done += int64(n)
	if time.Since(w.last) >= progressInterval {
		w.last = time.Now()
		w.p.emit(Event{Step: w.step, Detail: w.name, Done: w.done, Total: w.total})
	}
	return n, err
}

// sha256File streams the file through the hash, reporting progress.
func sha256File(ctx context.Context, path, name string, p Progress) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", path, err)
	}
	hash := sha256.New()
	reporter := &progressWriter{ctx: ctx, w: hash, step: "verify", name: name, total: info.Size(), p: p}
	if _, err := io.Copy(reporter, file); err != nil {
		return "", fmt.Errorf("hash %s: %w", name, err)
	}
	p.emit(Event{Step: "verify", Detail: name, Done: info.Size(), Total: info.Size()})
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// verifyFile checks one file against its pinned hash. A mismatching file is
// deleted so the next run fetches it again instead of failing forever.
func verifyFile(ctx context.Context, item config.Download, path string, p Progress) error {
	actual, err := sha256File(ctx, path, item.Name, p)
	if err != nil {
		return err
	}
	if strings.EqualFold(actual, item.SHA256) {
		return nil
	}
	_ = os.Remove(path)
	return fmt.Errorf("%w for %s: got %s, want %s (removed; expected: %s)", ErrHashMismatch, item.Name, actual, item.SHA256, item.Note)
}
