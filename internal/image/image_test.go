package image

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/guest"
)

func TestDownloadPinsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, item := range append([]config.Download{config.WindowsISO}, config.Downloads...) {
		if seen[item.Name] {
			t.Errorf("duplicate download %s", item.Name)
		}
		seen[item.Name] = true
		if len(item.SHA256) != 64 || strings.Trim(item.SHA256, "0123456789abcdef") != "" {
			t.Errorf("%s: sha256 %q is not 64 lowercase hex chars", item.Name, item.SHA256)
		}
		if !strings.HasPrefix(item.URL, "https://") {
			t.Errorf("%s: url %q is not https (curl runs with --proto =https)", item.Name, item.URL)
		}
		if item.Name == "" || item.Note == "" {
			t.Errorf("%s: name and note are required", item.Name)
		}
	}
	for _, name := range []string{virtioISOName, wslRootfs, wslMSI} {
		if !seen[name] {
			t.Errorf("build needs %s but config.Downloads does not pin it", name)
		}
	}
}

func TestProvisioningPlan(t *testing.T) {
	downloads := map[string]bool{}
	for _, item := range config.Downloads {
		downloads[item.Name] = true
	}
	dests := map[string]bool{}
	for _, file := range provisioningPlan() {
		if dests[file.Dest] {
			t.Errorf("duplicate destination %s", file.Dest)
		}
		dests[file.Dest] = true
		switch file.Kind {
		case fromGuest, fromRendered:
			if _, err := guest.Files.ReadFile(file.Src); err != nil {
				t.Errorf("%s: not embedded: %v", file.Dest, err)
			}
		case fromDownload:
			if !downloads[file.Src] {
				t.Errorf("%s: %s is not a pinned download", file.Dest, file.Src)
			}
		}
		if strings.Contains(strings.ToLower(file.Src+file.Dest), "node") {
			t.Errorf("%s: Node.js must not ship in the image", file.Dest)
		}
	}
	for _, required := range []string{"autounattend.xml", "setup.ps1", "SetupComplete.cmd", "desktop-agent.ps1", brand.ProvTag, "authorized_keys", "installers/git.exe", "installers/pwsh.zip"} {
		if !dests[required] {
			t.Errorf("provisioning media misses %s", required)
		}
	}
}

func TestRenderUnattend(t *testing.T) {
	data, err := guest.Files.ReadFile("autounattend.xml")
	if err != nil {
		t.Fatal(err)
	}
	out := renderUnattend(string(data), "s3cret-_")
	if strings.Contains(out, "{{PASSWORD}}") || !strings.Contains(out, "s3cret-_") {
		t.Error("password placeholder was not filled")
	}
}

func TestGuestFilesProductNeutral(t *testing.T) {
	entries, err := guest.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	// Every top-level C:\ folder a guest script touches is a Windows one
	// or our own workspace, so no other product's paths creep back in.
	allowed := map[string]bool{"box": true, "windows": true, "program files": true, "programdata": true, "users": true}
	seen := 0
	defer func() {
		if seen == 0 {
			t.Error("found no C:\\ paths at all: the pattern is broken")
		}
	}()
	rootDir := regexp.MustCompile(`(?i)c:\\\\?([a-z][a-z ]*)`)
	for _, entry := range entries {
		data, err := guest.Files.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		matches := rootDir.FindAllStringSubmatch(string(data), -1)
		seen += len(matches)
		for _, match := range matches {
			if !allowed[strings.ToLower(strings.TrimSpace(match[1]))] {
				t.Errorf("%s touches C:\\%s", entry.Name(), match[1])
			}
		}
	}
}

func TestParseQEMUVersion(t *testing.T) {
	cases := []struct {
		in      string
		want    qemuVersion
		atLeast bool
		fails   bool
	}{
		{"QEMU emulator version 11.1.3\nCopyright", qemuVersion{11, 1, 3}, true, false},
		{"QEMU emulator version 11.1.0 (Homebrew)", qemuVersion{11, 1, 0}, true, false},
		{"QEMU emulator version 11.0.9", qemuVersion{11, 0, 9}, false, false},
		{"QEMU emulator version 10.9.9", qemuVersion{10, 9, 9}, false, false},
		{"QEMU emulator version 12.0", qemuVersion{12, 0, 0}, true, false},
		{"QEMU emulator version 9.2.4", qemuVersion{9, 2, 4}, false, false},
		{"not qemu", qemuVersion{}, false, true},
	}
	for _, tc := range cases {
		got, err := parseQEMUVersion(tc.in)
		if (err != nil) != tc.fails {
			t.Fatalf("%q: err = %v", tc.in, err)
		}
		if tc.fails {
			continue
		}
		if got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.in, got, tc.want)
		}
		if got.atLeast(minQEMUMajor, minQEMUMinor) != tc.atLeast {
			t.Errorf("%q: atLeast = %v, want %v", tc.in, !tc.atLeast, tc.atLeast)
		}
	}
}

