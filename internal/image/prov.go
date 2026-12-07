package image

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/guest"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// sourceKind says where a staged file's bytes come from.
type sourceKind int

const (
	fromGuest    sourceKind = iota // embedded guest file
	fromRendered                   // embedded guest file with {{PASSWORD}} filled in
	fromDownload                   // pinned download in Downloads
	fromLiteral                    // Src is the content
	fromSSHKey                     // our public key
)

// stagedFile is one file on the provisioning ISO. Dest is slash-separated,
// relative to the ISO root.
type stagedFile struct {
	Dest string
	Kind sourceKind
	Src  string
}

// virtioDrivers are copied from the virtio-win ISO (w11/ARM64): NetKVM for
// networking, viostor and viorng for storage and RNG. No pdb files.
var virtioDrivers = []string{"NetKVM", "viostor", "viorng"}

const virtioISOName = "virtio-win.iso"

// provisioningPlan is the pure list of files setup needs on the ISO. The
// git and PowerShell installers are renamed to fixed names that setup.ps1
// reads; nothing else (no Node.js) ships in the image.
func provisioningPlan() []stagedFile {
	return []stagedFile{
		{"autounattend.xml", fromRendered, "autounattend.xml"},
		{"setup.ps1", fromGuest, "setup.ps1"},
		{"SetupComplete.cmd", fromGuest, "SetupComplete.cmd"},
		{"desktop-agent.ps1", fromGuest, "desktop-agent.ps1"},
		{brand.ProvTag, fromLiteral, "box provisioning media\r\n"},
		{"authorized_keys", fromSSHKey, ""},
		{"installers/git.exe", fromDownload, "Git-2.56.1-arm64.exe"},
		{"installers/pwsh.zip", fromDownload, "PowerShell-7.7.0-win-arm64.zip"},
	}
}

// renderUnattend fills the per-build autologon password into the answer file.
func renderUnattend(template, password string) string {
	return strings.ReplaceAll(template, "{{PASSWORD}}", password)
}

// Staged files carry the guest's autologon password (autounattend.xml) and
// the keys, so the staging tree is private: 0700 directories, 0600 files.
const (
	stagedDirMode  = 0o700
	stagedFileMode = 0o600
)

func stageFile(plan stagedFile, staging, password string) error {
	dest := filepath.Join(staging, filepath.FromSlash(plan.Dest))
	if err := os.MkdirAll(filepath.Dir(dest), stagedDirMode); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(dest), err)
	}
	switch plan.Kind {
	case fromGuest, fromRendered:
		data, err := guest.Files.ReadFile(plan.Src)
		if err != nil {
			return fmt.Errorf("read embedded %s: %w", plan.Src, err)
		}
		if plan.Kind == fromRendered {
			data = []byte(renderUnattend(string(data), password))
		}
		return os.WriteFile(dest, data, stagedFileMode)
	case fromLiteral:
		return os.WriteFile(dest, []byte(plan.Src), stagedFileMode)
	case fromSSHKey:
		key, err := sshx.EnsureKey()
		if err != nil {
			return fmt.Errorf("ensure ssh key: %w", err)
		}
		return copyFile(key, dest)
	case fromDownload:
		return copyFile(filepath.Join(config.Paths().Downloads, plan.Src), dest)
	}
	return fmt.Errorf("unknown source kind for %s", plan.Dest)
}

// copyFile copies into a fresh 0600 file: files from a mounted ISO or a
// clone would otherwise keep their read-only modes.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, stagedFileMode)
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return out.Close()
}

// copyTree copies a directory, skipping debug symbols.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(src, current)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, stagedDirMode)
		}
		if strings.HasSuffix(current, ".pdb") {
			return nil
		}
		return copyFile(current, target)
	})
}

// mountISO attaches an image read-only and returns its mount point.
func mountISO(ctx context.Context, iso string) (string, error) {
	out, err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", iso).Output()
	if err != nil {
		return "", fmt.Errorf("hdiutil attach %s: %w", iso, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	fields := strings.Split(lines[len(lines)-1], "\t")
	mount := strings.TrimSpace(fields[len(fields)-1])
	if mount == "" {
		return "", fmt.Errorf("hdiutil attach %s: no mount point in %q", iso, out)
	}
	return mount, nil
}

// removeTree deletes a tree that may hold read-only files copied off an ISO.
func removeTree(target string) error {
	if exists(target) {
		_ = exec.Command("chmod", "-R", "u+w", target).Run()
	}
	return os.RemoveAll(target)
}

func stageDrivers(ctx context.Context, staging string) error {
	mount, err := mountISO(ctx, filepath.Join(config.Paths().Downloads, virtioISOName))
	if err != nil {
		return err
	}
	// Detach with a fresh context so a cancelled build still unmounts.
	defer exec.Command("hdiutil", "detach", mount).Run()
	for _, driver := range virtioDrivers {
		source := filepath.Join(mount, driver, "w11", "ARM64")
		if err := copyTree(source, path.Join(staging, "drivers", driver)); err != nil {
			return fmt.Errorf("stage %s driver: %w", driver, err)
		}
	}
	return nil
}

// buildProvisioningISO writes prov.iso: answer file, setup scripts, driver
// and installers, and the dedicated SSH public key.
func buildProvisioningISO(ctx context.Context, password string) (string, error) {
	paths := config.Paths()
	staging := filepath.Join(paths.Image, "prov-staging")
	iso := filepath.Join(paths.Image, "prov.iso")
	if err := removeTree(staging); err != nil {
		return "", fmt.Errorf("clear staging: %w", err)
	}
	_ = os.Remove(iso)
	defer removeTree(staging)
	for _, plan := range provisioningPlan() {
		if err := stageFile(plan, staging, password); err != nil {
			return "", err
		}
	}
	if err := stageDrivers(ctx, staging); err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, "hdiutil", "makehybrid", "-quiet", "-iso", "-joliet",
		"-default-volume-name", brand.ProvVolume, "-o", iso, staging).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("hdiutil makehybrid: %w: %s", err, strings.TrimSpace(string(out)))
	}
	// The ISO holds the same secrets as the staging tree.
	if err := os.Chmod(iso, stagedFileMode); err != nil {
		return "", fmt.Errorf("chmod %s: %w", iso, err)
	}
	return iso, nil
}
