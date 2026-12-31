package solver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/provider"
)

func mustSessionPlan(t *testing.T, rawURL string) plan {
	t.Helper()
	p, err := parsePlan(fmt.Sprintf(`{"thought":"session","action":"http_session","urls":[%q]}`, rawURL))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRedirectScopeEnforcement(t *testing.T) {
	t.Run("in-scope redirect follows", func(t *testing.T) {
		var finalHits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/start" {
				http.Redirect(w, r, "/final", http.StatusFound)
				return
			}
			atomic.AddInt32(&finalHits, 1)
			_, _ = w.Write([]byte("final-in-scope"))
		}))
		defer srv.Close()
		entry, err := httpProbeScope(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		scope := []db.ApprovedScopeEntry{entry}
		out, err := executeHTTPSession(context.Background(), mustSessionPlan(t, srv.URL+"/start"), scope, "")
		if err != nil {
			t.Fatalf("in-scope redirect failed: %v out=%s", err, out)
		}
		if !strings.Contains(out, "final-in-scope") || atomic.LoadInt32(&finalHits) != 1 {
			t.Fatalf("redirect was not followed: out=%s hits=%d", out, finalHits)
		}
	})

	t.Run("out-of-scope redirect errors and is recorded", func(t *testing.T) {
		var attackerHits int32
		attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&attackerHits, 1)
			_, _ = w.Write([]byte("attacker"))
		}))
		defer attacker.Close()
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, attacker.URL+"/steal", http.StatusFound)
		}))
		defer target.Close()
		entry, err := httpProbeScope(target.URL)
		if err != nil {
			t.Fatal(err)
		}
		scope := []db.ApprovedScopeEntry{entry}

		out, err := executeHTTPSession(context.Background(), mustSessionPlan(t, target.URL+"/start"), scope, "")
		if err == nil {
			t.Fatalf("out-of-scope redirect should fail; out=%s", out)
		}
		if !strings.Contains(out, "outside approved scope") || !strings.Contains(out, attacker.URL) {
			t.Fatalf("transcript must name out-of-scope target: out=%q err=%v", out, err)
		}
		if atomic.LoadInt32(&attackerHits) != 0 {
			t.Fatalf("attacker was contacted %d times", attackerHits)
		}

		_, perr := executeHTTPProbe(context.Background(), plan{Action: "http_probe", Method: "GET", URL: target.URL + "/start"}, scope)
		if perr == nil || !strings.Contains(perr.Error(), "outside approved scope") || !strings.Contains(perr.Error(), attacker.URL) {
			t.Fatalf("http_probe redirect error = %v", perr)
		}
		if atomic.LoadInt32(&attackerHits) != 0 {
			t.Fatalf("attacker was contacted by probe %d times", attackerHits)
		}
	})

	t.Run("scheme change to different host errors", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://attacker.invalid/next", http.StatusFound)
		}))
		defer srv.Close()
		entry, err := httpProbeScope(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		out, err := executeHTTPSession(context.Background(), mustSessionPlan(t, srv.URL+"/start"), []db.ApprovedScopeEntry{entry}, "")
		if err == nil || !strings.Contains(out, "https://attacker.invalid/next") || !strings.Contains(out, "outside approved scope") {
			t.Fatalf("scheme-change redirect: out=%q err=%v", out, err)
		}
	})
}

