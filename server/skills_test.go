package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsAPI(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	skillsDir := filepath.Join(e.cfg.BaseDir, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, "web.md"), []byte("# Web\nold"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, "PROVENANCE.md"), []byte("# Provenance"), 0o644); err != nil {
		t.Fatal(err)
	}

	if status, _ := e.do(t, http.MethodGet, "/api/skills", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status = %d, want 401", status)
	}

	status, body := e.do(t, http.MethodGet, "/api/skills", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d body=%s", status, body)
	}
	listResp := decodeMap(t, body)
	if listResp["skills_dir"] != skillsDir {
		t.Fatalf("skills_dir = %v, want %s", listResp["skills_dir"], skillsDir)
	}
	skills, _ := listResp["skills"].([]any)
	if len(skills) != 1 {
		t.Fatalf("skills = %s, want only web", body)
	}
	web, _ := skills[0].(map[string]any)
	if web["name"] != "web" || web["file"] != "web.md" {
		t.Fatalf("unexpected skill metadata: %s", body)
	}

	status, body = e.do(t, http.MethodGet, "/api/skills/web", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("get status = %d body=%s", status, body)
	}
	gotSkill, _ := decodeMap(t, body)["skill"].(map[string]any)
	if gotSkill["content"] != "# Web\nold" {
		t.Fatalf("content = %v", gotSkill["content"])
	}

	status, body = e.do(t, http.MethodPut, "/api/skills/web", e.token, map[string]any{"content": "# Web\nnew playbook"})
	if status != http.StatusOK {
		t.Fatalf("put status = %d body=%s", status, body)
	}
	updated, _ := decodeMap(t, body)["skill"].(map[string]any)
	if updated["content"] != "# Web\nnew playbook" {
		t.Fatalf("put content = %v", updated["content"])
	}
	if disk, err := os.ReadFile(filepath.Join(skillsDir, "web.md")); err != nil || string(disk) != "# Web\nnew playbook" {
		t.Fatalf("disk content = %q err=%v", disk, err)
	}

	status, body = e.do(t, http.MethodPut, "/api/skills/crypto", e.token, map[string]any{"content": "# Crypto\nnew category"})
	if status != http.StatusOK {
		t.Fatalf("create status = %d body=%s", status, body)
	}

	status, body = e.do(t, http.MethodGet, "/api/skills", e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"name":"crypto"`) || !strings.Contains(string(body), `"name":"web"`) {
		t.Fatalf("list after save status=%d body=%s", status, body)
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   any
		want   int
	}{
		{"missing", http.MethodGet, "/api/skills/missing", nil, http.StatusNotFound},
		{"reserved get", http.MethodGet, "/api/skills/provenance", nil, http.StatusBadRequest},
		{"reserved put", http.MethodPut, "/api/skills/provenance", map[string]any{"content": "x"}, http.StatusBadRequest},
		{"bad name", http.MethodPut, "/api/skills/BadName", map[string]any{"content": "x"}, http.StatusBadRequest},
		{"empty content", http.MethodPut, "/api/skills/web", map[string]any{"content": "  "}, http.StatusBadRequest},
		{"missing content", http.MethodPut, "/api/skills/web", map[string]any{}, http.StatusBadRequest},
	} {
		status, body := e.do(t, tc.method, tc.path, e.token, tc.body)
		if status != tc.want {
			t.Errorf("%s: status = %d, want %d (body=%s)", tc.name, status, tc.want, body)
		}
	}
	if disk, err := os.ReadFile(filepath.Join(skillsDir, "web.md")); err != nil || string(disk) != "# Web\nnew playbook" {
		t.Fatalf("rejected puts changed web.md: %q err=%v", disk, err)
	}
	if _, err := os.Stat(filepath.Join(skillsDir, "provenance.md")); !os.IsNotExist(err) {
		t.Fatalf("reserved provenance.md was created: %v", err)
	}

	status, body = e.do(t, http.MethodGet, "/api/audit-log?limit=50", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("audit status = %d body=%s", status, body)
	}
	audit := string(body)
	for _, want := range []string{`"action":"skill.update"`, `"action":"skill.create"`, `"target":"skill:web"`, `"target":"skill:crypto"`} {
		if !strings.Contains(audit, want) {
			t.Errorf("audit log missing %s: %s", want, audit)
		}
	}
}
