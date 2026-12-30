package solver

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Eliahhango/Flagstone/db"
)

const (
	MaxProbeHeaders   = 30
	MaxProbeHeaderVal = 1024
	MaxProbeBodyBytes = 32 << 10
	MaxProbeDataBytes = 16 << 10
	MaxProbeRespBytes = 128 << 10
	MaxTCPProbeBytes  = 64 << 10
)

var headerNameRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_` + "`" + `|~-]+$`)

var allowedProbeMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

func normalizeHTTPProbe(method string, headers map[string]string, body string) (string, map[string]string, string, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	if !allowedProbeMethods[method] {
		return "", nil, "", errors.New("http_probe method must be GET, POST, PUT, PATCH, DELETE, HEAD, or OPTIONS")
	}
	if len(headers) > MaxProbeHeaders {
		return "", nil, "", fmt.Errorf("http_probe allows at most %d headers", MaxProbeHeaders)
	}
	clean := map[string]string{}
	for k, v := range headers {
		name := strings.TrimSpace(k)
		if !headerNameRe.MatchString(name) || len(name) > 80 {
			return "", nil, "", fmt.Errorf("invalid http_probe header name %q", k)
		}
		lower := strings.ToLower(name)
		if lower == "host" || lower == "content-length" || lower == "transfer-encoding" {
			return "", nil, "", fmt.Errorf("header %q is managed by the client and cannot be set", name)
		}
		if len(v) > MaxProbeHeaderVal || strings.ContainsAny(v, "\r\n\x00") {
			return "", nil, "", fmt.Errorf("invalid value for http_probe header %q", name)
		}
		clean[name] = v
	}
	if len(body) > MaxProbeBodyBytes {
		return "", nil, "", fmt.Errorf("http_probe body exceeds %d bytes", MaxProbeBodyBytes)
	}
	if strings.ContainsRune(body, 0) {
		return "", nil, "", errors.New("http_probe body contains NUL bytes")
	}
	if len(clean) == 0 {
		clean = nil
	}
	return method, clean, body, nil
}

func normalizeTCPProbe(host string, port int, data string) (string, int, string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", 0, "", errors.New("tcp_probe requires host")
	}
	if len(host) > 253 || strings.ContainsAny(host, " \t\r\n/\\?#@") || strings.Contains(host, "://") {
		return "", 0, "", errors.New("tcp_probe host must be a hostname or IP address without scheme/path")
	}
	if port < 1 || port > 65535 {
		return "", 0, "", errors.New("tcp_probe port must be 1-65535")
	}
	if len(data) > MaxProbeDataBytes {
		return "", 0, "", fmt.Errorf("tcp_probe data exceeds %d bytes", MaxProbeDataBytes)
	}
	if strings.ContainsRune(data, 0) {
		return "", 0, "", errors.New("tcp_probe data contains NUL bytes")
	}
	return host, port, data, nil
}

func validateProbeURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("url is required")
	}
	if len(raw) > 2048 {
		return nil, errors.New("url exceeds 2048 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("url must be a valid http:// or https:// URL")
	}
	if u.User != nil {
		return nil, errors.New("url must not contain embedded credentials")
	}
	return u, nil
}

// executeHTTPProbe performs one bounded HTTP request for an approved plan.
func executeHTTPProbe(ctx context.Context, p plan) (string, error) {
	u, err := validateProbeURL(p.URL)
	if err != nil {
		return "", err
	}
	method, headers, body, err := normalizeHTTPProbe(p.Method, p.Headers, p.Body)
	if err != nil {
		return "", err
	}
	pctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			_, verr := validateProbeURL(req.URL.String())
			return verr
		},
	}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(pctx, method, u.String(), reader)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Flagstone-CTF/2.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxProbeRespBytes))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP %d %s\n", resp.StatusCode, resp.Status)
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := strings.Join(resp.Header.Values(k), ", ")
		if len(v) > 1024 {
			v = v[:1024] + "…"
		}
		fmt.Fprintf(&b, "%s: %s\n", k, v)
	}
	b.WriteString("\n")
	b.Write(rawBody)
	if len(rawBody) >= MaxProbeRespBytes {
		fmt.Fprintf(&b, "\n[response truncated at %d bytes]", MaxProbeRespBytes)
	}
	return b.String(), nil
}

