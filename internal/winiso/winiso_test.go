package winiso

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fakeMicrosoft replays recorded responses. Like the real service it
// rejects a link request whose session never went through the bot check.
func fakeMicrosoft(t *testing.T, skipCheck bool) (*Client, func() string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	record := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, name)
	}
	registered := map[string]bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("/tags", func(w http.ResponseWriter, r *http.Request) {
		record("tags")
		mu.Lock()
		defer mu.Unlock()
		registered[r.URL.Query().Get("session_id")] = !skipCheck
	})
	mux.HandleFunc("/fp/mdt.js", func(w http.ResponseWriter, r *http.Request) {
		record("mdt")
		w.Write([]byte(fixture(t, "mdt.js")))
	})
	mux.HandleFunc("/fp/", func(w http.ResponseWriter, r *http.Request) {
		record("reply")
		q := r.URL.Query()
		if q.Get("w") != "8DF56CF70E099C0" || q.Get("rticks") != "1796915306188" {
			http.Error(w, "bad reply", http.StatusBadRequest)
		}
	})
	mux.HandleFunc("/api/getskuinformationbyproductedition", func(w http.ResponseWriter, r *http.Request) {
		record("sku")
		if r.URL.Query().Get("productEditionId") != "3816" {
			http.Error(w, "wrong edition", http.StatusBadRequest)
		}
		w.Write([]byte(fixture(t, "skus.json")))
	})
	mux.HandleFunc("/api/GetProductDownloadLinksBySku", func(w http.ResponseWriter, r *http.Request) {
		record("link")
		if r.Header.Get("Referer") == "" || r.URL.Query().Get("SKU") != "27162" {
			http.Error(w, "bad link request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		ok := registered[r.URL.Query().Get("sessionID")]
		mu.Unlock()
		if !ok {
			w.Write([]byte(`{"Errors":[{"Key":"ErrorSettings.SentinelReject","Value":"Sentinel marked this request as rejected.","Type":8}]}`))
			return
		}
		w.Write([]byte(fixture(t, "links.json")))
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(fixture(t, "hashpage.html")))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &Client{
		HTTP:        server.Client(),
		Tags:        server.URL + "/tags",
		Fingerprint: server.URL + "/fp/",
		Connector:   server.URL + "/api",
		HashPage:    server.URL + "/page",
		NewSession:  func() string { return "11111111-2222-4333-8444-555555555555" },
	}, func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(calls, ",")
	}
}

func TestLinkFollowsTheRecordedSequence(t *testing.T) {
	client, calls := fakeMicrosoft(t, false)
	link, err := client.Link(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "tags,mdt,reply,sku,link" {
		t.Fatalf("sequence %s", got)
	}
	if link.FileName != "Windows11_Client_arm64_en-us_26300_9457.iso" || !strings.HasPrefix(link.URL, "https://software.download.prss.microsoft.com/") {
		t.Fatalf("link %+v", link)
	}
	if link.Expires.IsZero() {
		t.Fatal("no expiry parsed")
	}
}

func TestSentinelRejectionIsReported(t *testing.T) {
	client, _ := fakeMicrosoft(t, true)
	_, err := client.Link(context.Background())
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("want ErrRejected, got %v", err)
	}
}

func TestPublishedHash(t *testing.T) {
	client, _ := fakeMicrosoft(t, false)
	got, err := client.PublishedHash(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "8992f2d2cfd2fa647e579e9eb31fc21f34da8333c29b6170fde17d2ed6623e9c" {
		t.Fatalf("hash %s", got)
	}
}

func TestPublishedHashNeverBorrowsAnotherRow(t *testing.T) {
	page := `<tr><td>Arabic  64-bit</td><td>` + strings.Repeat("A", 64) + `</td></tr>`
	if _, err := parsePublishedHash(page); err == nil {
		t.Fatal("matched a row that is not English")
	}
}

func TestLinkFromRefusesForeignHostsAndNonISOs(t *testing.T) {
	for _, raw := range []string{
		"http://software.download.prss.microsoft.com/a.iso",
		"https://evil.example.com/a.iso",
		"https://software.download.prss.microsoft.com.evil.com/a.iso",
		"https://software.download.prss.microsoft.com/a.exe",
	} {
		if _, err := linkFrom(raw, time.Time{}); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestSessionIDIsV4UUID(t *testing.T) {
	id := newSessionID()
	if len(id) != 36 || id[14] != '4' || !strings.ContainsRune("89ab", rune(id[19])) {
		t.Fatalf("bad uuid %s", id)
	}
}

func TestLinkRefusesAnExpiredURL(t *testing.T) {
	_, err := linkFrom("https://software.download.prss.microsoft.com/a.iso", time.Now().Add(-time.Minute))
	if err == nil {
		t.Fatal("accepted an expired link")
	}
}

func TestValidationContainerErrorsAreReported(t *testing.T) {
	body := []byte(`{"ValidationContainer":{"Errors":[{"Key":"x","Value":"not in your country","Type":1}]},"ProductDownloadOptions":[]}`)
	_, err := parseLink(body)
	if err == nil || !strings.Contains(err.Error(), "not in your country") {
		t.Fatalf("got %v", err)
	}
}

func TestRedirectsStayOnMicrosoftOverHTTPS(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://www.microsoft.com/x":   true,
		"http://www.microsoft.com/x":    false,
		"https://evil.example.com/x":    false,
		"https://microsoft.com.evil.io": false,
	} {
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		if err := microsoftOnly(req, nil); (err == nil) != ok {
			t.Errorf("%s: err=%v, want ok=%v", url, err, ok)
		}
	}
}

func TestServiceTextCannotCarryControlCharacters(t *testing.T) {
	err := firstError([]apiError{{Value: "bad\x1b[2Jnews"}})
	if strings.ContainsRune(err.Error(), 0x1b) {
		t.Fatalf("escape survived: %q", err)
	}
}
