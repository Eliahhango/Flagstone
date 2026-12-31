package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCompleteFallsBackToSecondaryConnection(t *testing.T) {
	var primaryHits, fallbackHits int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&primaryHits, 1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&fallbackHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"fallback-model","choices":[{"message":{"content":"fallback ok"}}],"usage":{"total_tokens":9}}`))
	}))
	defer fallback.Close()

	r := &rec{}
	c := New(primary.URL, "primary-model", "k1", 2, 100, r)
	c.SetFallbacks([]Config{{Format: FormatOpenAI, BaseURL: fallback.URL, Model: "fallback-model", APIKey: "k2"}})
	res, err := c.Complete(context.Background(), "hi", 8)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "fallback ok" || res.TotalTokens != 9 || res.CallsUsed != 2 || res.TokensUsed != 9 {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if atomic.LoadInt32(&primaryHits) != 1 || atomic.LoadInt32(&fallbackHits) != 1 {
		t.Fatalf("expected one hit each, primary=%d fallback=%d", primaryHits, fallbackHits)
	}
	if r.calls != 2 || r.failed != 1 || r.tokens != 9 {
		t.Fatalf("unexpected usage records: %+v", r)
	}
}

func TestFallbackRespectsSharedCallBudget(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"down"}}`))
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"total_tokens":1}}`))
	}))
	defer fallback.Close()
	c := New(primary.URL, "p", "k", 1, 100, nil)
	c.SetFallbacks([]Config{{Format: FormatOpenAI, BaseURL: fallback.URL, Model: "f", APIKey: "k"}})
	_, err := c.Complete(context.Background(), "hi", 8)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected primary failure without a second attempt, got %v", err)
	}
}
