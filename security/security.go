package security

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,47}$`)

// ValidateSlug enforces DNS-safe lowercase slugs.
func ValidateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return errors.New("slug must be 2-48 chars: lowercase letters, digits, hyphens; start alphanumeric")
	}
	if strings.Contains(slug, "--") || strings.HasSuffix(slug, "-") {
		return errors.New("slug must not contain '--' or end with '-'")
	}
	return nil
}

// CleanName trims and bounds user-facing names/descriptions.
func CleanName(name string, max int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("name is required")
	}
	if len([]rune(name)) > max {
		return "", fmt.Errorf("name exceeds %d characters", max)
	}
	return name, nil
}

// SafeJoin resolves rel inside root and rejects absolute paths, traversal and
// symlink escapes. root must already be an absolute path.
func SafeJoin(root, rel string) (string, error) {
	if root == "" || !filepath.IsAbs(root) {
		return "", errors.New("root must be absolute")
	}
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute paths are not allowed")
	}
	rel = filepath.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes workspace")
	}
	abs := filepath.Join(root, rel)
	rootClean := filepath.Clean(root)
	if abs != rootClean && !strings.HasPrefix(abs, rootClean+string(filepath.Separator)) {
		return "", errors.New("path escapes workspace")
	}
	// If the target (or its nearest existing ancestor) is a symlink, resolve it
	// and re-check confinement before any read/write.
	check := abs
	for {
		if resolved, err := filepath.EvalSymlinks(check); err == nil {
			rroot, rerr := filepath.EvalSymlinks(rootClean)
			if rerr != nil {
				rroot = rootClean
			}
			rresolved, rerr2 := filepath.Abs(resolved)
			if rerr2 != nil {
				return "", rerr2
			}
			if rresolved != rroot && !strings.HasPrefix(rresolved, rroot+string(filepath.Separator)) {
				return "", errors.New("symlink escapes workspace")
			}
			break
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(check)
		if parent == check {
			break
		}
		check = parent
	}
	return abs, nil
}

// WriteFileWithin writes data to rel under root atomically-ish with confinement.
func WriteFileWithin(root, rel string, data []byte, perm os.FileMode) (string, error) {
	abs, err := SafeJoin(root, rel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return "", err
	}
	// Re-check after creating directories so a pre-planted symlink can't redirect.
	if _, err := SafeJoin(root, rel); err != nil {
		return "", err
	}
	if err := os.WriteFile(abs, data, perm); err != nil {
		return "", err
	}
	return abs, nil
}

// ReadFileWithin reads a file under root after confinement checks.
func ReadFileWithin(root, rel string, maxBytes int64) ([]byte, error) {
	abs, err := SafeJoin(root, rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("symlink not allowed")
	}
	if info.IsDir() {
		return nil, errors.New("path is a directory")
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxBytes)
	}
	return os.ReadFile(abs)
}
