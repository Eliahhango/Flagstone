package solver

import (
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// sandboxOptions carries extra confinement and egress settings for the
// bubblewrap sandboxes. Zero values keep the round-1 behavior.
type sandboxOptions struct {
	AllowService bool
	MaskPaths    []string
	ProxyURL     string
}

func cleanAbsPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return filepath.Clean(abs)
}

// extractDSNPaths returns filesystem paths referenced by a PostgreSQL DSN that
// a sandbox must not read (unix socket directory and TLS/passfile paths).
func extractDSNPaths(dsn string) []string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || !strings.HasPrefix(raw, "/") {
			return
		}
		clean := filepath.Clean(raw)
		if clean == "/" || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	if strings.Contains(dsn, "://") {
		if u, err := url.Parse(dsn); err == nil {
			q := u.Query()
			for _, key := range []string{"host", "sslrootcert", "sslcert", "sslkey", "passfile"} {
				for _, v := range q[key] {
					add(v)
				}
			}
		}
		return out
	}
	for _, field := range strings.Fields(dsn) {
		key, val, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.Trim(strings.TrimSpace(val), `'"`)
		switch key {
		case "host", "sslrootcert", "sslcert", "sslkey", "passfile":
			add(val)
		}
	}
	return out
}

// bwrapMaskArgs builds bubblewrap arguments that hide the configured paths.
// Directories become empty tmpfs mounts; files are bound to /dev/null so a
// sandboxed read returns empty content. The challenge workspace must be bound
// after these arguments so it stays available when it sits under base_dir.
func bwrapMaskArgs(paths []string) []string {
	// Process shallower paths first so a masked base dir covers its children.
	clean := make([]string, 0, len(paths))
	seenPath := map[string]bool{}
	for _, raw := range paths {
		p := cleanAbsPath(raw)
		if p == "" || p == "/" || seenPath[p] {
			continue
		}
		seenPath[p] = true
		clean = append(clean, p)
	}
	sort.Slice(clean, func(i, j int) bool {
		if len(clean[i]) != len(clean[j]) {
			return len(clean[i]) < len(clean[j])
		}
		return clean[i] < clean[j]
	})
	systemTop := map[string]bool{
		"/bin": true, "/boot": true, "/dev": true, "/etc": true, "/home": true,
		"/lib": true, "/lib32": true, "/lib64": true, "/opt": true, "/proc": true,
		"/root": true, "/run": true, "/sbin": true, "/sys": true, "/tmp": true,
		"/usr": true, "/var": true,
	}
	maskedDirs := []string{}
	underMasked := func(p string) bool {
		for _, dir := range maskedDirs {
			if p == dir || strings.HasPrefix(p, dir+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	args := []string{}
	for _, p := range clean {
		if underMasked(p) {
			continue
		}
		info, err := os.Lstat(p)
		if err != nil {
			// Missing paths contain no state; skip so bwrap does not create
			// mount points for nonexistent secrets.
			continue
		}
		if info.IsDir() {
			args = append(args, "--tmpfs", p)
			maskedDirs = append(maskedDirs, p)
			continue
		}
		parent := filepath.Dir(p)
		if parent != "/" && !systemTop[parent] && !underMasked(parent) {
			// Hiding the containing directory makes reads fail with ENOENT.
			args = append(args, "--tmpfs", parent)
			maskedDirs = append(maskedDirs, parent)
			continue
		}
		args = append(args, "--ro-bind", "/dev/null", p)
	}
	return args
}

// SetSandboxPaths records Flagstone state locations that sandboxes must mask.
// Pass the resolved base dir, JWT key path, config file path, and database DSN.
func (s *Service) SetSandboxPaths(baseDir, jwtKeyPath, configPath, dsn string) {
	s.sandboxMu.Lock()
	defer s.sandboxMu.Unlock()
	s.baseDir = cleanAbsPath(baseDir)
	s.jwtKeyPath = cleanAbsPath(jwtKeyPath)
	s.configPath = cleanAbsPath(configPath)
	s.dbPaths = extractDSNPaths(dsn)
}

func (s *Service) sandboxMaskPaths() []string {
	s.sandboxMu.RLock()
	defer s.sandboxMu.RUnlock()
	paths := []string{}
	for _, p := range []string{s.baseDir, s.jwtKeyPath, s.configPath} {
		if p != "" {
			paths = append(paths, p)
		}
	}
	paths = append(paths, s.dbPaths...)
	return paths
}

func bwrapProxyEnvArgs(proxyURL string) []string {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return nil
	}
	out := []string{}
	for _, name := range []string{"http_proxy", "https_proxy", "ALL_PROXY", "HTTP_PROXY", "HTTPS_PROXY", "all_proxy"} {
		out = append(out, "--setenv", name, proxyURL)
	}
	return out
}

func sandboxEnvWithProxy(baseEnv []string, proxyURL string) []string {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return baseEnv
	}
	out := append([]string{}, baseEnv...)
	for _, name := range []string{"http_proxy", "https_proxy", "ALL_PROXY", "HTTP_PROXY", "HTTPS_PROXY", "all_proxy"} {
		out = append(out, name+"="+proxyURL)
	}
	return out
}
