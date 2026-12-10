// Package winiso asks Microsoft's own download service for the current
// Windows 11 ARM64 ISO link, the way the download page does in a browser,
// and reads the SHA256 Microsoft publishes for it. It never downloads the
// ISO; internal/image does that and verifies it.
//
// The request sequence follows Fido (github.com/pbatard/Fido, GPLv3; only
// the public protocol is used here, no code): a fresh session id is
// registered with Microsoft's bot check (vlscppe + ov-df), then the SKU
// list and the link are requested with that id.
package winiso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Values the download page itself uses (public, constant in Fido since 2023).
const (
	orgID        = "y6jn8c31"
	profileID    = "606624d44113"
	instanceID   = "560dc9f3-1aa5-4a2f-b63c-9e18f8d0e175"
	locale       = "en-US"
	referer      = "https://www.microsoft.com/software-download/windows11"
	hashPageURL  = "https://www.microsoft.com/en-us/software-download/windows11ARM64"
	hashRowLabel = "English"

	// 3816 is "Windows 11 Home/Pro/Edu" ARM64 (3813 is x64; Microsoft does
	// not treat ARM64 as an architecture of one edition).
	editionARM64 = "3816"
	skuLanguage  = "English"

	// maxBody bounds every response; the largest is the ~140 KB hash page.
	maxBody = 4 << 20
	// downloadType 2 is ARM64 in ProductDownloadOptions.
	downloadTypeARM64 = 2
	// A browser-like agent: the hash page is behind Akamai.
	userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
)

// ErrRejected means Microsoft's bot check refused the request (Sentinel or
// error 715-123130); trying again from the same address will not help.
var ErrRejected = errors.New("microsoft rejected the request")

// Link is one fresh, session-scoped (24 h) ISO download link.
type Link struct {
	URL      string
	FileName string
	Expires  time.Time
}

// Client holds the endpoints so tests can point it at a fake server.
type Client struct {
	HTTP        *http.Client
	Tags        string // vlscppe.microsoft.com/tags
	Fingerprint string // ov-df.microsoft.com
	Connector   string // .../software-download-connector/api
	HashPage    string
	NewSession  func() string
}

// NewClient talks to Microsoft with a hard timeout per request.
func NewClient() *Client {
	return &Client{
		HTTP:        &http.Client{Timeout: 20 * time.Second, CheckRedirect: microsoftOnly},
		Tags:        "https://vlscppe.microsoft.com/tags",
		Fingerprint: "https://ov-df.microsoft.com/",
		Connector:   "https://www.microsoft.com/software-download-connector/api",
		HashPage:    hashPageURL,
		NewSession:  newSessionID,
	}
}

// microsoftOnly refuses a redirect that leaves https or Microsoft, so a
// published hash can only come from Microsoft.
func microsoftOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" || !isMicrosoft(req.URL.Hostname()) {
		return fmt.Errorf("redirect to %s, not Microsoft", req.URL.Hostname())
	}
	return nil
}

func isMicrosoft(host string) bool {
	return strings.HasSuffix(host, ".microsoft.com")
}

// Link requests the English (United States) Windows 11 ARM64 ISO link.
func (c *Client) Link(ctx context.Context) (Link, error) {
	session := c.NewSession()
	if err := c.register(ctx, session); err != nil {
		return Link{}, err
	}
	sku, err := c.sku(ctx, session)
	if err != nil {
		return Link{}, err
	}
	return c.link(ctx, session, sku)
}

// PublishedHash reads the SHA256 Microsoft lists for the English ISO on the
// download page. It is lowercase hex.
func (c *Client) PublishedHash(ctx context.Context) (string, error) {
	body, err := c.get(ctx, c.HashPage, nil)
	if err != nil {
		return "", err
	}
	return parsePublishedHash(string(body))
}

var hashRow = regexp.MustCompile(`<td>\s*` + hashRowLabel + `\s+64-bit\s*</td>\s*<td>\s*([0-9A-Fa-f]{64})\s*</td>`)

func parsePublishedHash(page string) (string, error) {
	match := hashRow.FindStringSubmatch(page)
	if match == nil {
		return "", errors.New("hash table row for English not found on Microsoft's page")
	}
	return strings.ToLower(match[1]), nil
}

// register whitelists the session id with Microsoft's bot check. Without
// it the link request is answered "Sentinel marked this request as rejected".
func (c *Client) register(ctx context.Context, session string) error {
	if _, err := c.get(ctx, c.Tags+"?"+query("org_id", orgID, "session_id", session), nil); err != nil {
		return fmt.Errorf("bot check (tags): %w", err)
	}
	script, err := c.get(ctx, c.Fingerprint+"mdt.js?"+query("instanceId", instanceID, "PageId", "si", "session_id", session), nil)
	if err != nil {
		return fmt.Errorf("bot check (script): %w", err)
	}
	w, rticks, err := parseFingerprint(string(script))
	if err != nil {
		return err
	}
	reply := c.Fingerprint + "?" + query("session_id", session, "CustomerId", instanceID, "PageId", "si",
		"w", w, "mdt", strconv.FormatInt(time.Now().UnixMilli(), 10), "rticks", rticks)
	if _, err := c.get(ctx, reply, nil); err != nil {
		return fmt.Errorf("bot check (reply): %w", err)
	}
	return nil
}

