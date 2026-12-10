package share

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/net/webdav"
)

// State is what the running server publishes to `up` and `status`
// (run/share.json, 0600). Token is the secret URL segment of each share.
type State struct {
	Port   int     `json:"port"`
	Shares []Mount `json:"shares"`
}

// Mount is a Spec plus the secret path segment that reaches it.
type Mount struct {
	Spec
	Token string `json:"token"`
}

// URLPath is the share URL path on the host server.
func (m Mount) URLPath() string { return "/" + m.Token + "/" }

// hostAlias is the host's loopback as the guest sees it under user-mode
// networking.
const hostAlias = "10.0.2.2"

// URL is the share's WebDAV URL as the guest reaches it.
func (s State) URL(m Mount) string {
	return fmt.Sprintf("http://%s:%d%s", hostAlias, s.Port, m.URLPath())
}

func newToken() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("random share token: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// readOnlyMethods is every method a read-only share answers; WebDAV LOCK is
// refused because a lock only exists to write.
var readOnlyMethods = map[string]bool{
	http.MethodOptions: true, http.MethodGet: true, http.MethodHead: true, "PROPFIND": true,
}

// Server serves every share over WebDAV on 127.0.0.1 only.
type Server struct {
	state State
	http  *http.Server
	ln    net.Listener
	roots []*os.Root
}

// New binds 127.0.0.1:0 and prepares the handlers; call Serve to run it.
func New(specs []Spec) (*Server, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for shares: %w", err)
	}
	s := &Server{ln: ln}
	mux := http.NewServeMux()
	s.state.Port = ln.Addr().(*net.TCPAddr).Port
	for _, spec := range specs {
		token, err := newToken()
		if err != nil {
			s.Close()
			return nil, err
		}
		root, err := os.OpenRoot(spec.Dir)
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("open share %s: %w", spec.Dir, err)
		}
		s.roots = append(s.roots, root)
		m := Mount{Spec: spec, Token: token}
		s.state.Shares = append(s.state.Shares, m)
		mux.Handle(m.URLPath(), handler(m, root))
	}
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return s, nil
}

// State is the port and secret paths; valid right after New.
func (s *Server) State() State { return s.state }

// Serve blocks until Close.
func (s *Server) Serve() error {
	err := s.http.Serve(s.ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close stops the server and releases the folders.
func (s *Server) Close() {
	if s.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.http.Shutdown(ctx)
	}
	_ = s.ln.Close()
	for _, r := range s.roots {
		_ = r.Close()
	}
}

func handler(m Mount, root *os.Root) http.Handler {
	var fsys webdav.FileSystem = rootFS{root: root}
	if m.ReadOnly {
		fsys = readOnlyFS{fsys}
	}
	dav := &webdav.Handler{Prefix: strings.TrimSuffix(m.URLPath(), "/"), FileSystem: fsys, LockSystem: webdav.NewMemLS()}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.ReadOnly && !readOnlyMethods[r.Method] {
			http.Error(w, "read-only share", http.StatusForbidden)
			return
		}
		// XML bodies are small; file bodies (PUT) stream unbounded.
		if r.Method == "PROPFIND" || r.Method == "PROPPATCH" || r.Method == "LOCK" {
			r.Body = http.MaxBytesReader(w, r.Body, maxXMLBody)
		}
		if r.Method == "MOVE" && guardMove(w, r, dav.Prefix, root) {
			return
		}
		dav.ServeHTTP(w, r)
	})
}

// maxXMLBody caps PROPFIND, PROPPATCH and LOCK bodies, which the WebDAV
// library reads into memory.
const maxXMLBody = 1 << 20

// guardMove covers two MOVE cases where the library deletes the destination
// first and would lose data: a retried move whose source is already gone
// (answered 404 instead of deleting the destination), and a rename that only
// changes case on a case-insensitive disk, where source and destination are
// the same file (renamed directly). It reports whether it answered.
func guardMove(w http.ResponseWriter, r *http.Request, prefix string, root *os.Root) bool {
	src := rel(strings.TrimPrefix(r.URL.Path, prefix))
	srcInfo, err := root.Stat(src)
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "source not found", http.StatusNotFound)
		return true
	}
	dest, err := url.Parse(r.Header.Get("Destination"))
	if err != nil || !strings.HasPrefix(dest.Path, prefix+"/") {
		return false // the library rejects it
	}
	dst := rel(strings.TrimPrefix(dest.Path, prefix))
	dstInfo, err := root.Stat(dst)
	if srcInfo == nil || err != nil || src == dst || src == "." || !os.SameFile(srcInfo, dstInfo) {
		return false
	}
	if err := root.Rename(src, dst); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return true
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}

// rootFS is a webdav.FileSystem confined to an os.Root: symlinks and ".."
// cannot reach outside the shared folder.
type rootFS struct{ root *os.Root }

// rel turns a WebDAV path into one relative to the share root. A backslash is
// a legal character in a Mac file name, so it is kept as one.
func rel(name string) string {
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		return "."
	}
	return name
}

func (f rootFS) Mkdir(_ context.Context, name string, perm os.FileMode) error {
	return f.root.Mkdir(rel(name), perm)
}

func (f rootFS) OpenFile(_ context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	// Opening a named pipe or device blocks (a listing would hang on it), so
	// only regular files and folders are ever opened.
	if info, err := f.root.Stat(rel(name)); err == nil && !info.Mode().IsRegular() && !info.IsDir() {
		return nil, fmt.Errorf("%s is not a regular file or folder: %w", name, fs.ErrPermission)
	}
	file, err := f.root.OpenFile(rel(name), flag, perm)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (f rootFS) RemoveAll(_ context.Context, name string) error {
	n := rel(name)
	if n == "." {
		return errors.New("refusing to remove the share root")
	}
	return f.root.RemoveAll(n)
}

func (f rootFS) Rename(_ context.Context, oldName, newName string) error {
	if rel(oldName) == "." {
		return errors.New("refusing to move the share root")
	}
	return f.root.Rename(rel(oldName), rel(newName))
}

func (f rootFS) Stat(_ context.Context, name string) (os.FileInfo, error) {
	return f.root.Stat(rel(name))
}

// readOnlyFS refuses writes even if a request slips past the method check.
type readOnlyFS struct{ webdav.FileSystem }

var errReadOnly = fmt.Errorf("read-only share: %w", fs.ErrPermission)

func (readOnlyFS) Mkdir(context.Context, string, os.FileMode) error { return errReadOnly }
func (readOnlyFS) RemoveAll(context.Context, string) error          { return errReadOnly }
func (readOnlyFS) Rename(context.Context, string, string) error     { return errReadOnly }

func (r readOnlyFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, errReadOnly
	}
	return r.FileSystem.OpenFile(ctx, name, flag, perm)
}
