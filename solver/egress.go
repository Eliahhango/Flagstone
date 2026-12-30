package solver

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
)

const (
	egressModeServiceOnly = "service-only"
	egressModeAlways      = "always"
	egressModeNever       = "never"
)

func normalizeEgressMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "always":
		return egressModeAlways
	case "never":
		return egressModeNever
	default:
		return egressModeServiceOnly
	}
}

// SetEgressMode sets when the per-run egress proxy is enabled:
// service-only (default), always, or never.
func (s *Service) SetEgressMode(mode string) {
	s.sandboxMu.Lock()
	s.egressMode = normalizeEgressMode(mode)
	s.sandboxMu.Unlock()
}

func (s *Service) EgressMode() string {
	s.sandboxMu.RLock()
	defer s.sandboxMu.RUnlock()
	if s.egressMode == "" {
		return egressModeServiceOnly
	}
	return s.egressMode
}

func (s *Service) egressProxyEnabled(localServiceActive bool) bool {
	switch s.EgressMode() {
	case egressModeNever:
		return false
	case egressModeAlways:
		return true
	default:
		return localServiceActive
	}
}

// netnsHelper returns the available rootless network-namespace helper, if any.
// Direct raw sockets can bypass an HTTP proxy unless a network namespace with
// only proxy egress is available.
func netnsHelper() string {
	for _, name := range []string{"pasta", "slirp4netns"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

type egressProxy struct {
	runID  int64
	ln     net.Listener
	server *http.Server
	tr     *http.Transport

	mu    sync.RWMutex
	scope []db.ApprovedScopeEntry
}

func startEgressProxy(runID int64, scope []db.ApprovedScopeEntry) (*egressProxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &egressProxy{
		runID: runID,
		ln:    ln,
		scope: append([]db.ApprovedScopeEntry{}, scope...),
		tr: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
			DisableKeepAlives:     true,
		},
	}
	p.server = &http.Server{Handler: http.HandlerFunc(p.serveHTTP), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := p.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			logbuf.Warnf("egress", "run #%d proxy stopped: %v", runID, err)
		}
	}()
	return p, nil
}

func (p *egressProxy) Addr() string { return p.ln.Addr().String() }
func (p *egressProxy) URL() string  { return "http://" + p.Addr() }

func (p *egressProxy) close() {
	_ = p.server.Close()
	_ = p.ln.Close()
	p.tr.CloseIdleConnections()
}

func (p *egressProxy) setScope(scope []db.ApprovedScopeEntry) {
	p.mu.Lock()
	p.scope = append([]db.ApprovedScopeEntry{}, scope...)
	p.mu.Unlock()
}

func (p *egressProxy) allows(host string, port int, connect bool) bool {
	p.mu.RLock()
	scope := p.scope
	p.mu.RUnlock()
	host = strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if connect {
		return scopeAllows(scope, db.ApprovedScopeEntry{Host: host, Port: port, Protocol: "tcp"}) ||
			scopeAllows(scope, db.ApprovedScopeEntry{Host: host, Port: port, Protocol: "https"})
	}
	return scopeAllows(scope, db.ApprovedScopeEntry{Host: host, Port: port, Protocol: "tcp"}) ||
		scopeAllows(scope, db.ApprovedScopeEntry{Host: host, Port: port, Protocol: "http"})
}

func proxyPort(raw, defaultPort string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		raw = defaultPort
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid proxy target port %q", raw)
	}
	return port, nil
}

func (p *egressProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleForward(w, r)
}

func (p *egressProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	host, portRaw, err := net.SplitHostPort(strings.TrimSpace(r.Host))
	if err != nil {
		http.Error(w, "CONNECT requires host:port", http.StatusBadRequest)
		return
	}
	port, err := proxyPort(portRaw, "443")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !p.allows(host, port, true) {
		logbuf.Warnf("egress", "run #%d proxy denied CONNECT %s:%d (outside approved scope)", p.runID, host, port)
		http.Error(w, fmt.Sprintf("proxy target %s:%d is outside approved scope", host, port), http.StatusForbidden)
		return
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	upstream, err := (&net.Dialer{Timeout: 8 * time.Second}).DialContext(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, "proxy dial failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "proxy hijack unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, buf, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, clientConn)
		_ = upstream.Close()
		done <- struct{}{}
	}()
	go func() {
		if buf != nil && buf.Reader != nil && buf.Reader.Buffered() > 0 {
			_, _ = io.CopyN(upstream, buf.Reader, int64(buf.Reader.Buffered()))
		}
		_, _ = io.Copy(clientConn, upstream)
		_ = clientConn.Close()
		done <- struct{}{}
	}()
	<-done
}

func (p *egressProxy) handleForward(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil || r.URL.Host == "" {
		http.Error(w, "proxy request requires an absolute URL", http.StatusBadRequest)
		return
	}
	u := *r.URL
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		http.Error(w, "proxy supports only http/https URLs", http.StatusBadRequest)
		return
	}
	defaultPort := "80"
	if scheme == "https" {
		defaultPort = "443"
	}
	port, err := proxyPort(u.Port(), defaultPort)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	host := u.Hostname()
	if !p.allows(host, port, false) {
		logbuf.Warnf("egress", "run #%d proxy denied %s %s (outside approved scope)", p.runID, r.Method, u.Host)
		http.Error(w, fmt.Sprintf("proxy target %s is outside approved scope", u.Host), http.StatusForbidden)
		return
	}
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.URL = &u
	outReq.Host = u.Host
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authorization")
	resp, err := p.tr.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "proxy forward failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Service) registerEgressProxy(runID int64, p *egressProxy) {
	s.mu.Lock()
	old := s.proxies[runID]
	s.proxies[runID] = p
	s.mu.Unlock()
	if old != nil {
		old.close()
	}
}

func (s *Service) unregisterEgressProxy(runID int64, p *egressProxy) {
	s.mu.Lock()
	if cur := s.proxies[runID]; cur == p {
		delete(s.proxies, runID)
	}
	s.mu.Unlock()
	p.close()
}

func (s *Service) proxyForRun(runID int64) *egressProxy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proxies[runID]
}

func (s *Service) sandboxOptionsForRun(runID int64) sandboxOptions {
	local := s.localServiceActive(runID)
	opts := sandboxOptions{AllowService: local, MaskPaths: s.sandboxMaskPaths()}
	if s.egressProxyEnabled(local) {
		if p := s.proxyForRun(runID); p != nil {
			opts.ProxyURL = p.URL()
		}
	}
	return opts
}

// StartRunEgressProxy starts a per-run loopback proxy restricted to the run's
// approved scope when the configured egress mode applies.
func (s *Service) StartRunEgressProxy(runID int64, scope []db.ApprovedScopeEntry) (*egressProxy, error) {
	if !s.egressProxyEnabled(s.localServiceActive(runID)) {
		return nil, nil
	}
	p, err := startEgressProxy(runID, scope)
	if err != nil {
		return nil, fmt.Errorf("start egress proxy: %w", err)
	}
	s.registerEgressProxy(runID, p)
	if helper := netnsHelper(); helper == "" && s.EgressMode() == egressModeAlways {
		logbuf.Warnf("egress", "run #%d egress proxy %s active, but neither pasta nor slirp4netns is installed; direct raw sockets inside bwrap can bypass the proxy", runID, p.Addr())
	}
	return p, nil
}

// StopRunEgressProxy closes the per-run egress proxy if one is registered.
func (s *Service) StopRunEgressProxy(runID int64) {
	if p := s.proxyForRun(runID); p != nil {
		s.unregisterEgressProxy(runID, p)
	}
}