var (
	fingerprintW      = regexp.MustCompile(`[?&]w=([A-F0-9]+)`)
	fingerprintRticks = regexp.MustCompile(`rticks="\+?(\d+)`)
)

func parseFingerprint(script string) (w, rticks string, err error) {
	wMatch := fingerprintW.FindStringSubmatch(script)
	rMatch := fingerprintRticks.FindStringSubmatch(script)
	if wMatch == nil || rMatch == nil {
		return "", "", errors.New("bot check script has an unexpected shape")
	}
	return wMatch[1], rMatch[1], nil
}

type apiError struct {
	Key, Value string
	Type       int
}

// validation is the envelope the service also reports errors in.
type validation struct {
	Errors []apiError
}

func (v validation) all(top []apiError) []apiError {
	return append(append([]apiError{}, top...), v.Errors...)
}

type skuResponse struct {
	Errors              []apiError
	ValidationContainer validation
	Skus                []struct{ ID, Language string }
}

type linkResponse struct {
	Errors                 []apiError
	ValidationContainer    validation
	ProductDownloadOptions []struct {
		URI          string `json:"Uri"`
		DownloadType int
	}
	DownloadExpirationDatetime time.Time
}

func (c *Client) sku(ctx context.Context, session string) (string, error) {
	endpoint := c.Connector + "/getskuinformationbyproductedition?" + query(
		"profile", profileID, "productEditionId", editionARM64, "SKU", "undefined",
		"friendlyFileName", "undefined", "Locale", locale, "sessionID", session)
	body, err := c.get(ctx, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("language list: %w", err)
	}
	return parseSKU(body)
}

func parseSKU(body []byte) (string, error) {
	var res skuResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return "", fmt.Errorf("language list is not JSON: %w", err)
	}
	if err := firstError(res.ValidationContainer.all(res.Errors)); err != nil {
		return "", err
	}
	for _, sku := range res.Skus {
		if sku.Language == skuLanguage {
			return sku.ID, nil
		}
	}
	return "", fmt.Errorf("no %q ISO in Microsoft's language list", skuLanguage)
}

func (c *Client) link(ctx context.Context, session, sku string) (Link, error) {
	endpoint := c.Connector + "/GetProductDownloadLinksBySku?" + query(
		"profile", profileID, "productEditionId", "undefined", "SKU", sku,
		"friendlyFileName", "undefined", "Locale", locale, "sessionID", session)
	body, err := c.get(ctx, endpoint, map[string]string{"Referer": referer})
	if err != nil {
		return Link{}, fmt.Errorf("download link: %w", err)
	}
	return parseLink(body)
}

func parseLink(body []byte) (Link, error) {
	var res linkResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return Link{}, fmt.Errorf("download link is not JSON: %w", err)
	}
	if err := firstError(res.ValidationContainer.all(res.Errors)); err != nil {
		return Link{}, err
	}
	for _, option := range res.ProductDownloadOptions {
		if option.DownloadType != downloadTypeARM64 {
			continue
		}
		return linkFrom(option.URI, res.DownloadExpirationDatetime)
	}
	return Link{}, errors.New("Microsoft returned no ARM64 ISO link")
}

// linkFrom accepts only an https link to an .iso on a Microsoft host.
func linkFrom(raw string, expires time.Time) (Link, error) {
	if !expires.IsZero() && time.Now().After(expires) {
		return Link{}, errors.New("Microsoft's link has already expired")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return Link{}, errors.New("Microsoft returned an unusable link")
	}
	if !isMicrosoft(u.Hostname()) {
		return Link{}, fmt.Errorf("download link points at %s, not Microsoft", u.Hostname())
	}
	name := u.Path[strings.LastIndex(u.Path, "/")+1:]
	if !strings.HasSuffix(strings.ToLower(name), ".iso") {
		return Link{}, errors.New("Microsoft's link is not an ISO")
	}
	return Link{URL: raw, FileName: printable(name), Expires: expires}, nil
}

func firstError(errs []apiError) error {
	if len(errs) == 0 {
		return nil
	}
	first := errs[0]
	if strings.Contains(first.Key, "Sentinel") || first.Type == 9 {
		return fmt.Errorf("%w: %s", ErrRejected, printable(first.Value))
	}
	return fmt.Errorf("microsoft: %s", printable(first.Value))
}

// printable drops control characters from text the service controls, so it
// cannot rewrite what the terminal shows.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func (c *Client) get(ctx context.Context, endpoint string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxBody))
}

// query builds a query string from key, value pairs.
func query(pairs ...string) string {
	values := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		values.Set(pairs[i], pairs[i+1])
	}
	return values.Encode()
}