// executeTCPProbe opens one bounded TCP connection, sends the approved data,
// and reads the response up to MaxTCPProbeBytes.
func executeTCPProbe(ctx context.Context, p plan) (string, error) {
	host, port, data, err := normalizeTCPProbe(p.Host, p.Port, p.Data)
	if err != nil {
		return "", err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	conn, err := dialer.DialContext(pctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	if data != "" {
		if _, err := io.WriteString(conn, data); err != nil {
			return "", fmt.Errorf("send failed: %w", err)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	raw, rerr := io.ReadAll(io.LimitReader(conn, MaxTCPProbeBytes))
	var b strings.Builder
	fmt.Fprintf(&b, "connected to %s; sent %d bytes; received %d bytes\n", addr, len(data), len(raw))
	if len(raw) > 0 {
		if utf8.Valid(raw) && !strings.ContainsRune(string(raw), 0) {
			b.Write(raw)
			if !strings.HasSuffix(string(raw), "\n") {
				b.WriteByte('\n')
			}
		} else {
			b.WriteString("hex: " + hex.EncodeToString(raw))
			b.WriteByte('\n')
		}
	}
	if rerr != nil {
		if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
			b.WriteString("[read timeout; partial response]\n")
		} else if rerr != io.EOF {
			fmt.Fprintf(&b, "[read error: %v]\n", rerr)
		}
	}
	return b.String(), nil
}

const (
	maxSessionRequests  = 20
	maxSessionExchanges = 50
	maxSessionRespBytes = 16 << 10
)

func normalizeHTTPSessionPlan(p *plan) error {
	urls := make([]string, 0, len(p.Urls)+1)
	for _, raw := range p.Urls {
		raw = strings.TrimSpace(raw)
		if raw != "" {
			urls = append(urls, raw)
		}
	}
	if len(urls) == 0 && strings.TrimSpace(p.URL) != "" {
		urls = append(urls, strings.TrimSpace(p.URL))
	}
	if len(urls) == 0 {
		return errors.New("http_session requires url or urls")
	}
	if len(urls) > maxSessionRequests {
		return fmt.Errorf("http_session allows at most %d requests", maxSessionRequests)
	}
	for _, raw := range urls {
		if _, err := validateProbeURL(raw); err != nil {
			return err
		}
	}
	method, headers, body, err := normalizeHTTPProbe(p.Method, p.Headers, p.Body)
	if err != nil {
		return err
	}
	p.Urls, p.URL, p.Method, p.Headers, p.Body = urls, urls[0], method, headers, body
	return nil
}

func normalizeTCPSessionPlan(p *plan) error {
	host, port, data, err := normalizeTCPProbe(p.Host, p.Port, p.Data)
	if err != nil {
		return err
	}
	p.Host, p.Port, p.Data = host, port, data
	framing := strings.ToLower(strings.TrimSpace(p.Framing))
	switch framing {
	case "", "none":
		framing = "none"
	case "line", "newline":
		framing = "line"
	case "length4", "len4", "pwntools":
		framing = "length4"
	default:
		return errors.New("tcp_session framing must be none, line, or length4")
	}
	p.Framing = framing
	if len(p.Exchanges) == 0 && p.Data != "" {
		p.Exchanges = []exchange{{Data: p.Data}}
	}
	if len(p.Exchanges) == 0 {
		return errors.New("tcp_session requires at least one exchange")
	}
	if len(p.Exchanges) > maxSessionExchanges {
		return fmt.Errorf("tcp_session allows at most %d exchanges", maxSessionExchanges)
	}
	for i := range p.Exchanges {
		ex := &p.Exchanges[i]
		if len(ex.Data) > MaxProbeDataBytes {
			return fmt.Errorf("tcp_session exchange %d data exceeds %d bytes", i, MaxProbeDataBytes)
		}
		if strings.ContainsRune(ex.Data, 0) {
			return fmt.Errorf("tcp_session exchange %d data contains NUL bytes", i)
		}
		if ex.RecvBytes < 0 {
			ex.RecvBytes = 0
		}
		if ex.RecvBytes > MaxTCPProbeBytes {
			ex.RecvBytes = MaxTCPProbeBytes
		}
		if ex.WaitMS < 0 {
			ex.WaitMS = 0
		}
		if ex.WaitMS > 60000 {
			ex.WaitMS = 60000
		}
	}
	return nil
}

func httpProbeScope(rawURL string) (db.ApprovedScopeEntry, error) {
	u, err := validateProbeURL(rawURL)
	if err != nil {
		return db.ApprovedScopeEntry{}, err
	}
	port := 0
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return db.ApprovedScopeEntry{}, errors.New("url has an invalid port")
		}
	} else if u.Scheme == "https" {
		port = 443
	} else {
		port = 80
	}
	return db.ApprovedScopeEntry{Host: strings.ToLower(u.Hostname()), Port: port, Protocol: u.Scheme}, nil
}

func sessionScopeEntries(p plan) ([]db.ApprovedScopeEntry, error) {
	switch p.Action {
	case "http_session":
		entries := []db.ApprovedScopeEntry{}
		for _, raw := range p.Urls {
			e, err := httpProbeScope(raw)
			if err != nil {
				return nil, err
			}
			entries = append(entries, e)
		}
		if len(entries) == 0 {
			e, err := httpProbeScope(p.URL)
			if err != nil {
				return nil, err
			}
			entries = append(entries, e)
		}
		return entries, nil
	case "tcp_session":
		host, port, _, err := normalizeTCPProbe(p.Host, p.Port, "")
		if err != nil {
			return nil, err
		}
		return []db.ApprovedScopeEntry{{Host: strings.ToLower(host), Port: port, Protocol: "tcp"}}, nil
	case "http_probe":
		e, err := httpProbeScope(p.URL)
		if err != nil {
			return nil, err
		}
		return []db.ApprovedScopeEntry{e}, nil
	case "tcp_probe":
		host, port, _, err := normalizeTCPProbe(p.Host, p.Port, "")
		if err != nil {
			return nil, err
		}
		return []db.ApprovedScopeEntry{{Host: strings.ToLower(host), Port: port, Protocol: "tcp"}}, nil
	}
	return nil, errors.New("action has no network scope")
}

func scopeAllows(scope []db.ApprovedScopeEntry, target db.ApprovedScopeEntry) bool {
	target.Host = strings.ToLower(target.Host)
	target.Protocol = strings.ToLower(target.Protocol)
	for _, e := range scope {
		if strings.ToLower(e.Host) == target.Host && e.Port == target.Port && strings.ToLower(e.Protocol) == target.Protocol {
			return true
		}
	}
	return false
}

func scopeContainsAll(scope []db.ApprovedScopeEntry, targets []db.ApprovedScopeEntry) bool {
	for _, t := range targets {
		if !scopeAllows(scope, t) {
			return false
		}
	}
	return len(targets) > 0
}

// addScopeEntries merges approved targets into a run's scope without duplicates.
func addScopeEntries(scope, add []db.ApprovedScopeEntry) ([]db.ApprovedScopeEntry, []db.ApprovedScopeEntry) {
	out := append([]db.ApprovedScopeEntry{}, scope...)
	added := []db.ApprovedScopeEntry{}
	for _, e := range add {
		if !scopeAllows(out, e) {
			out = append(out, e)
			added = append(added, e)
		}
	}
	return out, added
}

func scopeStrings(scope []db.ApprovedScopeEntry) []string {
	out := make([]string, 0, len(scope))
	for _, e := range scope {
		out = append(out, fmt.Sprintf("%s://%s:%d", e.Protocol, e.Host, e.Port))
	}
	return out
}

// executeHTTPSession performs bounded HTTP requests with a shared cookie jar,
// following redirects within the session limits.
func executeHTTPSession(ctx context.Context, p plan) (string, error) {
	if err := normalizeHTTPSessionPlan(&p); err != nil {
		return "", err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		Jar:     jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			_, verr := validateProbeURL(req.URL.String())
			return verr
		},
	}
	var b strings.Builder
	successes := 0
	for i, raw := range p.Urls {
		if b.Len() >= MaxOutputBytes {
			b.WriteString("[http_session output truncated]\n")
			break
		}
		var reader io.Reader
		if p.Body != "" {
			reader = bytes.NewReader([]byte(p.Body))
		}
		reqctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		req, rerr := http.NewRequestWithContext(reqctx, p.Method, raw, reader)
		if rerr != nil {
			cancel()
			fmt.Fprintf(&b, "[request %d] %s %s failed: %v\n", i+1, p.Method, raw, rerr)
			continue
		}
		req.Header.Set("User-Agent", "Flagstone-CTF/2.0")
		for k, v := range p.Headers {
			req.Header.Set(k, v)
		}
		resp, derr := client.Do(req)
		if derr != nil {
			cancel()
			fmt.Fprintf(&b, "[request %d] %s %s failed: %v\n", i+1, p.Method, raw, derr)
			continue
		}
		rawBody, berr := io.ReadAll(io.LimitReader(resp.Body, maxSessionRespBytes))
		_ = resp.Body.Close()
		cancel()
		if berr != nil {
			fmt.Fprintf(&b, "[request %d] %s %s body read failed: %v\n", i+1, p.Method, raw, berr)
			continue
		}
		successes++
		fmt.Fprintf(&b, "[request %d] %s %s -> HTTP %d %s\n", i+1, p.Method, raw, resp.StatusCode, resp.Status)
		if cl := resp.Header.Get("Location"); cl != "" {
			fmt.Fprintf(&b, "Location: %s\n", cl)
		}
		if sc := resp.Header.Get("Set-Cookie"); sc != "" {
			fmt.Fprintf(&b, "Set-Cookie: %s\n", truncateText(sc, 300))
		}
		b.Write(rawBody)
		if !bytes.HasSuffix(rawBody, []byte("\n")) {
			b.WriteByte('\n')
		}
		if len(rawBody) >= maxSessionRespBytes {
			fmt.Fprintf(&b, "[response truncated at %d bytes]\n", maxSessionRespBytes)
		}
	}
	if successes == 0 {
		return b.String(), fmt.Errorf("all %d http_session request(s) failed", len(p.Urls))
	}
	return b.String(), nil
}

