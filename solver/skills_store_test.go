package solver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Eliahhango/Flagstone/db"
)

func TestSkillStoreListReadSave(t *testing.T) {
	dir := t.TempDir()
	svc := &Service{skillsDir: dir}
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(dir, "web.md"), []byte("# Web\nold"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PROVENANCE.md"), []byte("# Provenance"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "skip.md"), []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Bad_Name.md"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}

	list, err := svc.ListSkills()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Name != "web" || list[0].File != "web.md" || list[0].Bytes != int64(len("# Web\nold")) {
		t.Fatalf("unexpected list: %+v", list)
	}

	detail, err := svc.ReadSkill("web")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if detail.Content != "# Web\nold" || detail.Name != "web" {
		t.Fatalf("unexpected detail: %+v", detail)
	}

	if _, err := svc.ReadSkill("missing"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("missing skill error = %v, want ErrNotFound", err)
	}
	if _, err := svc.ReadSkill("provenance"); err == nil {
		t.Fatal("expected provenance read to fail")
	}
	if _, err := svc.ReadSkill("../web"); err == nil {
		t.Fatal("expected traversal read to fail")
	}

	saved, err := svc.SaveSkill(ctx, "Flagstone", "crypto", "# Crypto\nrsa")
	if err != nil {
		t.Fatalf("save create: %v", err)
	}
	if saved.Content != "# Crypto\nrsa" || saved.File != "crypto.md" || saved.Bytes != int64(len("# Crypto\nrsa")) {
		t.Fatalf("unexpected saved detail: %+v", saved)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "crypto.md")); err != nil || string(got) != "# Crypto\nrsa" {
		t.Fatalf("file content = %q, err=%v", got, err)
	}

	updated, err := svc.SaveSkill(ctx, "Flagstone", "crypto", "# Crypto\nrsa v2")
	if err != nil {
		t.Fatalf("save update: %v", err)
	}
	if updated.Content != "# Crypto\nrsa v2" {
		t.Fatalf("updated content = %q", updated.Content)
	}

	list, err = svc.ListSkills()
	if err != nil {
		t.Fatalf("list after save: %v", err)
	}
	if len(list) != 2 || list[0].Name != "crypto" || list[1].Name != "web" {
		t.Fatalf("unexpected sorted list: %+v", list)
	}

	badNames := []string{"", "provenance", "Bad", "bad_name", "../x", "a/b", strings.Repeat("a", 41), "-lead"}
	for _, name := range badNames {
		if _, err := svc.SaveSkill(ctx, "Flagstone", name, "content"); err == nil {
			t.Errorf("SaveSkill(%q) succeeded, want error", name)
		}
	}
	if _, err := svc.SaveSkill(ctx, "Flagstone", "web", ""); err == nil {
		t.Error("empty content accepted")
	}
	if _, err := svc.SaveSkill(ctx, "Flagstone", "web", "   \n\t"); err == nil {
		t.Error("whitespace content accepted")
	}
	if _, err := svc.SaveSkill(ctx, "Flagstone", "web", "bad\x00text"); err == nil {
		t.Error("NUL content accepted")
	}
	if _, err := svc.SaveSkill(ctx, "Flagstone", "web", string([]byte{0xff, 0xfe})); err == nil {
		t.Error("invalid UTF-8 content accepted")
	}
	if _, err := svc.SaveSkill(ctx, "Flagstone", "web", strings.Repeat("a", maxSkillFileBytes+1)); err == nil {
		t.Error("oversized content accepted")
	}
	if got, err := os.ReadFile(filepath.Join(dir, "web.md")); err != nil || string(got) != "# Web\nold" {
		t.Fatalf("rejected saves changed web.md: %q, err=%v", got, err)
	}
}
