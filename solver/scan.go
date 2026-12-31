package solver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Eliahhango/Flagstone/db"
)

const (
	maxScanPorts     = 256
	maxFuzzPaths     = 120
	defaultScanPorts = "21,22,23,25,53,80,110,111,135,139,143,443,445,465,587,631,993,995,1433,1521,2049,2375,3000,3306,3389,5000,5432,5900,6379,8000,8008,8080,8081,8443,8888,9000,9090,9200,11211,27017"
)

// parsePortSpec expands a comma-separated list of ports and ranges such as
// "22,80,8000-8010". Duplicates are removed and sorted.
func parsePortSpec(spec string) ([]int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		spec = defaultScanPorts
	}
	if len(spec) > 2000 {
		return nil, errors.New("ports spec is too long")
	}
	seen := map[int]bool{}
	ports := []int{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "-") {
			bits := strings.SplitN(part, "-", 2)
			lo, err1 := strconv.Atoi(strings.TrimSpace(bits[0]))
			hi, err2 := strconv.Atoi(strings.TrimSpace(bits[1]))
			if err1 != nil || err2 != nil || lo < 1 || hi > 65535 || lo > hi {
				return nil, fmt.Errorf("invalid port range %q", part)
			}
			if hi-lo+1 > maxScanPorts {
				return nil, fmt.Errorf("port range %q exceeds %d ports", part, maxScanPorts)
			}
			for p := lo; p <= hi; p++ {
				if !seen[p] {
					seen[p] = true
					ports = append(ports, p)
				}
			}
			continue
		}
		p, err := strconv.Atoi(part)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid port %q", part)
		}
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	if len(ports) == 0 {
		return nil, errors.New("port_scan requires at least one port")
	}
	if len(ports) > maxScanPorts {
		return nil, fmt.Errorf("port_scan allows at most %d ports", maxScanPorts)
	}
	sort.Ints(ports)
	return ports, nil
}

func formatPortSpec(ports []int) string {
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ",")
}

func normalizePortScanPlan(p *plan) error {
	host, _, _, err := normalizeTCPProbe(p.Host, 80, "")
	if err != nil {
		return fmt.Errorf("port_scan host: %w", err)
	}
	ports, err := parsePortSpec(p.Ports)
	if err != nil {
		return err
	}
	p.Host = host
	p.Ports = formatPortSpec(ports)
	return nil
}

func normalizeHTTPFuzzPlan(p *plan) error {
	base := strings.TrimSpace(p.URL)
	u, err := validateProbeURL(base)
	if err != nil {
		return fmt.Errorf("http_fuzz url: %w", err)
	}
	method, headers, body, err := normalizeHTTPProbe(p.Method, p.Headers, p.Body)
	if err != nil {
		return err
	}
	if method == http.MethodHead {
		method = http.MethodGet
	}
	if len(p.Paths) == 0 {
		p.Paths = []string{"/"}
	}
	if len(p.Paths) > maxFuzzPaths {
		return fmt.Errorf("http_fuzz allows at most %d paths", maxFuzzPaths)
	}
	clean := make([]string, 0, len(p.Paths))
	seen := map[string]bool{}
	basePath := strings.TrimRight(u.Path, "/")
	for _, raw := range p.Paths {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if len(raw) > 300 || strings.Contains(raw, "://") || strings.Contains(raw, "\x00") || strings.ContainsAny(raw, "\r\n") {
			return fmt.Errorf("http_fuzz path %q is invalid", raw)
		}
		if strings.HasPrefix(raw, "//") {
			return fmt.Errorf("http_fuzz path %q must be relative", raw)
		}
		for _, seg := range strings.Split(strings.SplitN(raw, "?", 2)[0], "/") {
			if seg == ".." {
				return fmt.Errorf("http_fuzz path %q must not contain ..", raw)
			}
		}
		full := basePath + "/" + strings.TrimLeft(raw, "/")
		if u.RawQuery != "" && !strings.Contains(full, "?") {
			full += "?" + u.RawQuery
		}
		if !seen[full] {
			seen[full] = true
			clean = append(clean, full)
		}
	}
	if len(clean) == 0 {
		return errors.New("http_fuzz requires at least one path")
	}
	p.URL = u.Scheme + "://" + u.Host
	p.Method, p.Headers, p.Body = method, headers, body
	p.Paths = clean
	return nil
}

func fuzzTargetURL(base string, path string) string {
	return strings.TrimRight(base, "/") + path
}

