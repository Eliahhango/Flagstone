package security

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateSlug(t *testing.T) {
	valid := []string{"ab", "my-app", "site-2026", "a1"}
	for _, s := range valid {
		if err := ValidateSlug(s); err != nil {
			t.Fatalf("expected %q valid: %v", s, err)
		}
	}
	invalid := []string{"", "a", "My-App", "../x", "a--b", "a-", "site_1", "a/b", "a.b"}
	for _, s := range invalid {
		if err := ValidateSlug(s); err == nil {
			t.Fatalf("expected %q invalid", s)
		}
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"../x", "a/../../x", "/etc/passwd", ""} {
		if rel == "" {
			if _, err := SafeJoin(root, rel); err != nil {
				t.Fatalf("root itself should be allowed: %v", err)
			}
			continue
		}
		if _, err := SafeJoin(root, rel); err == nil {
			t.Fatalf("expected %q to be rejected", rel)
		}
	}
	if _, err := SafeJoin(root, "a/b/c.txt"); err != nil {
		t.Fatalf("valid nested path failed: %v", err)
	}
}

func TestSafeJoinRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := SafeJoin(root, "link/secret.txt"); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
	if _, err := WriteFileWithin(root, "link/secret.txt", []byte("x"), 0o600); err == nil {
		t.Fatal("expected write through symlink to be rejected")
	}
	if _, err := os.Stat(filepath.Join(outside, "secret.txt")); !os.IsNotExist(err) {
		t.Fatal("file was written outside root")
	}
}

func TestWriteAndReadWithin(t *testing.T) {
	root := t.TempDir()
	abs, err := WriteFileWithin(root, "site/index.html", []byte("<h1>ok</h1>"), 0o640)
	if err != nil {
		t.Fatal(err)
	}
	if abs != filepath.Join(root, "site", "index.html") {
		t.Fatalf("unexpected path %s", abs)
	}
	data, err := ReadFileWithin(root, "site/index.html", 1024)
	if err != nil || string(data) != "<h1>ok</h1>" {
		t.Fatalf("read failed: %v %q", err, data)
	}
	if _, err := ReadFileWithin(root, "site/index.html", 3); err == nil {
		t.Fatal("expected size cap error")
	}
}
