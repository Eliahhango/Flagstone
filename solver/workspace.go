package solver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Eliahhango/Flagstone/security"
)

const (
	MaxFileBytes    = 512 << 10
	MaxOutputBytes  = 128 << 10
	MaxAttachments  = 30
	MaxAttachmentSz = 8 << 20
)

func cleanRelPath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", errors.New("path is required")
	}
	if len(rel) > 200 {
		return "", errors.New("path exceeds 200 characters")
	}
	if strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") {
		return "", errors.New("path contains invalid characters")
	}
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute paths are not allowed")
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("path escapes challenge workspace")
	}
	parts := strings.Split(clean, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || p == ".git" {
			return "", errors.New("path is not allowed")
		}
	}
	return clean, nil
}

func (s *Service) challengeDir(challengeID int64) (string, error) {
	root, err := filepath.Abs(s.workspaceRoot)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "challenges", fmt.Sprintf("%d", challengeID))
	if _, err := security.SafeJoin(root, filepath.Join("challenges", fmt.Sprintf("%d", challengeID))); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	return dir, nil
}

func listWorkspaceFiles(dir string) ([]string, error) {
	out := []string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return rerr
		}
		if len(out) >= 500 {
			return filepath.SkipAll
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out, err
}

func readTextFile(dir, rel string, maxBytes int64) (string, error) {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return "", err
	}
	data, err := security.ReadFileWithin(dir, clean, maxBytes)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("file is binary; only UTF-8 text can be read")
	}
	return string(data), nil
}

func writeTextFile(dir, rel string, content []byte) (int64, error) {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return 0, err
	}
	if len(content) > MaxFileBytes {
		return 0, fmt.Errorf("file exceeds %d bytes", MaxFileBytes)
	}
	if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return 0, errors.New("file must be UTF-8 text without NUL bytes")
	}
	if _, err := security.WriteFileWithin(dir, clean, content, 0o640); err != nil {
		return 0, err
	}
	return int64(len(content)), nil
}

func writeBinaryFile(dir, rel string, content []byte) error {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return err
	}
	if len(content) > MaxAttachmentSz {
		return fmt.Errorf("attachment exceeds %d bytes", MaxAttachmentSz)
	}
	_, err = security.WriteFileWithin(dir, clean, content, 0o640)
	return err
}

// prepareELFSupport copies the host interpreter and a matching libc into the
// workspace when the challenge has a dynamically linked ELF attachment, so
// pwntools can be invoked with explicit libc/ld paths.
func prepareELFSupport(dir string, files []string) []string {
	readelf, err := exec.LookPath("readelf")
	if err != nil {
		return nil
	}
	copied := []string{}
	seen := map[string]bool{}
	for _, rel := range files {
		if seen[rel] {
			continue
		}
		seen[rel] = true
		abs, jerr := security.SafeJoin(dir, rel)
		if jerr != nil {
			continue
		}
		f, oerr := os.Open(abs)
		if oerr != nil {
			continue
		}
		magic := make([]byte, 4)
		n, _ := f.Read(magic)
		_ = f.Close()
		if n < 4 || string(magic) != "\x7fELF" {
			continue
		}
		rcmd := exec.Command(readelf, "-l", "--", rel)
		rcmd.Dir = dir
		out, rerr := rcmd.Output()
		if rerr != nil {
			continue
		}
		interp := ""
		for _, line := range strings.Split(string(out), "\n") {
			if idx := strings.Index(line, "Requesting program interpreter: "); idx >= 0 {
				v := strings.TrimSpace(line[idx+len("Requesting program interpreter: "):])
				interp = strings.TrimSuffix(v, "]")
				break
			}
		}
		if interp == "" {
			continue
		}
		ldRel := filepath.Base(interp)
		copyHostFile := func(hostPath, destRel string) {
			if _, serr := os.Stat(filepath.Join(dir, destRel)); serr == nil {
				return
			}
			if _, serr := security.SafeJoin(dir, destRel); serr != nil {
				return
			}
			data, rerr := os.ReadFile(hostPath)
			if rerr != nil || len(data) == 0 || len(data) > MaxAttachmentSz {
				return
			}
			if werr := writeBinaryFile(dir, destRel, data); werr == nil {
				copied = append(copied, destRel)
			}
		}
		copyHostFile(interp, ldRel)
		ldDir := filepath.Dir(interp)
		if resolved, rerr := filepath.EvalSymlinks(interp); rerr == nil {
			ldDir = filepath.Dir(resolved)
		}
		for _, cand := range []string{
			filepath.Join(ldDir, "libc.so.6"),
			"/lib/x86_64-linux-gnu/libc.so.6",
			"/usr/lib/x86_64-linux-gnu/libc.so.6",
			"/lib64/libc.so.6",
			"/lib/libc.so.6",
		} {
			if _, serr := os.Stat(cand); serr == nil {
				copyHostFile(cand, "libc.so.6")
				break
			}
		}
	}
	return copied
}

