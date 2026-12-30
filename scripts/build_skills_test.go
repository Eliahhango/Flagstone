package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunBuildsPlaybooksAndProvenance(t *testing.T) {
	root := t.TempDir()
	repo := "skills/vendor/naravid19-claude-ctf-skills"
	if err := os.MkdirAll(filepath.Join(root, repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, repo+"/skills/ctf-web/a.md", "  web technique  \n")
	writeTestFile(t, root, repo+"/skills/ctf-web/b.md", "second technique\n")
	writeTestFile(t, root, repo+"/skills/ctf-web/README.md", "skip me\n")
	// Duplicate source pattern for pwn appears in two categories; verify dedup
	// within a category and skip-name filtering.
	writeTestFile(t, root, repo+"/skills/ctf-pwn/overflow.md", "pwn technique\n")

	if err := run(root); err != nil {
		t.Fatalf("run: %v", err)
	}
	web, err := os.ReadFile(filepath.Join(root, "skills", "web.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(web)
	for _, want := range []string{
		"# web CTF Playbook",
		"## Source: naravid19-claude-ctf-skills/skills/ctf-web/a.md",
		"web technique",
		"## Source: naravid19-claude-ctf-skills/skills/ctf-web/b.md",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("web playbook missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "skip me") || strings.Contains(got, "web README") {
		t.Fatalf("README.md must be skipped:\n%s", got)
	}
	provBytes, err := os.ReadFile(filepath.Join(root, "skills", "PROVENANCE.md"))
	if err != nil {
		t.Fatal(err)
	}
	prov := string(provBytes)
	for _, want := range []string{
		"scripts/build_skills.go",
		"| naravid19-claude-ctf-skills |  | `unknown` |",
		"### web (`skills/web.md`)",
		"- `naravid19-claude-ctf-skills/skills/ctf-web/a.md`",
		"### pwn (`skills/pwn.md`)",
	} {
		if !strings.Contains(prov, want) {
			t.Fatalf("provenance missing %q:\n%s", want, prov)
		}
	}
	// All 13 category playbooks exist.
	for _, cat := range categories {
		if _, err := os.Stat(filepath.Join(root, "skills", cat.name+".md")); err != nil {
			t.Fatalf("missing %s playbook: %v", cat.name, err)
		}
	}
}

func TestRunTruncatesAndCapsLongContent(t *testing.T) {
	root := t.TempDir()
	repo := "skills/vendor/naravid19-claude-ctf-skills"
	if err := os.MkdirAll(filepath.Join(root, repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", maxFileText+50)
	writeTestFile(t, root, repo+"/skills/ctf-web/a.md", long)
	// Enough files to exceed the 60k category cap after block overhead.
	for _, name := range []string{"b.md", "c.md", "d.md", "e.md", "f.md", "g.md"} {
		writeTestFile(t, root, repo+"/skills/ctf-web/"+name, strings.Repeat("y", maxFileText))
	}
	if err := run(root); err != nil {
		t.Fatal(err)
	}
	web, err := os.ReadFile(filepath.Join(root, "skills", "web.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(web)
	if !strings.Contains(got, truncateNote) {
		t.Fatal("expected per-file truncation marker")
	}
	if !strings.Contains(got, "[additional sources omitted from this playbook") {
		t.Fatal("expected category cap omission note")
	}
	if len([]rune(got)) > maxCategory+len(omittedNote)+1000 {
		t.Fatalf("web playbook exceeds category cap: %d runes", len([]rune(got)))
	}
}