type scanResult struct {
	Port   int    `json:"port"`
	Open   bool   `json:"open"`
	Banner string `json:"banner,omitempty"`
	Error  string `json:"error,omitempty"`
}

// executePortScan performs a bounded TCP connect scan and grabs a short
// service banner from open ports. It only runs for targets already in scope or
// after an explicit approval.
func executePortScan(ctx context.Context, p plan, dir string, runID int64) (string, error) {
	if err := normalizePortScanPlan(&p); err != nil {
		return "", err
	}
	ports, err := parsePortSpec(p.Ports)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	host := p.Host
	start := time.Now()
	type job struct{ port int }
	jobs := make(chan job)
	results := make(chan scanResult, len(ports))
	workers := 32
	if len(ports) < workers {
		workers = len(ports)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}
				addr := net.JoinHostPort(host, strconv.Itoa(j.port))
				d := net.Dialer{Timeout: 700 * time.Millisecond}
				conn, derr := d.DialContext(ctx, "tcp", addr)
				if derr != nil {
					results <- scanResult{Port: j.port, Error: derr.Error()}
					continue
				}
				res := scanResult{Port: j.port, Open: true}
				_ = conn.SetReadDeadline(time.Now().Add(350 * time.Millisecond))
				buf := make([]byte, 512)
				n, _ := conn.Read(buf)
				_ = conn.Close()
				if n > 0 {
					raw := buf[:n]
					if utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
						res.Banner = strings.TrimSpace(strings.Join(strings.Fields(string(raw)), " "))
					} else {
						res.Banner = "hex:" + fmt.Sprintf("%x", raw[:minInt(n, 64)])
					}
					if len(res.Banner) > 240 {
						res.Banner = res.Banner[:240]
					}
				}
				results <- res
			}
		}()
	}
	go func() {
		for _, port := range ports {
			select {
			case jobs <- job{port: port}:
			case <-ctx.Done():
				close(jobs)
				return
			}
		}
		close(jobs)
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	found := []scanResult{}
	closed := 0
	for res := range results {
		if res.Open {
			found = append(found, res)
		} else {
			closed++
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Port < found[j].Port })
	var b strings.Builder
	fmt.Fprintf(&b, "port_scan %s (%d ports): %d open, %d closed/filtered in %s\n", host, len(ports), len(found), closed, time.Since(start).Round(time.Millisecond))
	if len(found) == 0 {
		b.WriteString("No open TCP ports found in the scanned set.\n")
	}
	for _, r := range found {
		fmt.Fprintf(&b, "%d/tcp open", r.Port)
		if r.Banner != "" {
			fmt.Fprintf(&b, " banner=%q", r.Banner)
		}
		b.WriteByte('\n')
		recordTraffic(dir, TrafficRecord{
			RunID: runID, Action: "port_scan", Target: net.JoinHostPort(host, strconv.Itoa(r.Port)),
			ResponseBytes: len(r.Banner), ResponsePreview: r.Banner, DurationMS: int(time.Since(start).Milliseconds()),
		})
	}
	if len(found) == 0 {
		recordTraffic(dir, TrafficRecord{
			RunID: runID, Action: "port_scan", Target: host, RequestBytes: len(ports),
			ResponseStatus: 0, ResponsePreview: fmt.Sprintf("%d ports scanned, none open", len(ports)),
			DurationMS: int(time.Since(start).Milliseconds()),
		})
	}
	return truncateText(b.String(), MaxOutputBytes), nil
}

type fuzzResult struct {
	Path        string `json:"path"`
	Method      string `json:"method"`
	Status      int    `json:"status"`
	Bytes       int    `json:"bytes"`
	ContentType string `json:"content_type,omitempty"`
	Location    string `json:"location,omitempty"`
	Title       string `json:"title,omitempty"`
	Error       string `json:"error,omitempty"`
	DurationMS  int    `json:"duration_ms"`
}

var htmlTitleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// executeHTTPFuzz sends bounded requests to paths under one base URL. It
// reuses persisted session cookies so authenticated CTF web challenges can be
// explored without repeating login. Redirects are not followed.
func executeHTTPFuzz(ctx context.Context, p plan, scope []db.ApprovedScopeEntry, dir string, runID int64) (string, error) {
	if err := normalizeHTTPFuzzPlan(&p); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	origins := []string{}
	if strings.TrimSpace(dir) != "" {
		st, lerr := loadSessionState(dir)
		if lerr == nil {
			origins = append(origins, seedJarFromState(jar, st)...)
		}
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Jar:     jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	start := time.Now()
	base := strings.TrimSpace(p.URL)
	type job struct{ path string }
	jobs := make(chan job)
	results := make(chan fuzzResult, len(p.Paths))
	workers := 8
	if len(p.Paths) < workers {
		workers = len(p.Paths)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}
				target := fuzzTargetURL(base, j.path)
				if _, verr := validateProbeURL(target); verr != nil {
					results <- fuzzResult{Path: j.path, Error: verr.Error()}
					continue
				}
				t0 := time.Now()
				var reader io.Reader
				if p.Body != "" {
					reader = strings.NewReader(p.Body)
				}
				reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				req, rerr := http.NewRequestWithContext(reqCtx, p.Method, target, reader)
				if rerr != nil {
					cancel()
					results <- fuzzResult{Path: j.path, Method: p.Method, Error: rerr.Error()}
					continue
				}
				req.Header.Set("User-Agent", "Flagstone-CTF/2.0")
				for k, v := range p.Headers {
					req.Header.Set(k, v)
				}
				resp, derr := client.Do(req)
				if derr != nil {
					cancel()
					results <- fuzzResult{Path: j.path, Method: p.Method, Error: derr.Error(), DurationMS: int(time.Since(t0).Milliseconds())}
					recordTraffic(dir, TrafficRecord{
						RunID: runID, Action: "http_fuzz", Target: target, Method: p.Method,
						RequestBytes: len(p.Body), Error: derr.Error(), DurationMS: int(time.Since(t0).Milliseconds()),
					})
					continue
				}
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
				_ = resp.Body.Close()
				cancel()
				title := ""
				if m := htmlTitleRe.FindSubmatch(raw); len(m) > 1 {
					title = previewText(m[1], 100)
				}
				res := fuzzResult{
					Path: j.path, Method: p.Method, Status: resp.StatusCode, Bytes: len(raw),
					ContentType: resp.Header.Get("Content-Type"), Location: resp.Header.Get("Location"),
					Title: title, DurationMS: int(time.Since(t0).Milliseconds()),
				}
				if utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
					res.Error = ""
				}
				results <- res
				recordTraffic(dir, TrafficRecord{
					RunID: runID, Action: "http_fuzz", Target: target, Method: p.Method,
					RequestSHA256: sha256Hex([]byte(p.Body)), RequestBytes: len(p.Body),
					ResponseStatus: resp.StatusCode, ResponseSHA256: sha256Hex(raw), ResponseBytes: len(raw),
					ResponsePreview: previewText(raw, 400), DurationMS: res.DurationMS,
				})
			}
		}()
	}
	go func() {
		for _, path := range p.Paths {
			select {
			case jobs <- job{path: path}:
			case <-ctx.Done():
				close(jobs)
				return
			}
		}
		close(jobs)
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	out := []fuzzResult{}
	for r := range results {
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Status != out[j].Status {
			return out[i].Status < out[j].Status
		}
		return out[i].Path < out[j].Path
	})
	failures := 0
	var b strings.Builder
	fmt.Fprintf(&b, "http_fuzz %s %s (%d paths, %s)\n", p.Method, base, len(p.Paths), time.Since(start).Round(time.Millisecond))
	for _, r := range out {
		if r.Error != "" && r.Status == 0 {
			failures++
			fmt.Fprintf(&b, "- %s %s ERROR %s\n", r.Method, r.Path, oneLine(r.Error, 180))
			continue
		}
		fmt.Fprintf(&b, "- %s %s -> %d (%d bytes", r.Method, r.Path, r.Status, r.Bytes)
		if r.ContentType != "" {
			fmt.Fprintf(&b, ", %s", oneLine(r.ContentType, 60))
		}
		if r.Location != "" {
			fmt.Fprintf(&b, ", Location: %s", oneLine(r.Location, 120))
		}
		if r.Title != "" {
			fmt.Fprintf(&b, ", title=%q", r.Title)
		}
		b.WriteString(")\n")
	}
	if failures == len(out) {
		return truncateText(b.String(), MaxOutputBytes), fmt.Errorf("all %d http_fuzz request(s) failed", failures)
	}
	if strings.TrimSpace(dir) != "" {
		_, _ = saveSessionState(dir, jar, origins)
	}
	if len(out) > 120 {
		b.WriteString("[results truncated]\n")
	}
	return truncateText(b.String(), MaxOutputBytes), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
