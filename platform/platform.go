package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/db"
)

const (
	KindCTFd = "ctfd"
	KindRCTF = "rctf"

	AuthPassword = "password"
	AuthToken    = "token"

	MaxPlatformFileBytes = 8 << 20
	MaxPageBytes         = 2 << 20
	MaxPageTextChars     = 60000
)

var (
	ErrAuth         = errors.New("platform authentication failed")
	ErrRemoteNotFnd = errors.New("remote item not found")
)

type Credentials struct {
	AuthMode string
	Username string
	Secret   string
}

// Challenge is one challenge as reported by a remote platform.
type Challenge struct {
	RemoteID       string            `json:"remote_id"`
	Title          string            `json:"title"`
	Category       string            `json:"category"`
	Difficulty     string            `json:"difficulty"`
	Description    string            `json:"description"`
	Value          int               `json:"value"`
	RemoteURL      string            `json:"remote_url"`
	ConnectionInfo string            `json:"connection_info"`
	Files          []db.PlatformFile `json:"files"`
	Solved         bool              `json:"solved"`
	Raw            json.RawMessage   `json:"-"`
}

type Link struct {
	Text string `json:"text"`
	Path string `json:"path"`
	URL  string `json:"url"`
}

type Page struct {
	URL    string `json:"url"`
	Path   string `json:"path"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	Links  []Link `json:"links"`
	Status int    `json:"status"`
}

// NormalizeBaseURL validates and canonicalizes a platform base URL. It rejects
// credentials in the URL and link-local/metadata targets while allowing
// loopback and private hosts for self-hosted platforms and local tests.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("base_url is required")
	}
	if len(raw) > 500 {
		return "", errors.New("base_url exceeds 500 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("base_url must be a valid http:// or https:// URL")
	}
	if u.User != nil {
		return "", errors.New("base_url must not contain embedded credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("base_url must not contain a query or fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", errors.New("base_url must include a host")
	}
	if host == "metadata.google.internal" || host == "metadata" {
		return "", errors.New("base_url host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return "", errors.New("base_url must not target link-local, multicast, or unspecified addresses")
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

func (c *Challenge) normalize(base *url.URL) {
	if c.Files == nil {
		c.Files = []db.PlatformFile{}
	}
	for i := range c.Files {
		resolved := resolveAgainst(base, c.Files[i].URL)
		if resolved != "" {
			c.Files[i].URL = resolved
		}
		if c.Files[i].Name == "" {
			c.Files[i].Name = fileNameFromURL(c.Files[i].URL, fmt.Sprintf("file-%d", i+1))
		}
	}
}

func resolveAgainst(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	if u.Scheme == "" && u.Host == "" {
		u = base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

func fileNameFromURL(raw, fallback string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return fallback
	}
	base := path.Base(u.Path)
	if decoded, derr := url.PathUnescape(base); derr == nil {
		base = decoded
	}
	base = sanitizeFileName(base)
	if base == "" || base == "." || base == ".." {
		return fallback
	}
	return base
}

func sanitizeFileName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-', r == ' ', r == '+', r == '(', r == ')':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ".")
	if len(out) > 120 {
		ext := path.Ext(out)
		if len(ext) > 12 {
			ext = ""
		}
		out = out[:120-len(ext)] + ext
	}
	return out
}

// storedCookie is the serializable form of a cookie kept in the platform row.
type storedCookie struct {
	Name    string    `json:"name"`
	Value   string    `json:"value"`
	Path    string    `json:"path"`
	Secure  bool      `json:"secure"`
	Expires time.Time `json:"expires,omitempty"`
}

func marshalCookies(jar http.CookieJar, base *url.URL) (string, error) {
	cookies := jar.Cookies(base)
	if len(cookies) == 0 {
		return "", nil
	}
	out := make([]storedCookie, 0, len(cookies))
	for _, ck := range cookies {
		out = append(out, storedCookie{Name: ck.Name, Value: ck.Value, Path: ck.Path, Secure: ck.Secure, Expires: ck.Expires})
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func restoreCookies(jar http.CookieJar, base *url.URL, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var stored []storedCookie
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return errors.New("stored session cookies are corrupt")
	}
	cookies := make([]*http.Cookie, 0, len(stored))
	for _, ck := range stored {
		cookies = append(cookies, &http.Cookie{
			Name: ck.Name, Value: ck.Value, Path: ck.Path, Secure: ck.Secure, Expires: ck.Expires,
		})
	}
	jar.SetCookies(base, cookies)
	return nil
}

// client is one authenticated HTTP session against a platform.
type client struct {
	base   *url.URL
	kind   string
	hc     *http.Client
	jar    http.CookieJar
	token  string // CTFd API token, rCTF team token, or custom platform token
	nonce  string // CTFd CSRF nonce or custom CSRF token
	custom *AdapterConfig
}

func newHTTPClient(base *url.URL) (*http.Client, http.CookieJar, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, nil, err
	}
	hc := &http.Client{
		Jar:     jar,
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if !strings.EqualFold(req.URL.Hostname(), base.Hostname()) {
				return errors.New("platform redirected to a different host")
			}
			return nil
		},
	}
	return hc, jar, nil
}

func (c *client) resolve(target string) (*url.URL, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		target = "/"
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, errors.New("invalid platform URL")
	}
	if !u.IsAbs() {
		u = c.base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("platform URL must be http(s)")
	}
	if !strings.EqualFold(u.Hostname(), c.base.Hostname()) {
		return nil, errors.New("platform URL must stay on the platform host")
	}
	return u, nil
}

func (c *client) request(ctx context.Context, method, target string, headers map[string]string, body io.Reader, contentType string, maxBytes int64) (int, http.Header, []byte, error) {
	u, err := c.resolve(target)
	if err != nil {
		return 0, nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("User-Agent", "Flagstone-CTF/3.0")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.kind == KindCTFd && c.token != "" {
		req.Header.Set("Authorization", "Token "+c.token)
	}
	if c.kind == KindCTFd && c.nonce != "" {
		req.Header.Set("CSRF-Token", c.nonce)
	}
	if c.kind == KindCustom && c.custom != nil && c.token != "" {
		req.Header.Set(c.custom.TokenHeader, c.custom.TokenPrefix+c.token)
	}
	if c.kind == KindCustom && c.custom != nil && c.custom.CSRFHeader != "" && c.nonce != "" {
		req.Header.Set(c.custom.CSRFHeader, c.nonce)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	if int64(len(raw)) > maxBytes {
		return resp.StatusCode, resp.Header, raw[:maxBytes], fmt.Errorf("platform response exceeds %d bytes", maxBytes)
	}
	return resp.StatusCode, resp.Header, raw, nil
}

func (c *client) jsonRequest(ctx context.Context, method, target string, payload any, maxBytes int64) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = strings.NewReader(string(raw))
	}
	status, _, raw, err := c.request(ctx, method, target, nil, body, "application/json", maxBytes)
	return status, raw, err
}

func authStatusError(status int, what string) error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: %s returned HTTP %d; reconnect the platform", ErrAuth, what, status)
	}
	return nil
}

var (
	reTitle      = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reScripts    = regexp.MustCompile(`(?is)<(script|style|noscript|svg|template)[^>]*>.*?</\s*(?:script|style|noscript|svg|template)>`)
	reComments   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reLinkTag    = regexp.MustCompile(`(?is)<a\b([^>]*)>(.*?)</a>`)
	reHrefAttr   = regexp.MustCompile(`(?is)href\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reBlockTag   = regexp.MustCompile(`(?i)</?\s*(?:p|div|br|li|tr|h[1-6]|section|article|header|footer|nav|main|aside|pre|ul|ol|table|form|hr|dt|dd)\b[^>]*>`)
	reTags       = regexp.MustCompile(`(?s)<[^>]+>`)
	reInlineWS   = regexp.MustCompile(`[ \t\f\v\r]+`)
	reBlankLines = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)+`)
	reNonceInput = regexp.MustCompile(`(?is)name\s*=\s*["']nonce["'][^>]*value\s*=\s*["']([^"']+)["']`)
	reNonceMeta  = regexp.MustCompile(`(?is)csrf[-_]?token["']?\s*(?:content\s*=\s*["']([^"']+)["']|[:=]\s*["']([^"']+)["'])`)
	reNonceJS    = regexp.MustCompile(`(?is)csrfNonce["']?\s*[:=]\s*["']([^"']+)["']`)
	reInputTag   = regexp.MustCompile(`(?is)<input\b[^>]*>`)
	reTokenName  = regexp.MustCompile(`(?i)(csrf|nonce|authenticity|__requestverification|token)`)
)

func inputAttr(tag, name string) string {
	re := regexp.MustCompile(`(?is)(?:^|\s)` + regexp.QuoteMeta(name) + `\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	m := re.FindStringSubmatch(tag)
	if len(m) == 0 {
		return ""
	}
	for _, v := range m[1:] {
		if v != "" {
			return strings.TrimSpace(html.UnescapeString(v))
		}
	}
	return ""
}

// extractLoginCSRF returns the actual form field name and value for a login
// CSRF token. When configured is non-empty it is preferred; otherwise common
// hidden input names are auto-detected so arbitrary platforms can be connected
// without adjusting csrf_field.
func extractLoginCSRF(page, configured string) (field, value string) {
	var fallbackField, fallbackValue string
	for _, tag := range reInputTag.FindAllString(page, 200) {
		name := inputAttr(tag, "name")
		if name == "" {
			continue
		}
		val := inputAttr(tag, "value")
		if val == "" {
			continue
		}
		if configured != "" && strings.EqualFold(name, configured) {
			return name, val
		}
		if configured == "" && reTokenName.MatchString(name) {
			if strings.EqualFold(name, "nonce") {
				return name, val
			}
			if fallbackField == "" {
				fallbackField, fallbackValue = name, val
			}
		}
	}
	if fallbackField != "" {
		return fallbackField, fallbackValue
	}
	if v := extractNonce(page); v != "" {
		if configured != "" {
			return configured, v
		}
		return "csrf_token", v
	}
	return "", ""
}

func extractNonce(page string) string {
	if m := reNonceInput.FindStringSubmatch(page); len(m) > 1 {
		return strings.TrimSpace(html.UnescapeString(m[1]))
	}
	if m := reNonceMeta.FindStringSubmatch(page); len(m) > 0 {
		for _, v := range m[1:] {
			if v = strings.TrimSpace(html.UnescapeString(v)); v != "" {
				return v
			}
		}
	}
	if m := reNonceJS.FindStringSubmatch(page); len(m) > 1 {
		return strings.TrimSpace(html.UnescapeString(m[1]))
	}
	// Generic hidden CSRF input fallback (csrf_token, _csrf, _token, etc.).
	for _, tag := range reInputTag.FindAllString(page, 200) {
		name := inputAttr(tag, "name")
		if name == "" || !reTokenName.MatchString(name) {
			continue
		}
		if val := inputAttr(tag, "value"); val != "" {
			return val
		}
	}
	return ""
}

func htmlToText(doc string) string {
	doc = reComments.ReplaceAllString(doc, " ")
	doc = reScripts.ReplaceAllString(doc, " ")
	doc = reBlockTag.ReplaceAllString(doc, "\n")
	doc = reTags.ReplaceAllString(doc, " ")
	doc = html.UnescapeString(doc)
	doc = reInlineWS.ReplaceAllString(doc, " ")
	lines := strings.Split(doc, "\n")
	clean := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			clean = append(clean, line)
		}
	}
	out := strings.Join(clean, "\n")
	out = reBlankLines.ReplaceAllString(out, "\n\n")
	out = strings.TrimSpace(out)
	if len(out) > MaxPageTextChars {
		out = out[:MaxPageTextChars] + "\n…[truncated]"
	}
	return out
}

func parsePage(base *url.URL, pageURL string, raw []byte, status int) Page {
	doc := string(raw)
	page := Page{URL: pageURL, Path: relativePath(base, pageURL), Status: status, Links: []Link{}}
	if m := reTitle.FindStringSubmatch(doc); len(m) > 1 {
		page.Title = strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(m[1], " ")))
	}
	cleaned := reComments.ReplaceAllString(doc, " ")
	cleaned = reScripts.ReplaceAllString(cleaned, " ")
	seen := map[string]bool{}
	for _, m := range reLinkTag.FindAllStringSubmatch(cleaned, 400) {
		attrs, inner := m[1], m[2]
		hm := reHrefAttr.FindStringSubmatch(attrs)
		if len(hm) == 0 {
			continue
		}
		href := strings.TrimSpace(hm[1] + hm[2])
		if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "javascript:") || strings.HasPrefix(href, "mailto:") {
			continue
		}
		resolved, err := url.Parse(href)
		if err != nil {
			continue
		}
		resolved = base.ResolveReference(resolved)
		if resolved.Scheme != "http" && resolved.Scheme != "https" {
			continue
		}
		if !strings.EqualFold(resolved.Hostname(), base.Hostname()) {
			continue
		}
		rel := relativePath(base, resolved.String())
		if seen[rel] {
			continue
		}
		seen[rel] = true
		text := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(inner, " ")))
		if len([]rune(text)) > 120 {
			text = string([]rune(text)[:120]) + "…"
		}
		page.Links = append(page.Links, Link{Text: text, Path: rel, URL: resolved.String()})
		if len(page.Links) >= 150 {
			break
		}
	}
	sort.SliceStable(page.Links, func(i, j int) bool { return page.Links[i].Path < page.Links[j].Path })
	page.Text = htmlToText(doc)
	return page
}

// relativePath turns a same-origin URL into a path (plus query) usable in the
// browser bar and as a Browse input.
func relativePath(base *url.URL, raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	prefix := strings.TrimRight(base.Path, "/")
	p := u.Path
	if p == "" {
		p = "/"
	}
	if prefix != "" && strings.HasPrefix(p, prefix) {
		p = strings.TrimPrefix(p, prefix)
		if p == "" {
			p = "/"
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return p
}

// fetchPage loads one same-origin HTML page through the authenticated session.
func (c *client) fetchPage(ctx context.Context, p string) (Page, error) {
	status, hdr, raw, err := c.request(ctx, http.MethodGet, p, nil, nil, "", MaxPageBytes)
	if err != nil {
		return Page{}, err
	}
	if err := authStatusError(status, "page"); err != nil {
		return Page{}, err
	}
	if status < 200 || status >= 400 {
		return Page{}, fmt.Errorf("platform page returned HTTP %d", status)
	}
	ct := strings.ToLower(hdr.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "text") {
		return Page{}, fmt.Errorf("page is not HTML/text (%s)", ct)
	}
	u, err := c.resolve(p)
	if err != nil {
		return Page{}, err
	}
	return parsePage(c.base, u.String(), raw, status), nil
}

// download fetches one file (same-origin) with a hard size cap.
func (c *client) download(ctx context.Context, target string) ([]byte, string, error) {
	status, _, raw, err := c.request(ctx, http.MethodGet, target, nil, nil, "", MaxPlatformFileBytes)
	if err != nil {
		return nil, "", err
	}
	if err := authStatusError(status, "file download"); err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", fmt.Errorf("file download returned HTTP %d", status)
	}
	u, err := c.resolve(target)
	if err != nil {
		return nil, "", err
	}
	return raw, fileNameFromURL(u.String(), "download.bin"), nil
}
