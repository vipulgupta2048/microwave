package share

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	dir := t.TempDir()
	real, _ := filepath.EvalSymlinks(dir)
	cases := []struct {
		arg       string
		drive     string
		path      string
		wantError string
	}{
		{dir, "", "", ""},
		{dir + ":Y:", "Y:", "", ""},
		{dir + ":y", "Y:", "", ""},
		{dir + `:Y:\`, "Y:", "", ""},
		{dir + `:C:\work\proj`, "", `C:\work\proj`, ""},
		{dir + `:C:\work\proj\`, "", `C:\work\proj`, ""},
		{dir + `:C:\My Files`, "", `C:\My Files`, ""},
		{dir + ":C:", "", "", "reserved"},
		{dir + `:relative\path`, "", "", "not a drive letter"},
		{dir + `:C:\a&calc`, "", "", "not a drive letter"},
		{dir + `:C:\%PATH%`, "", "", "not a drive letter"},
		{dir + `:C:\`, "", "", "reserved"},
		{filepath.Join(dir, "missing"), "", "", "no such file"},
		{"", "", "", "needs a folder"},
	}
	for _, c := range cases {
		got, err := Parse(c.arg, true)
		if c.wantError != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantError) {
				t.Errorf("Parse(%q) error = %v, want %q", c.arg, err, c.wantError)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q): %v", c.arg, err)
			continue
		}
		if got.Dir != real || got.Drive != c.drive || got.Path != c.path || !got.ReadOnly {
			t.Errorf("Parse(%q) = %+v", c.arg, got)
		}
	}
}

func TestParseRejectsAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(file, false); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Errorf("error = %v", err)
	}
}

func TestParseAllAssignsDrives(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	specs, err := ParseAll([]string{a, b + ":Z:"}, []string{c})
	if err != nil {
		t.Fatal(err)
	}
	// b took Z: explicitly, so a and c get Y: and X: in order.
	got := []string{specs[0].Drive, specs[1].Drive, specs[2].Drive}
	if strings.Join(got, ",") != "Y:,Z:,X:" {
		t.Errorf("drives = %v", got)
	}
	if specs[0].ReadOnly || !specs[2].ReadOnly {
		t.Errorf("read-only flags wrong: %+v", specs)
	}
	if _, err := ParseAll([]string{a + ":Q:", b + ":q"}, nil); err == nil {
		t.Error("two shares on one drive must fail")
	}
}

func serve(t *testing.T, spec Spec) State {
	t.Helper()
	s, err := New([]Spec{spec})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(s.Close)
	return s.State()
}

func do(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

// local rewrites the guest-side URL to the loopback listener the test can reach.
func local(st State, m Mount, name string) string {
	return "http://127.0.0.1:" + itoa(st.Port) + m.URLPath() + name
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestServerReadWrite(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := serve(t, Spec{Dir: dir, Drive: "Z:"})
	m := st.Shares[0]
	if code, body := do(t, "GET", local(st, m, "hello.txt"), ""); code != 200 || body != "hi" {
		t.Errorf("GET = %d %q", code, body)
	}
	if code, _ := do(t, "PUT", local(st, m, "new.txt"), "written"); code != 201 {
		t.Errorf("PUT = %d", code)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "new.txt")); string(data) != "written" {
		t.Errorf("file on disk = %q", data)
	}
	if code, _ := do(t, "GET", "http://127.0.0.1:"+itoa(st.Port)+"/wrongtoken/hello.txt", ""); code != 404 {
		t.Errorf("wrong token = %d, want 404", code)
	}
	if code, _ := do(t, "GET", "http://127.0.0.1:"+itoa(st.Port)+"/hello.txt", ""); code != 404 {
		t.Errorf("no token = %d, want 404", code)
	}
}

func TestServerReadOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := serve(t, Spec{Dir: dir, Drive: "Z:", ReadOnly: true})
	m := st.Shares[0]
	if code, body := do(t, "GET", local(st, m, "hello.txt"), ""); code != 200 || body != "hi" {
		t.Errorf("GET = %d %q", code, body)
	}
	if code, _ := do(t, "PROPFIND", local(st, m, ""), ""); code != 207 {
		t.Errorf("PROPFIND = %d", code)
	}
	for _, method := range []string{"PUT", "DELETE", "MKCOL", "MOVE", "COPY", "PROPPATCH", "LOCK"} {
		if code, _ := do(t, method, local(st, m, "hello.txt"), "x"); code != 403 {
			t.Errorf("%s on a read-only share = %d, want 403", method, code)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "hello.txt")); string(data) != "hi" {
		t.Errorf("read-only file changed: %q", data)
	}
}

func TestServerStaysInsideTheFolder(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	st := serve(t, Spec{Dir: dir, Drive: "Z:"})
	m := st.Shares[0]
	if code, body := do(t, "GET", local(st, m, "link/secret.txt"), ""); code == 200 || strings.Contains(body, "secret") {
		t.Errorf("symlink escape served the outside file: %d %q", code, body)
	}
	if code, _ := do(t, "GET", local(st, m, "../secret.txt"), ""); code == 200 {
		t.Errorf("dot-dot escape = %d", code)
	}
	if code, _ := do(t, "PUT", local(st, m, "link/pwn.txt"), "x"); code == 201 {
		t.Error("write through a symlink escaped the folder")
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.txt")); err == nil {
		t.Error("file was created outside the share")
	}
}

func TestServerBindsLoopbackOnly(t *testing.T) {
	s, err := New([]Spec{{Dir: t.TempDir(), Drive: "Z:"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if addr := s.ln.Addr().String(); !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Errorf("listens on %s", addr)
	}
}

func TestSame(t *testing.T) {
	a := Spec{Dir: "/a", Drive: "Z:"}
	b := Spec{Dir: "/b", Drive: "Y:", ReadOnly: true}
	if !Same([]Spec{a, b}, []Spec{b, a}) {
		t.Error("order must not matter")
	}
	if Same([]Spec{a}, []Spec{a, b}) || Same([]Spec{a, a}, []Spec{a, b}) || Same([]Spec{a}, []Spec{{Dir: "/a", Drive: "Z:", ReadOnly: true}}) {
		t.Error("different shares reported as the same")
	}
}

func TestServerKeepsBackslashesInNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "b"), []byte("nested"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, `a\b`), []byte("literal"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := serve(t, Spec{Dir: dir, Drive: "Z:"})
	m := st.Shares[0]
	if _, body := do(t, "GET", local(st, m, "a%5Cb"), ""); body != "literal" {
		t.Errorf("a\\b served %q, want the file literally named that", body)
	}
	if _, body := do(t, "GET", local(st, m, "a/b"), ""); body != "nested" {
		t.Errorf("a/b served %q", body)
	}
}

func TestServerListsAFolderWithANamedPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skipf("no named pipes here: %v", err)
	}
	st := serve(t, Spec{Dir: dir, Drive: "Z:", ReadOnly: true})
	done := make(chan int, 1)
	go func() {
		code, _ := do(t, "PROPFIND", local(st, st.Shares[0], ""), "")
		done <- code
	}()
	select {
	case code := <-done:
		if code != 207 {
			t.Errorf("PROPFIND = %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listing hangs on a named pipe")
	}
}

func TestParseResolvesSymlinksBeforeDotDot(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "real", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "real", "deep"), filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	spec, err := Parse(base+"/link/..", false)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(base, "real"))
	if spec.Dir != want {
		t.Errorf("link/.. shares %s, want %s (the symlink target's parent, not %s)", spec.Dir, want, base)
	}
}

func TestServerMoveNeverLosesTheDestination(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "final.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := serve(t, Spec{Dir: dir, Drive: "Z:"})
	m := st.Shares[0]
	move := func(from, to string) int {
		req, _ := http.NewRequest("MOVE", local(st, m, from), nil)
		req.Header.Set("Destination", local(st, m, to))
		req.Header.Set("Overwrite", "T")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	// A retried move: draft.txt is already gone.
	if code := move("draft.txt", "final.txt"); code != 404 {
		t.Errorf("retried MOVE = %d, want 404", code)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "final.txt")); string(data) != "kept" {
		t.Errorf("destination lost: %q", data)
	}
	// A case-only rename: on a case-insensitive disk both names are one file.
	if _, err := os.Stat(filepath.Join(dir, "FINAL.TXT")); err == nil {
		if code := move("final.txt", "FINAL.TXT"); code != 204 {
			t.Errorf("case-only MOVE = %d", code)
		}
		if data, _ := os.ReadFile(filepath.Join(dir, "FINAL.TXT")); string(data) != "kept" {
			t.Errorf("file lost by a case-only rename: %q", data)
		}
	}
}

func TestServerCapsXMLBodies(t *testing.T) {
	st := serve(t, Spec{Dir: t.TempDir(), Drive: "Z:"})
	big := strings.Repeat("x", maxXMLBody+1024)
	if code, _ := do(t, "PROPFIND", local(st, st.Shares[0], ""), big); code < 400 {
		t.Errorf("oversized PROPFIND = %d", code)
	}
}
