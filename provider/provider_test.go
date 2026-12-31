package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type rec struct {
	mu     sync.Mutex
	calls  int
	tokens int
	failed int
}

func (r *rec) RecordProviderUsage(_ context.Context, _, _ string, tokens int, ok bool, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.tokens += tokens
	if !ok {
		r.failed++
	}
	return nil
}

func TestUnconfiguredFailsHonestly(t *testing.T) {
	c := New("", "", "", 2, 100, nil)
	if c.Configured() {
		t.Fatal("expected unconfigured")
	}
	if _, err := c.Complete(context.Background(), "hi", 8); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestCompleteAndBudget(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatal("missing bearer key")
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Model != "test-model" {
			t.Fatalf("unexpected model %s", req.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"test-model","choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":7}}`))
	}))
	defer srv.Close()

	r := &rec{}
	c := New(srv.URL, "test-model", "test-key", 2, 100, r)
	res, err := c.Complete(context.Background(), "hello", 16)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "OK" || res.TotalTokens != 7 || res.CallsUsed != 1 || res.TokensUsed != 7 {
		t.Fatalf("unexpected result %+v", res)
	}
	if _, err := c.Complete(context.Background(), "hello", 16); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(context.Background(), "hello", 16); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected budget exceeded, got %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 HTTP requests, got %d", requests)
	}
	if r.calls != 2 || r.tokens != 14 || r.failed != 0 {
		t.Fatalf("unexpected usage record %+v", r)
	}
}

func TestTransientHTTPErrorRetriesSingleConnection(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":7}}`))
	}))
	defer srv.Close()
	old := providerRetryBackoff
	providerRetryBackoff = time.Millisecond
	defer func() { providerRetryBackoff = old }()
	r := &rec{}
	c := New(srv.URL, "m", "k", 3, 100, r)
	res, err := c.Complete(context.Background(), "hi", 8)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "OK" || res.CallsUsed != 2 || atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("expected retry then success, result=%+v hits=%d", res, hits)
	}
	if r.failed != 1 || r.calls != 2 {
		t.Fatalf("unexpected usage records: %+v", r)
	}
}

func TestRetryAfterHeaderIsHonored(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":3}}`))
	}))
	defer srv.Close()
	old := providerRetryBackoff
	providerRetryBackoff = 5 * time.Second
	defer func() { providerRetryBackoff = old }()
	start := time.Now()
	c := New(srv.URL, "m", "k", 3, 100, nil)
	res, err := c.Complete(context.Background(), "hi", 8)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "OK" || atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("unexpected result=%+v hits=%d", res, hits)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Retry-After: 0 should retry immediately, took %s", elapsed)
	}
}

func TestParseRetryAfterHTTPDate(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	when := now.Add(3 * time.Second).Format(http.TimeFormat)
	d, ok := parseRetryAfter(when, now)
	if !ok || d != 3*time.Second {
		t.Fatalf("expected 3s from HTTP date, got %s ok=%v", d, ok)
	}
}

func TestClientErrorDoesNotRetry(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request"}}`))
	}))
	defer srv.Close()
	old := providerRetryBackoff
	providerRetryBackoff = time.Millisecond
	defer func() { providerRetryBackoff = old }()
	c := New(srv.URL, "m", "k", 3, 100, nil)
	if _, err := c.Complete(context.Background(), "hi", 8); err == nil {
		t.Fatal("expected 400 error")
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("400 should not be retried, hits=%d", hits)
	}
}

func TestProviderErrorRecorded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer srv.Close()
	r := &rec{}
	c := New(srv.URL, "m", "k", 1, 100, r)
	_, err := c.Complete(context.Background(), "x", 8)
	if err == nil || r.failed != 1 || r.calls != 1 {
		t.Fatalf("expected recorded failure, err=%v rec=%+v", err, r)
	}
}