func TestSandboxMaskingHidesFlagstoneState(t *testing.T) {
	base := t.TempDir()
	wsRoot := filepath.Join(base, "workspaces")
	workspace := filepath.Join(wsRoot, "challenges", "1")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	jwt := filepath.Join(base, "jwt.key")
	cfgFile := filepath.Join(base, "config.json")
	sockDir := filepath.Join(base, "pgsock")
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jwt, []byte("JWT-SUPER-SECRET-12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgFile, []byte(`{"database_dsn":"CONFIG-SECRET-12345"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "clue.txt"), []byte("clue-visible\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dsn := "postgres://postgres@/flagstone?host=" + sockDir + "&port=5432&sslmode=disable"
	svc := &Service{workspaceRoot: wsRoot, services: map[int64]*runningService{}, proxies: map[int64]*egressProxy{}}
	svc.SetSandboxPaths(base, jwt, cfgFile, dsn)
	if len(svc.sandboxMaskPaths()) < 4 {
		t.Fatalf("expected base/jwt/config/db socket mask paths: %v", svc.sandboxMaskPaths())
	}

	cmd := fmt.Sprintf(`cat %q 2>&1; echo SEP; cat %q 2>&1; echo SEP; cat clue.txt`, jwt, cfgFile)
	out, code, err := runCommandWithOptions(context.Background(), workspace, cmd, 8*time.Second, sandboxOptions{MaskPaths: svc.sandboxMaskPaths()})
	if err != nil || code != 0 {
		t.Fatalf("masked solver command failed: code=%d err=%v out=%s", code, err, out)
	}
	if strings.Contains(out, "JWT-SUPER-SECRET") || strings.Contains(out, "CONFIG-SECRET") {
		t.Fatalf("sandbox leaked Flagstone state: %s", out)
	}
	if !strings.Contains(out, "clue-visible") || !strings.Contains(out, "No such file") {
		t.Fatalf("expected workspace file visible and masked files missing: %s", out)
	}

	svc.services[7] = &runningService{runID: 7}
	res := svc.executeAction(context.Background(), db.Challenge{ID: 1}, db.SolverRun{ID: 7}, workspace, plan{
		Action: "run_command", Command: fmt.Sprintf(`cat %q 2>&1 || true; cat clue.txt`, jwt), TimeoutSeconds: 8,
	})
	if res.errText != "" || strings.Contains(res.output, "JWT-SUPER-SECRET") || !strings.Contains(res.output, "clue-visible") {
		t.Fatalf("solver run_command with active service did not mask jwt: %+v", res)
	}

	svc2 := &Service{workspaceRoot: wsRoot, services: map[int64]*runningService{}, proxies: map[int64]*egressProxy{}}
	svc2.SetSandboxPaths(base, jwt, cfgFile, dsn)
	ch := db.Challenge{ID: 1, Service: &db.ChallengeService{Type: "command", Command: fmt.Sprintf(
		`cat %q > leak.txt 2>&1 || true; cat %q >> leak.txt 2>&1 || true; echo CLUE >> leak.txt; cat clue.txt >> leak.txt`, jwt, cfgFile)}}
	inst, err := svc2.startChallengeService(context.Background(), ch, 1)
	if err != nil {
		t.Fatalf("start command service: %v", err)
	}
	leakPath := filepath.Join(workspace, "leak.txt")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, rerr := os.ReadFile(leakPath); rerr == nil && strings.Contains(string(data), "clue-visible") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	svc2.stopChallengeService(1)
	_ = inst
	leak, err := os.ReadFile(leakPath)
	if err != nil {
		t.Fatalf("read leak file: %v", err)
	}
	if strings.Contains(string(leak), "JWT-SUPER-SECRET") || strings.Contains(string(leak), "CONFIG-SECRET") {
		t.Fatalf("command service leaked Flagstone state: %s", leak)
	}
	if !strings.Contains(string(leak), "clue-visible") || !strings.Contains(string(leak), "No such file") {
		t.Fatalf("command service should see workspace file and miss masked files: %s", leak)
	}
}

func TestEgressProxyScope(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("allowed-target"))
	}))
	defer target.Close()
	entry, err := httpProbeScope(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startEgressProxy(1, []db.ApprovedScopeEntry{entry})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	proxyURL, _ := url.Parse(p.URL())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}}

	resp, err := client.Get(target.URL + "/inside")
	if err != nil {
		t.Fatalf("approved proxy request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "allowed-target") {
		t.Fatalf("approved proxy response: %d %s", resp.StatusCode, body)
	}

	resp, err = client.Get("http://example.invalid/outside")
	if err != nil {
		t.Fatalf("blocked proxy request transport error: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "outside approved scope") {
		t.Fatalf("non-approved host response: %d %s", resp.StatusCode, body)
	}

	conn, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, "CONNECT example.invalid:443 HTTP/1.1\r\nHost: example.invalid:443\r\n\r\n")
	line, _ := readLineBounded(conn, 512)
	_ = conn.Close()
	if !strings.Contains(string(line), "403") {
		t.Fatalf("CONNECT to non-approved host should return 403: %q", line)
	}
}