func readLineBounded(conn net.Conn, limit int) ([]byte, error) {
	buf := make([]byte, 0, 256)
	one := make([]byte, 1)
	for len(buf) < limit {
		n, err := conn.Read(one)
		if n > 0 {
			buf = append(buf, one[0])
			if one[0] == '\n' {
				return buf, nil
			}
		}
		if err != nil {
			return buf, err
		}
	}
	return buf, nil
}

// executeTCPSession opens one TCP connection and performs bounded send/recv
// exchanges. framing: none (read available bytes), line (until newline),
// length4 (4-byte big-endian length prefix, pwntools-style).
func executeTCPSession(ctx context.Context, p plan) (string, error) {
	if err := normalizeTCPSessionPlan(&p); err != nil {
		return "", err
	}
	addr := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	dialCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	conn, err := dialer.DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	var b strings.Builder
	fmt.Fprintf(&b, "connected to %s (tcp_session, framing=%s, %d exchange(s))\n", addr, p.Framing, len(p.Exchanges))
	successes := 0
	for i, ex := range p.Exchanges {
		if b.Len() >= MaxOutputBytes {
			b.WriteString("[tcp_session output truncated]\n")
			break
		}
		if len(ex.Data) > 0 {
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, werr := io.WriteString(conn, ex.Data); werr != nil {
				fmt.Fprintf(&b, "[exchange %d] send failed: %v\n", i+1, werr)
				continue
			}
		}
		wait := time.Duration(ex.WaitMS) * time.Millisecond
		if wait <= 0 {
			switch p.Framing {
			case "line", "length4":
				wait = 1500 * time.Millisecond
			default:
				wait = 400 * time.Millisecond
			}
		}
		limit := ex.RecvBytes
		if limit <= 0 {
			limit = MaxTCPProbeBytes
		}
		if limit > MaxTCPProbeBytes {
			limit = MaxTCPProbeBytes
		}
		_ = conn.SetReadDeadline(time.Now().Add(wait))
		var raw []byte
		var rerr error
		switch p.Framing {
		case "line":
			raw, rerr = readLineBounded(conn, limit)
		case "length4":
			var hdr [4]byte
			if _, rerr = io.ReadFull(conn, hdr[:]); rerr == nil {
				n := int(binary.BigEndian.Uint32(hdr[:]))
				if n < 0 || n > limit {
					rerr = fmt.Errorf("length prefix %d exceeds recv limit %d", n, limit)
				} else if n > 0 {
					raw = make([]byte, n)
					_, rerr = io.ReadFull(conn, raw)
				}
			}
		default:
			raw, rerr = io.ReadAll(io.LimitReader(conn, int64(limit)))
		}
		fmt.Fprintf(&b, "[exchange %d] sent %d bytes; received %d bytes\n", i+1, len(ex.Data), len(raw))
		if len(raw) > 0 {
			if utf8.Valid(raw) && !strings.ContainsRune(string(raw), 0) {
				b.Write(raw)
				if !bytes.HasSuffix(raw, []byte("\n")) {
					b.WriteByte('\n')
				}
			} else {
				b.WriteString("hex: " + hex.EncodeToString(raw) + "\n")
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				b.WriteString("[connection closed by peer]\n")
				if len(raw) > 0 || len(ex.Data) > 0 {
					successes++
				}
				continue
			}
			if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
				fmt.Fprintf(&b, "[exchange %d read timeout after %s; partial %d bytes]\n", i+1, wait, len(raw))
				successes++
				continue
			}
			fmt.Fprintf(&b, "[exchange %d failed: %v]\n", i+1, rerr)
			continue
		}
		successes++
	}
	if successes == 0 {
		return b.String(), errors.New("all tcp_session exchanges failed")
	}
	return b.String(), nil
}
