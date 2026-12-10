//go:build live

package winiso

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

// TestLive asks the real Microsoft service for a link, proves it with a
// ranged GET of the first MiB, and never downloads the ISO.
// Run: go test -tags live -run TestLive -v ./internal/winiso
func TestLive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client := NewClient()
	link, err := client.Link(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := client.PublishedHash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, link.URL, nil)
	req.Header.Set("Range", "bytes=0-1048575")
	res, err := client.HTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	t.Logf("file=%s expires=%s published sha256=%s", link.FileName, link.Expires, hash)
	t.Logf("status=%d content-length=%d content-range=%s", res.StatusCode, res.ContentLength, res.Header.Get("Content-Range"))
	if res.StatusCode != http.StatusPartialContent {
		t.Fatalf("status %d", res.StatusCode)
	}
	n, err := io.Copy(io.Discard, res.Body)
	if err != nil || n != 1<<20 {
		t.Fatalf("read %d bytes of the first MiB: %v", n, err)
	}
}