func TestIsCalm(t *testing.T) {
	for sample, want := range map[string]bool{"0": true, "9": true, "10": false, "55": false, "": false, "x": false} {
		if isCalm(sample) != want {
			t.Errorf("isCalm(%q) = %v, want %v", sample, !want, want)
		}
	}
}

func TestVerifyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.bin")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	// sha256("hello")
	good := config.Download{Name: "file.bin", SHA256: "2CF24DBA5FB0A30E26E83B2AC5B9E29E1B161E5C1FA7425E73043362938B9824"}
	if err := verifyFile(context.Background(), good, path, nil); err != nil {
		t.Fatalf("matching hash rejected: %v", err)
	}
	bad := config.Download{Name: "file.bin", SHA256: strings.Repeat("0", 64)}
	err := verifyFile(context.Background(), bad, path, nil)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("err = %v, want ErrHashMismatch", err)
	}
	if exists(path) {
		t.Error("mismatching file should be removed so the next run refetches it")
	}
}

func TestCloneOrCopyAndSeed(t *testing.T) {
	seeds := t.TempDir()
	t.Setenv(config.EnvName("SEED_DOWNLOADS"), seeds)
	if _, ok := seedFile("a.bin"); ok {
		t.Fatal("seedFile found a file that does not exist")
	}
	if err := os.WriteFile(filepath.Join(seeds, "a.bin"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	src, ok := seedFile("a.bin")
	if !ok {
		t.Fatal("seedFile missed an existing file")
	}
	dst := filepath.Join(t.TempDir(), "a.bin")
	if err := cloneOrCopy(context.Background(), src, dst, "a.bin", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "hello" {
		t.Fatalf("copy = %q, %v", data, err)
	}
	if exists(dst + ".part") {
		t.Error(".part file left behind")
	}
}

func TestStageFilePermissionsArePrivate(t *testing.T) {
	t.Setenv("MICROWAVE_HOME", t.TempDir())
	staging := filepath.Join(t.TempDir(), "prov-staging")
	plans := []stagedFile{
		{"autounattend.xml", fromRendered, "autounattend.xml"},
		{"installers/note.txt", fromLiteral, "x"},
	}
	for _, plan := range plans {
		if err := stageFile(plan, staging, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"autounattend.xml", "installers/note.txt"} {
		info, err := os.Stat(filepath.Join(staging, filepath.FromSlash(rel)))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v err %v, want 0600", rel, info.Mode().Perm(), err)
		}
	}
	for _, dir := range []string{staging, filepath.Join(staging, "installers")} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode %v err %v, want 0700", dir, info.Mode().Perm(), err)
		}
	}
}

func TestVerifyFileAcceptsExtraHashAndStillRefusesOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	const abc = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	item := config.Download{Name: "f", SHA256: strings.Repeat("0", 64)}
	if err := verifyFile(context.Background(), item, path, nil, item.SHA256, strings.ToUpper(abc)); err != nil {
		t.Fatalf("extra hash refused: %v", err)
	}
	err := verifyFile(context.Background(), item, path, nil, item.SHA256)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("want mismatch, got %v", err)
	}
}

func TestRecordedHashLetsARerunAcceptTheSameISO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	const abc = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	item := config.Download{Name: "f", SHA256: strings.Repeat("0", 64)}
	if recordedHash(path) != "" {
		t.Fatal("no sidecar yet")
	}
	recordHash(path, abc)
	if _, err := checkFile(context.Background(), item, path, nil, item.SHA256, "", recordedHash(path)); err != nil {
		t.Fatalf("recorded hash refused: %v", err)
	}
	if err := os.WriteFile(path+hashSuffix, []byte("not a hash"), 0o600); err != nil {
		t.Fatal(err)
	}
	if recordedHash(path) != "" {
		t.Fatal("a malformed sidecar must be ignored")
	}
	if _, err := checkFile(context.Background(), item, path, nil, item.SHA256, "", ""); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("empty accepted hashes must not match: %v", err)
	}
	if exists(path + hashSuffix) {
		t.Fatal("a mismatch must remove the sidecar with the file")
	}
}
