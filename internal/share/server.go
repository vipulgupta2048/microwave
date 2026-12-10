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
		dav.ServeHTTP(w, r)
	})
}

// rootFS is a webdav.FileSystem confined to an os.Root: symlinks and ".."
// cannot reach outside the shared folder.
type rootFS struct{ root *os.Root }

func rel(name string) string {
	name = strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "/")
	if name == "" {
		return "."
	}
	return name
}

func (f rootFS) Mkdir(_ context.Context, name string, perm os.FileMode) error {
	return f.root.Mkdir(rel(name), perm)
}

func (f rootFS) OpenFile(_ context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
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
