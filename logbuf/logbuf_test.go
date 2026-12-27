package logbuf

import (
	"io"
	"strings"
	"testing"
)

func TestWriterCapturesLevelAndTag(t *testing.T) {
	r := NewRing(3)
	w := NewWriter(io.Discard, r)
	_, _ = io.WriteString(w, "2026/12/27 10:00:00 [WARN] [api] slow request\n")
	_, _ = io.WriteString(w, "2026/12/27 10:00:01 [ERROR] [agent] provider failed\n")
	_, _ = io.WriteString(w, "2026/12/27 10:00:02 plain line\n")
	lines := r.List(10)
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	if lines[0].Level != "warn" || lines[0].Tag != "api" || lines[0].Text != "slow request" {
		t.Fatalf("unexpected first line %+v", lines[0])
	}
	if lines[1].Level != "error" || lines[1].Tag != "agent" {
		t.Fatalf("unexpected second line %+v", lines[1])
	}
	// Ring keeps only the last 3 lines.
	r.Emit("info", "x", "fourth")
	lines = r.List(10)
	if len(lines) != 3 || !strings.Contains(lines[2].Text, "fourth") {
		t.Fatalf("ring cap failed: %+v", lines)
	}
}

func TestSubscribeAndHistory(t *testing.T) {
	r := NewRing(10)
	r.Emit("info", "a", "one")
	r.Emit("info", "a", "two")
	items, more := r.History(0, 1)
	if len(items) != 1 || items[0].Text != "two" || !more {
		t.Fatalf("history mismatch: %+v more=%v", items, more)
	}
	ch, cancel := r.Subscribe()
	defer cancel()
	r.Emit("warn", "b", "three")
	got := <-ch
	if got.Text != "three" || got.Level != "warn" {
		t.Fatalf("unexpected sub line %+v", got)
	}
}
