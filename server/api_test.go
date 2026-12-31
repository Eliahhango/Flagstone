package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Eliahhango/Flagstone/config"
	"github.com/Eliahhango/Flagstone/db"
)

type testEnv struct {
	ts    *httptest.Server
	srv   *Server
	store *db.DB
	cfg   config.Config
	token string
	root  string
}

func setupEnv(t *testing.T) *testEnv {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("FLAGSTONE_TEST_DSN"))
	if dsn == "" {
		t.Skip("FLAGSTONE_TEST_DSN not set; skipping PostgreSQL-backed API tests")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		store.Close()
		t.Fatalf("migrate: %v", err)
	}
	if _, err := store.Pool.Exec(ctx, `TRUNCATE settings, approvals, solver_steps, solver_runs, findings, platform_campaigns, challenges, audit_log, provider_usage, llm_profiles, platform_challenges, platforms RESTART IDENTITY CASCADE`); err != nil {
		store.Close()
		t.Fatalf("truncate: %v", err)
	}
	dir := t.TempDir()
	cfg := config.Config{
		BaseDir:       dir,
		WorkspaceRoot: filepath.Join(dir, "workspaces"),
		JWTKeyPath:    filepath.Join(dir, "jwt.key"),
		MaxSteps:      20,
		MaxBodyBytes:  1 << 20,
		MaxCalls:      2,
		MaxTokens:     2000,
	}
	if err := os.MkdirAll(cfg.WorkspaceRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, store)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		store.Close()
	})
	return &testEnv{ts: ts, srv: srv, store: store, cfg: cfg, root: cfg.WorkspaceRoot}
}

func (e *testEnv) auth(t *testing.T) {
	t.Helper()
	status, body := e.do(t, http.MethodPost, "/api/auth/init", "", map[string]any{"password": "correct-horse-battery"})
	if status != http.StatusOK {
		t.Fatalf("init status %d body=%s", status, body)
	}
	status, body = e.do(t, http.MethodPost, "/api/auth/login", "", map[string]any{"password": "correct-horse-battery"})
	if status != http.StatusOK {
		t.Fatalf("login status %d body=%s", status, body)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Token == "" {
		t.Fatalf("login token missing: %v %s", err, body)
	}
	e.token = out.Token
}

func (e *testEnv) do(t *testing.T, method, path, token string, body any) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, e.ts.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	_, _ = out.ReadFrom(resp.Body)
	return resp.StatusCode, out.Bytes()
}

func decodeMap(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return m
}

func idOf(t *testing.T, v any) int64 {
	t.Helper()
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("not a number: %#v", v)
	}
	return int64(f)
}
