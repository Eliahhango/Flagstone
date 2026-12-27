package solver

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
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