func TestTCPSessionRecvUntil(t *testing.T) {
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
		for _, part := range []string{"wel", "come\nEN", "D of turn\n"} {
			_, _ = conn.Write([]byte(part))
			time.Sleep(40 * time.Millisecond)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	start := time.Now()
	out, err := executeTCPSession(context.Background(), plan{
		Action: "tcp_session", Host: "127.0.0.1", Port: addr.Port, Framing: "recv_until",
		Exchanges: []exchange{{Data: "hi", Until: "END of turn", MaxWaitMS: 3000}},
	})
	elapsed := time.Since(start)
	if err != nil || !strings.Contains(out, "welcome") || !strings.Contains(out, "END of turn") {
		t.Fatalf("recv_until output: out=%q err=%v", out, err)
	}
	if elapsed > time.Second {
		t.Fatalf("recv_until did not return promptly after terminator: %s", elapsed)
	}

	// Regex terminator.
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	go func() {
		conn, err := ln2.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 64)
		_, _ = conn.Read(buf)
		_, _ = conn.Write([]byte("line1\nEND42\n"))
	}()
	addr2 := ln2.Addr().(*net.TCPAddr)
	out2, err := executeTCPSession(context.Background(), plan{
		Action: "tcp_session", Host: "127.0.0.1", Port: addr2.Port, Framing: "recv_until",
		Exchanges: []exchange{{Data: "x", Until: `/END\d+/`, MaxWaitMS: 2000}},
	})
	if err != nil || !strings.Contains(out2, "END42") {
		t.Fatalf("recv_until regex output: out=%q err=%v", out2, err)
	}

	// Validation.
	if _, err := parsePlan(`{"action":"tcp_session","host":"127.0.0.1","port":1,"framing":"recv_until","exchanges":[{"data":"x","until":""}]}`); err == nil {
		t.Fatal("empty until must fail")
	}
	if _, err := parsePlan(fmt.Sprintf(`{"action":"tcp_session","host":"127.0.0.1","port":1,"framing":"recv_until","exchanges":[{"data":"x","until":%q}]}`, strings.Repeat("a", 257))); err == nil {
		t.Fatal("oversized until must fail")
	}
	if _, err := parsePlan(`{"action":"tcp_session","host":"127.0.0.1","port":1,"framing":"recv_until","exchanges":[{"data":"x","until":"/[/"}]}`); err == nil {
		t.Fatal("invalid until regex must fail")
	}
	p, err := parsePlan(`{"action":"tcp_session","host":"127.0.0.1","port":1,"framing":"recv_until","exchanges":[{"data":"x","until":"OK","max_wait_ms":999999}]}`)
	if err != nil || p.Exchanges[0].MaxWaitMS != 60000 {
		t.Fatalf("max_wait_ms should clamp to 60000: %+v err=%v", p.Exchanges, err)
	}
}