func fileSHA256(dir, rel string) (string, error) {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return "", err
	}
	abs, err := security.SafeJoin(dir, clean)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remaining := l.max - l.buf.Len()
	if remaining <= 0 {
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = l.buf.Write(p[:remaining])
		return len(p), nil
	}
	_, _ = l.buf.Write(p)
	return len(p), nil
}

func (l *limitedBuffer) String() string { return l.buf.String() }

// runPython executes a Python file inside the bubblewrap sandbox with all
// mounts read-only except the challenge workspace and no network namespace.
func runPython(ctx context.Context, dir, script string, args []string, timeout time.Duration, allowService bool) (string, int, error) {
	return runPythonWithOptions(ctx, dir, script, args, timeout, sandboxOptions{AllowService: allowService})
}

func runPythonWithOptions(ctx context.Context, dir, script string, args []string, timeout time.Duration, opts sandboxOptions) (string, int, error) {
	clean, err := cleanRelPath(script)
	if err != nil {
		return "", 0, err
	}
	if !strings.HasSuffix(strings.ToLower(clean), ".py") {
		return "", 0, errors.New("run_python requires a .py file in the workspace")
	}
	abs, err := security.SafeJoin(dir, clean)
	if err != nil {
		return "", 0, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, errors.New("script must be a regular file in the workspace")
	}
	if len(args) > 16 {
		return "", 0, errors.New("at most 16 arguments are allowed")
	}
	cleanArgs := make([]string, 0, len(args)+1)
	for _, a := range args {
		if len(a) > 200 || strings.ContainsRune(a, 0) {
			return "", 0, errors.New("argument is too long or invalid")
		}
		cleanArgs = append(cleanArgs, a)
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return "", 0, errors.New("bubblewrap (bwrap) is required for sandboxed Python execution")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return "", 0, errors.New("python3 is not installed")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv := []string{
		"--ro-bind", "/", "/",
		// Mask host directories that can hold credentials or unrelated data.
		// The challenge workspace is re-bound below at its real path.
		"--tmpfs", "/home",
		"--tmpfs", "/root",
		"--tmpfs", "/var",
		"--tmpfs", "/opt",
		"--tmpfs", "/tmp",
	}
	argv = append(argv, bwrapMaskArgs(opts.MaskPaths)...)
	argv = append(argv,
		"--bind", dir, dir,
		"--dev", "/dev",
		"--proc", "/proc",
		"--unshare-all",
		"--die-with-parent",
		"--new-session",
		"--chdir", dir,
	)
	argv = append(argv, bwrapProxyEnvArgs(opts.ProxyURL)...)
	if opts.AllowService {
		// Local challenge service is running on loopback; share the network
		// namespace so pwntools can reach 127.0.0.1:<port>.
		argv = append(argv, "--share-net")
	}
	argv = append(argv, python, clean)
	argv = append(argv, cleanArgs...)
	cmd := exec.CommandContext(runCtx, bwrap, argv...)
	cmd.Env = sandboxEnvWithProxy([]string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir, "PYTHONIOENCODING=utf-8", "PYTHONDONTWRITEBYTECODE=1"}, opts.ProxyURL)
	out := &limitedBuffer{max: MaxOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = out
	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return out.String(), -1, fmt.Errorf("script timed out after %s", timeout)
		}
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
			return out.String(), exitCode, nil
		}
		return out.String(), -1, runErr
	}
	return out.String(), exitCode, nil
}

// runCommand executes a bounded shell command inside the bubblewrap sandbox
// with all mounts read-only except the challenge workspace (plus a temporary
// /tmp) and no network namespace.
func runCommand(ctx context.Context, dir, command string, timeout time.Duration, allowService bool) (string, int, error) {
	return runCommandWithOptions(ctx, dir, command, timeout, sandboxOptions{AllowService: allowService})
}

