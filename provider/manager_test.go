package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestManagerEnvFallbackAndProfileSwitch(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/v1/messages") {
			if r.Header.Get("x-api-key") != "anthropic-key" || r.Header.Get("anthropic-version") == "" {
				t.Errorf("missing anthropic headers: %v", r.Header)
			}
			_, _ = w.Write([]byte(`{"model":"claude-test","content":[{"type":"text","text":"claude ok"}],"usage":{"input_tokens":2,"output_tokens":3}}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"env-model","choices":[{"message":{"content":"env ok"}}],"usage":{"total_tokens":5}}`))
	}))
	defer srv.Close()

	r := &rec{}
	m := NewManager(Config{Format: FormatOpenAI, BaseURL: srv.URL, Model: "env-model", APIKey: "env-key"}, 2, 100, r)
	st := m.Status()
	if !st.Configured || st.Source != "environment" || st.Model != "env-model" {
		t.Fatalf("unexpected env status %+v", st)
	}
	res, err := m.Complete(context.Background(), "hi", 8)
	if err != nil || res.Content != "env ok" {
		t.Fatalf("env complete: %+v %v", res, err)
	}

	m.UseProfile("claude", Config{Format: FormatAnthropic, BaseURL: srv.URL, Model: "claude-test", APIKey: "anthropic-key"})
	st = m.Status()
	if st.Source != "profile" || st.ProfileName != "claude" || st.Format != FormatAnthropic || st.Model != "claude-test" {
		t.Fatalf("unexpected profile status %+v", st)
	}
	res, err = m.Complete(context.Background(), "hi", 8)
	if err != nil || res.Content != "claude ok" || res.TotalTokens != 5 {
		t.Fatalf("profile complete: %+v %v", res, err)
	}

	clone, ok := m.CloneForRun(1, 100)
	if !ok {
		t.Fatal("expected configured clone")
	}
	if clone == m.currentClientForTest() {
		t.Fatal("clone must be independent")
	}
	if _, err := clone.Complete(context.Background(), "hi", 8); err != nil {
		t.Fatal(err)
	}
	if _, err := clone.Complete(context.Background(), "hi", 8); err == nil {
		t.Fatal("expected clone budget exhausted")
	}
	// Shared manager budget must be unaffected by the clone's exhaustion.
	if _, err := m.Complete(context.Background(), "hi", 8); err != nil {
		t.Fatalf("shared manager should still work: %v", err)
	}

	m.UseEnvironment()
	st = m.Status()
	if st.Source != "environment" || st.ProfileName != "" || st.Model != "env-model" {
		t.Fatalf("unexpected environment status after revert %+v", st)
	}

	var none Manager
	none = *NewManager(Config{}, 1, 10, nil)
	if none.Configured() {
		t.Fatal("empty manager must be unconfigured")
	}
	if _, ok := none.CloneForRun(1, 10); ok {
		t.Fatal("unconfigured manager must not clone")
	}
}

func (m *Manager) currentClientForTest() *Client {
	c, _, _ := m.current()
	return c
}

func TestManagerLocalOllamaKeyless(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected auth header for keyless local endpoint")
		}
		_, _ = w.Write([]byte(`{"model":"llama3","message":{"content":"local ok"},"prompt_eval_count":4,"eval_count":2}`))
	}))
	defer srv.Close()
	m := NewManager(Config{Format: FormatOllama, BaseURL: srv.URL, Model: "llama3"}, 2, 100, nil)
	st := m.Status()
	if !st.Configured || !st.KeyOptional || st.Source != "environment" {
		t.Fatalf("unexpected ollama status %+v", st)
	}
	res, err := m.Complete(context.Background(), "hi", 8)
	if err != nil || res.Content != "local ok" || res.TotalTokens != 6 {
		t.Fatalf("ollama complete: %+v %v", res, err)
	}
}