func TestReadPlaybookPagingFallbackAndCharset(t *testing.T) {
	dir := t.TempDir()
	web := "START-MARKER\n" + strings.Repeat("a", 20000) + "\nMIDDLE-MARKER\n" + strings.Repeat("b", 20000) + "\nEND-MARKER\n"
	if len(web) <= 40000 {
		t.Fatalf("test playbook not large enough: %d", len(web))
	}
	if err := os.WriteFile(filepath.Join(dir, "web.md"), []byte(web), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "misc.md"), []byte("MISC-FALLBACK-MARKER"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := &Service{skillsDir: dir}
	out1, err := svc.readPlaybookPage("web", 0, 20000)
	if err != nil || !strings.Contains(out1, "START-MARKER") || !strings.Contains(out1, fmt.Sprintf("total %d bytes", len(web))) || !strings.Contains(out1, "next offset 20000") {
		t.Fatalf("page 1: %q err=%v", out1, err)
	}
	out2, err := svc.readPlaybookPage("web", 20000, 20000)
	if err != nil || !strings.Contains(out2, "MIDDLE-MARKER") {
		t.Fatalf("page 2 should contain middle marker: %q err=%v", out2, err)
	}
	out3, err := svc.readPlaybookPage("web", 40000, 20000)
	if err != nil || !strings.Contains(out3, "END-MARKER") {
		t.Fatalf("page 3 should contain end marker: %q err=%v", out3, err)
	}

	fallback, err := svc.readPlaybookPage("unknown-category", 0, 20000)
	if err != nil || !strings.Contains(fallback, "MISC-FALLBACK-MARKER") || !strings.Contains(fallback, "fallback to misc.md") {
		t.Fatalf("fallback: %q err=%v", fallback, err)
	}
	for _, bad := range []string{"../web", "Web", "web/path", "", strings.Repeat("a", 41)} {
		if _, err := svc.readPlaybookPage(bad, 0, 100); err == nil {
			t.Errorf("category %q should be rejected", bad)
		}
		if _, err := parsePlan(fmt.Sprintf(`{"action":"read_playbook","category":%q,"offset":0,"limit":100}`, bad)); err == nil {
			t.Errorf("parsePlan category %q should be rejected", bad)
		}
	}
	p, err := parsePlan(`{"action":"read_playbook","category":"web","offset":0,"limit":100}`)
	if err != nil {
		t.Fatal(err)
	}
	res := svc.executeAction(context.Background(), db.Challenge{ID: 1}, db.SolverRun{ID: 2}, t.TempDir(), p)
	if res.errText != "" || !strings.Contains(res.output, "START-MARKER") {
		t.Fatalf("read_playbook action: %+v", res)
	}
}

func TestPlaybookIndexIsCompact(t *testing.T) {
	body := "# Test\n\n## Source: pack/skill.md\n\n---\nname: skill\ndescription: helps\nlicense: MIT\n\n## Prerequisites\n" + strings.Repeat("detail ", 1000) + "\n### Technique Alpha\nDEEP-BODY-MARKER\n## Other Heading\n"
	idx := buildPlaybookIndex(body, playbookIndexMaxChars)
	if len(idx) > playbookIndexMaxChars {
		t.Fatalf("index exceeds cap: %d", len(idx))
	}
	for _, want := range []string{"Playbook index", "## Source: pack/skill.md", "## Prerequisites", "### Technique Alpha", "## Other Heading"} {
		if !strings.Contains(idx, want) {
			t.Fatalf("index missing %q: %s", want, idx)
		}
	}
	if strings.Contains(idx, "DEEP-BODY-MARKER") {
		t.Fatalf("index leaked deep body: %s", idx)
	}
}

func TestHTTPSessionPerURLOverrides(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, fmt.Sprintf("%s %s %s %s", r.URL.Path, r.Method, r.Header.Get("Content-Type"), string(body)))
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	entry, err := httpProbeScope(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p, err := parsePlan(fmt.Sprintf(`{"action":"http_session","headers":{"X-Base":"1"},"urls":[{"url":%q,"method":"POST","body":"a=1","headers":{"Content-Type":"application/x-www-form-urlencoded"}},%q]}`, srv.URL+"/login", srv.URL+"/me"))
	if err != nil {
		t.Fatalf("parse override plan: %v", err)
	}
	if len(p.Urls) != 2 || p.Urls[0].Method != "POST" || p.Urls[1].Method != "GET" {
		t.Fatalf("normalized urls: %+v", p.Urls)
	}
	out, err := executeHTTPSession(context.Background(), p, []db.ApprovedScopeEntry{entry}, "")
	if err != nil {
		t.Fatalf("execute overrides: %v out=%s", err, out)
	}
	if len(seen) != 2 || seen[0] != "/login POST application/x-www-form-urlencoded a=1" || seen[1] != "/me GET  " {
		t.Fatalf("override requests: %#v", seen)
	}
}

func TestRequestValidPlanTransportRetry(t *testing.T) {
	oldBackoff := planTransportRetryBackoff
	planTransportRetryBackoff = 5 * time.Millisecond
	defer func() { planTransportRetryBackoff = oldBackoff }()

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Errorf("hijack unsupported")
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "fake-model",
			"choices": []map[string]any{{"message": map[string]any{"content": `{"thought":"retry","action":"list_files"}`}}},
			"usage":   map[string]any{"total_tokens": 9},
		})
	}))
	defer srv.Close()
	client := provider.New(srv.URL, "fake-model", "sk-test", 5, 10000, nil)
	res, err := requestValidPlan(context.Background(), client, "BASE", 4000, "test")
	if err != nil {
		t.Fatalf("expected transport retry success, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 || res.Plan.Action != "list_files" || res.Attempts != 1 || res.Tokens != 9 {
		t.Fatalf("transport retry result: calls=%d res=%+v", calls, res)
	}

	// Context cancellation must not retry.
	var canceledCalls int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&canceledCalls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv2.Close()
	client2 := provider.New(srv2.URL, "fake-model", "sk-test", 5, 10000, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err = requestValidPlan(ctx, client2, "BASE", 4000, "test")
	if err == nil {
		t.Fatal("canceled context should fail")
	}
	if atomic.LoadInt32(&canceledCalls) != 0 || res.Attempts != 1 {
		t.Fatalf("canceled request should not retry: calls=%d res=%+v", canceledCalls, res)
	}
}

func TestPromptBudgetCompaction(t *testing.T) {
	dir := t.TempDir()
	if _, err := writeTextFile(dir, notesRelPath, []byte(strings.Repeat("note-line\n", 800)+"NOTES-TAIL-MARKER\n")); err != nil {
		t.Fatal(err)
	}
	ch := db.Challenge{Title: "Budget test", Category: "web", Difficulty: "easy", Description: "Find the flag."}
	run := db.SolverRun{ID: 1, MaxSteps: 20, StepsUsed: 3}
	playbook := "# Playbook index\n## Source: pack/web.md\n  desc\n## Technique Alpha\n" + strings.Repeat("index-line\n", 250) + "PLAYBOOK-INDEX-MARKER"
	if len(playbook) > playbookIndexMaxChars {
		playbook = playbook[:playbookIndexMaxChars]
	}
	steps := []db.SolverStep{{StepNumber: 3, Kind: "http_probe", Output: strings.Repeat("O", 3000)}}

	baseWithOptional := renderPrompt(ch, run, nil, steps, dir, playbook, 0, notesPromptBytes, playbookIndexMaxChars)
	budget := len(baseWithOptional) + 500
	full := renderPrompt(ch, run, nil, steps, dir, playbook, defaultTranscriptPromptBytes, notesPromptBytes, playbookIndexMaxChars)
	if len(full) <= budget {
		t.Fatalf("test setup did not exceed budget: full=%d budget=%d", len(full), budget)
	}
	out := buildPromptWithBudget(ch, run, nil, steps, dir, playbook, budget)
	if len(out) > budget {
		t.Fatalf("compacted prompt still over budget: len=%d budget=%d", len(out), budget)
	}
	if !strings.Contains(out, "NOTES-TAIL-MARKER") || !strings.Contains(out, "PLAYBOOK-INDEX-MARKER") {
		t.Fatalf("transcript compaction should run before notes/playbook")
	}
	if !strings.Contains(out, "Respond with the next JSON action object now.") {
		t.Fatalf("base instructions must survive compaction")
	}

	// Very small budget forces notes and playbook to shrink too.
	tiny := len(renderPrompt(ch, run, nil, steps, dir, "", 0, 0, 0)) + 200
	out2 := buildPromptWithBudget(ch, run, nil, steps, dir, playbook, tiny)
	if len(out2) > tiny {
		t.Fatalf("tiny prompt still over budget: len=%d budget=%d", len(out2), tiny)
	}
	if strings.Contains(out2, "NOTES-TAIL-MARKER") {
		t.Fatalf("notes should be dropped at tiny budget")
	}
	if !strings.Contains(out2, "Respond with the next JSON action object now.") {
		t.Fatalf("base instructions must survive tiny compaction")
	}
}

func TestCookiePersistenceAcrossHTTPSessionActions(t *testing.T) {
	var checkCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "jar-value-42", Path: "/"})
			_, _ = w.Write([]byte("set-cookie-done"))
		default:
			if c, err := r.Cookie("sid"); err == nil {
				checkCookie = c.Value
				_, _ = w.Write([]byte("cookie-sent:" + c.Value))
				return
			}
			http.Error(w, "missing cookie", http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	entry, err := httpProbeScope(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{}
	dir := t.TempDir()
	run := db.SolverRun{ID: 42, ChallengeID: 7, ApprovedScope: []db.ApprovedScopeEntry{entry}}
	p1, err := parsePlan(fmt.Sprintf(`{"thought":"set cookie","action":"http_session","urls":[%q]}`, srv.URL+"/set"))
	if err != nil {
		t.Fatal(err)
	}
	out1 := svc.executeAction(context.Background(), db.Challenge{ID: 7}, run, dir, p1)
	if out1.errText != "" || !strings.Contains(out1.output, "set-cookie-done") {
		t.Fatalf("first session failed: %+v", out1)
	}
	stateBytes, err := os.ReadFile(filepath.Join(dir, sessionStateRel))
	if err != nil || !strings.Contains(string(stateBytes), "sid") || !strings.Contains(string(stateBytes), "jar-value-42") {
		t.Fatalf("session state not persisted: err=%v data=%s", err, stateBytes)
	}
	p2, err := parsePlan(fmt.Sprintf(`{"thought":"check cookie","action":"http_session","urls":[%q]}`, srv.URL+"/check"))
	if err != nil {
		t.Fatal(err)
	}
	out2 := svc.executeAction(context.Background(), db.Challenge{ID: 7}, run, dir, p2)
	if out2.errText != "" || !strings.Contains(out2.output, "cookie-sent:jar-value-42") || checkCookie != "jar-value-42" {
		t.Fatalf("second session did not reload cookie: out=%+v seen=%q", out2, checkCookie)
	}
}

func TestEgressProxyModeHonesty(t *testing.T) {
	svc := &Service{services: map[int64]*runningService{}, proxies: map[int64]*egressProxy{}}
	svc.SetEgressMode("never")
	if p, err := svc.StartRunEgressProxy(1, nil); err != nil || p != nil {
		t.Fatalf("never mode should not start proxy: p=%v err=%v", p, err)
	}
	svc.SetEgressMode("always")
	p, err := svc.StartRunEgressProxy(1, []db.ApprovedScopeEntry{{Host: "127.0.0.1", Port: 1234, Protocol: "tcp"}})
	if err != nil || p == nil {
		t.Fatalf("always mode should start proxy: p=%v err=%v", p, err)
	}
	defer svc.StopRunEgressProxy(1)
	if got := netnsHelper(); got == "" {
		t.Log("pasta/slirp4netns absent: raw sockets inside bwrap can bypass the proxy")
	}
}
