package solver

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/provider"
)

func TestParsePlanTrailingGarbageRejected(t *testing.T) {
	for _, bad := range []string{
		`{"action":"list_files"} trailing`,
		`{"action":"list_files"}{"action":"list_files"}`,
		`{"action":"list_files"} 123`,
	} {
		if _, err := parsePlan(bad); err == nil {
			t.Fatalf("expected trailing garbage rejection for %q", bad)
		}
	}
}

func TestRequestValidPlanParseRetry(t *testing.T) {
	var calls int32
	var secondPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		raw, _ := io.ReadAll(r.Body)
		if n == 2 {
			secondPrompt = string(raw)
		}
		reply := `sorry, I cannot do JSON`
		if n == 2 {
			reply = `{"thought":"fixed","action":"list_files"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "fake-model",
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
			"usage":   map[string]any{"total_tokens": 11},
		})
	}))
	defer srv.Close()
	client := provider.New(srv.URL, "fake-model", "sk-test", 5, 10000, nil)
	res, err := requestValidPlan(context.Background(), client, "BASE PROMPT", 4000, "test")
	if err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if res.Attempts != 2 || res.Plan.Action != "list_files" || res.Tokens != 22 {
		t.Fatalf("unexpected retry result: %+v", res)
	}
	if !strings.Contains(secondPrompt, "previous reply was invalid JSON") {
		t.Fatalf("retry prompt missing parse error: %s", secondPrompt)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 model calls, got %d", calls)
	}
}

func TestRequestValidPlanExhaustsRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "fake-model",
			"choices": []map[string]any{{"message": map[string]any{"content": "not json at all"}}},
			"usage":   map[string]any{"total_tokens": 7},
		})
	}))
	defer srv.Close()
	client := provider.New(srv.URL, "fake-model", "sk-test", 5, 10000, nil)
	res, err := requestValidPlan(context.Background(), client, "BASE", 4000, "test")
	if err == nil || !strings.Contains(err.Error(), "could not be parsed") {
		t.Fatalf("expected unparseable error, got %v", err)
	}
	if res.Attempts != 3 || res.Tokens != 21 {
		t.Fatalf("expected 3 attempts and accumulated tokens, got %+v", res)
	}
}

func TestNotesPersistAndPromptInjection(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := addWorkspaceNote(dir, "", 1); err == nil {
		t.Fatal("empty note must fail")
	}
	if _, _, err := addWorkspaceNote(dir, "first finding", 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := addWorkspaceNote(dir, "second finding", 2); err != nil {
		t.Fatal(err)
	}
	notes, err := readWorkspaceNotes(dir)
	if err != nil || !strings.Contains(notes, "first finding") || !strings.Contains(notes, "second finding") {
		t.Fatalf("notes content: %q %v", notes, err)
	}
	injected := notesPrompt(dir)
	if !strings.Contains(injected, "first finding") || !strings.Contains(injected, "second finding") {
		t.Fatalf("notes prompt section: %q", injected)
	}
	// Condensed prompt section keeps only the trailing ~4KB.
	long := strings.Repeat("old-note-line\n", 600) + "tail-marker\n"
	if _, err := writeTextFile(dir, notesRelPath, []byte(long)); err != nil {
		t.Fatal(err)
	}
	injected = notesPrompt(dir)
	if len(injected) > notesPromptBytes || !strings.Contains(injected, "tail-marker") {
		t.Fatalf("notes prompt should cap at %d bytes and keep tail (len=%d)", notesPromptBytes, len(injected))
	}
}

func TestNotesActions(t *testing.T) {
	dir := t.TempDir()
	s := &Service{}
	ch := db.Challenge{ID: 1, Title: "notes"}
	run := db.SolverRun{ID: 2, StepsUsed: 3}
	out := s.executeAction(context.Background(), ch, run, dir, plan{Action: "add_note", Text: "remember this"})
	if out.errText != "" || !strings.Contains(out.output, "notes.md") {
		t.Fatalf("add_note outcome: %+v", out)
	}
	out = s.executeAction(context.Background(), ch, run, dir, plan{Action: "read_notes"})
	if out.errText != "" || !strings.Contains(out.output, "remember this") {
		t.Fatalf("read_notes outcome: %+v", out)
	}
}

func TestTriageDeterministicFacts(t *testing.T) {
	dir := t.TempDir()
	if _, err := writeTextFile(dir, "clue.txt", []byte("hello triage\nflag hint inside\n")); err != nil {
		t.Fatal(err)
	}
	out, files, err := runTriage(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "clue.txt" {
		t.Fatalf("triage files: %v", files)
	}
	for _, want := range []string{"### clue.txt", "sha256:", "entropy(", "text preview:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("triage missing %q:\n%s", want, out)
		}
	}
}

func TestFlagRegexOverridesDefault(t *testing.T) {
	ch := db.Challenge{FlagRegex: `^CTF-[0-9]+$`}
	ok, err := flagMatchesFormat(ch, "CTF-12345")
	if err != nil || !ok {
		t.Fatalf("custom regex should match: ok=%v err=%v", ok, err)
	}
	ok, err = flagMatchesFormat(ch, "flag{plain}")
	if err != nil || ok {
		t.Fatalf("custom regex must override default: ok=%v err=%v", ok, err)
	}
	ok, err = flagMatchesFormat(db.Challenge{}, "flag{plain}")
	if err != nil || !ok {
		t.Fatalf("default regex should still work without FlagRegex: ok=%v err=%v", ok, err)
	}
	if _, err := flagMatchesFormat(db.Challenge{FlagRegex: "(["}, "x"); err == nil {
		t.Fatal("invalid regex should return an error")
	}
}

func TestHTTPSessionScopeAndCookieJar(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc123", Path: "/"})
			_, _ = w.Write([]byte("set-cookie-done"))
			return
		}
		c, err := r.Cookie("sid")
		if err != nil || c.Value != "abc123" {
			http.Error(w, "missing cookie", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("cookie-sent"))
	}))
	defer srv.Close()

	scopeEntry, err := httpProbeScope(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	run := db.SolverRun{ID: 1, ApprovedScope: []db.ApprovedScopeEntry{scopeEntry}}
	p, err := parsePlan(fmt.Sprintf(`{"thought":"session","action":"http_session","urls":[%q,%q]}`, srv.URL+"/set", srv.URL+"/check"))
	if err != nil {
		t.Fatal(err)
	}
	targets, err := sessionScopeEntries(p)
	if err != nil || !scopeContainsAll(run.ApprovedScope, targets) {
		t.Fatalf("approved scope should cover session: targets=%v err=%v", targets, err)
	}
	s := &Service{}
	out := s.executeAction(context.Background(), db.Challenge{ID: 1}, run, t.TempDir(), p)
	if out.errText != "" {
		t.Fatalf("http_session failed: %+v", out)
	}
	if !strings.Contains(out.output, "set-cookie-done") || !strings.Contains(out.output, "cookie-sent") {
		t.Fatalf("http_session cookie jar output: %s", out.output)
	}
	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("expected 2 requests, got %d", hits)
	}
	// Outside-scope target is not covered and would require approval.
	outside, _ := httpProbeScope("http://127.0.0.1:1")
	if scopeContainsAll(run.ApprovedScope, []db.ApprovedScopeEntry{outside}) {
		t.Fatal("outside target must not be in scope")
	}
	// Adding scope is deduplicated.
	scope, added := addScopeEntries(run.ApprovedScope, []db.ApprovedScopeEntry{scopeEntry, outside})
	if len(added) != 1 || len(scope) != 2 {
		t.Fatalf("scope merge: scope=%v added=%v", scope, added)
	}
}

func TestTCPSessionFraming(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 64)
		n, _ := conn.Read(buf)
		line := strings.TrimSpace(string(buf[:n]))
		if line == "len" {
			payload := []byte("framed")
			var hdr [4]byte
			binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
			_, _ = conn.Write(append(hdr[:], payload...))
			return
		}
		_, _ = conn.Write([]byte("echo:" + line + "\n"))
	}()
	addr := ln.Addr().(*net.TCPAddr)
	out, err := executeTCPSession(context.Background(), plan{
		Action: "tcp_session", Host: "127.0.0.1", Port: addr.Port, Framing: "line",
		Exchanges: []exchange{{Data: "ping\n", WaitMS: 500}},
	})
	if err != nil || !strings.Contains(out, "echo:ping") {
		t.Fatalf("tcp line session: out=%q err=%v", out, err)
	}
}

func TestTCPSessionLength4Framing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 64)
		_, _ = conn.Read(buf)
		payload := []byte("framed")
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
		_, _ = conn.Write(append(hdr[:], payload...))
	}()
	addr := ln.Addr().(*net.TCPAddr)
	out, err := executeTCPSession(context.Background(), plan{
		Action: "tcp_session", Host: "127.0.0.1", Port: addr.Port, Framing: "length4",
		Exchanges: []exchange{{Data: "req", WaitMS: 500}},
	})
	if err != nil || !strings.Contains(out, "framed") {
		t.Fatalf("tcp length4 session: out=%q err=%v", out, err)
	}
}

func TestRunCommandTimeoutHonored(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	_, _, err := runCommand(context.Background(), dir, "sleep 2", 200*time.Millisecond, false)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout took too long: %s", time.Since(start))
	}
}