func runCommandWithOptions(ctx context.Context, dir, command string, timeout time.Duration, opts sandboxOptions) (string, int, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", 0, errors.New("command is required")
	}
	if len(command) > 4000 || strings.ContainsRune(command, 0) {
		return "", 0, errors.New("command is too long or invalid")
	}
	if err := checkCommandPolicy(command); err != nil {
		return "", -1, err
	}
	if err := checkSQLMapPolicy(command); err != nil {
		return "", -1, err
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return "", 0, errors.New("bubblewrap (bwrap) is required for sandboxed command execution")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		return "", 0, errors.New("sh is not installed")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv := []string{
		"--ro-bind", "/", "/",
		"--tmpfs", "/home",
		"--tmpfs", "/root",
		"--tmpfs", "/var",
		"--tmpfs", "/opt",
		"--tmpfs", "/tmp",
	}
	argv = append(argv, bwrapMaskArgs(opts.MaskPaths)...)
	argv = append(argv,
		"--bind", dir, dir,
		"--dev", "/dev",
		"--proc", "/proc",
		"--unshare-all",
		"--die-with-parent",
		"--new-session",
		"--setenv", "PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"--setenv", "HOME", dir,
		"--setenv", "TMPDIR", dir,
		"--setenv", "PYTHONIOENCODING", "utf-8",
		"--setenv", "PYTHONDONTWRITEBYTECODE", "1",
		"--chdir", dir,
	)
	argv = append(argv, bwrapProxyEnvArgs(opts.ProxyURL)...)
	if opts.AllowService {
		argv = append(argv, "--share-net")
	}
	argv = append(argv, sh, "-lc", command)
	cmd := exec.CommandContext(runCtx, bwrap, argv...)
	cmd.Env = sandboxEnvWithProxy([]string{}, opts.ProxyURL)
	out := &limitedBuffer{max: MaxOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = out
	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return out.String(), -1, fmt.Errorf("command timed out after %s", timeout)
		}
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
			return out.String(), exitCode, nil
		}
		return out.String(), -1, runErr
	}
	return out.String(), exitCode, nil
}

// searchWorkspace runs a regular expression across UTF-8 text files in the
// workspace or an optional confined subdirectory/file.
func searchWorkspace(dir, query, subpath string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("query is required")
	}
	if len(query) > 300 {
		return "", errors.New("query exceeds 300 characters")
	}
	rg, err := regexp.Compile(query)
	if err != nil {
		return "", fmt.Errorf("query is not a valid regex: %w", err)
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	subpath = strings.TrimSpace(subpath)
	var walkRoot string
	if subpath == "" || subpath == "." {
		walkRoot = root
	} else {
		clean, err := cleanRelPath(subpath)
		if err != nil {
			return "", err
		}
		abs, err := security.SafeJoin(root, clean)
		if err != nil {
			return "", err
		}
		info, err := os.Lstat(abs)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symlinks are not allowed")
		}
		walkRoot = abs
	}
	type hit struct {
		rel, line string
		num       int
	}
	hits := []hit{}
	scanned := 0
	truncated := false
	err = filepath.WalkDir(walkRoot, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.Size() > MaxFileBytes {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		rel = filepath.ToSlash(rel)
		data, rerr := os.ReadFile(path)
		if rerr != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		scanned++
		for i, line := range strings.Split(string(data), "\n") {
			if !rg.MatchString(line) {
				continue
			}
			trimmed := strings.TrimSpace(line)
			if len(trimmed) > 300 {
				trimmed = trimmed[:300] + "…"
			}
			hits = append(hits, hit{rel: rel, num: i + 1, line: trimmed})
			if len(hits) >= 200 {
				truncated = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return fmt.Sprintf("no matches for /%s/ across %d text file(s)", query, scanned), nil
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "%s:%d: %s\n", h.rel, h.num, h.line)
		if b.Len() >= 40000 {
			truncated = true
			break
		}
	}
	if truncated {
		b.WriteString("[results truncated]\n")
	}
	return b.String(), nil
}

func safeJoin(root, rel string) (string, error) {
	return security.SafeJoin(root, rel)
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n…[truncated]"
}

// ListRunFiles lists the real files in the challenge workspace for a run.
func (s *Service) ListRunFiles(ctx context.Context, runID int64) ([]string, error) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	dir, err := s.challengeDir(run.ChallengeID)
	if err != nil {
		return nil, err
	}
	return listWorkspaceFiles(dir)
}

// ReadRunFile returns one workspace file for a run (bounded, confined).
func (s *Service) ReadRunFile(ctx context.Context, runID int64, rel string) ([]byte, error) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	dir, err := s.challengeDir(run.ChallengeID)
	if err != nil {
		return nil, err
	}
	clean, err := cleanRelPath(rel)
	if err != nil {
		return nil, err
	}
	return readRawWithin(dir, clean, MaxAttachmentSz)
}
