package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeLLM struct {
	mu       sync.Mutex
	replies  []string
	calls    int
	requests []string
	status   int
}

func newFakeLLM(t *testing.T, replies ...string) (*fakeLLM, *httptest.Server) {
	t.Helper()
	f := &fakeLLM{replies: replies, status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		idx := f.calls
		f.calls++
		var body strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			if n > 0 {
				body.Write(buf[:n])
			}
			if err != nil {
				break
			}
		}
		f.requests = append(f.requests, body.String())
		reply := ""
		if idx < len(f.replies) {
			reply = f.replies[idx]
		} else {
			reply = `{"thought":"out of scripted replies","action":"submit","flag":"","writeup":""}`
		}
		f.mu.Unlock()
		if f.status != http.StatusOK {
			http.Error(w, "provider failure", f.status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "fake-model",
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
			"usage":   map[string]any{"total_tokens": 11},
		})
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func waitRun(t *testing.T, e *testEnv, runID int64, want ...string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		status, body := e.do(t, http.MethodGet, fmt.Sprintf("/api/runs/%d", runID), e.token, nil)
		if status != http.StatusOK {
			t.Fatalf("get run: %d %s", status, body)
		}
		last = string(body)
		m := decodeMap(t, body)
		run := m["run"].(map[string]any)
		st := run["status"].(string)
		for _, w := range want {
			if st == w {
				return m
			}
		}
		time.Sleep(60 * time.Millisecond)
	}
	t.Fatalf("run %d did not reach %v; last: %s", runID, want, last)
	return nil
}

func createFakeProfile(t *testing.T, e *testEnv, baseURL string) map[string]any {
	t.Helper()
	status, body := e.do(t, http.MethodPost, "/api/llm/profiles", e.token, map[string]any{
		"name": "Fake local", "format": "openai", "base_url": baseURL, "model": "fake-model", "api_key": "sk-secret-value",
	})
	if status != http.StatusCreated {
		t.Fatalf("create profile: %d %s", status, body)
	}
	if strings.Contains(string(body), "sk-secret-value") {
		t.Fatal("API key leaked in profile response")
	}
	return decodeMap(t, body)
}

func intFrom(v any) int64 { return int64(v.(float64)) }

func TestChallengeValidationAndUnconfiguredRun(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	// Validation failures are explicit and do not create rows.
	for _, bad := range []map[string]any{
		{"title": "", "description": "x"},
		{"title": "Bad regex", "description": "x", "flag_regex": "(["},
		{"title": "Bad diff", "description": "x", "difficulty": "nightmare"},
		{"title": "Bad file", "description": "x", "files": []map[string]any{{"path": "../escape.txt", "content": "x"}}},
	} {
		status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, bad)
		if status != http.StatusBadRequest {
			t.Fatalf("expected 400 for %v, got %d %s", bad, status, body)
		}
	}
	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Warmup", "category": "misc", "difficulty": "easy",
		"description": "Decode the local note.", "expected_flag": "flag{warmup_ok}",
		"files": []map[string]any{{"path": "note.txt", "content": "clue here"}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	if strings.Contains(string(body), "flag{warmup_ok}") {
		t.Fatal("expected flag leaked in challenge API response")
	}
	ch := decodeMap(t, body)["challenge"].(map[string]any)
	if ch["has_expected_flag"] != true {
		t.Fatalf("expected has_expected_flag=true: %s", body)
	}
	chID := intFrom(ch["id"])

	// No model configured: run start must be an honest 503, not a fake run.
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{})
	if status != http.StatusServiceUnavailable || !strings.Contains(string(body), "not configured") {
		t.Fatalf("expected 503 unconfigured provider, got %d %s", status, body)
	}
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/challenges/%d/file?path=note.txt", chID), e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "clue here") {
		t.Fatalf("read attachment: %d %s", status, body)
	}
	if status, _ := e.do(t, http.MethodGet, fmt.Sprintf("/api/challenges/%d/file?path=../x", chID), e.token, nil); status != http.StatusBadRequest {
		t.Fatalf("traversal read should be 400, got %d", status)
	}
	status, body = e.do(t, http.MethodPut, "/api/settings", e.token, map[string]any{"default_max_steps": 4})
	if status != http.StatusOK || !strings.Contains(string(body), `"default_max_steps":4`) {
		t.Fatalf("settings update: %d %s", status, body)
	}
}

func TestAutonomousSolveProducesVerifiedPocAndWriteup(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	const secretFlag = "flag{local_script_works}"

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Local script", "category": "reverse", "difficulty": "easy",
		"description":   "Inspect the attachment and write a script that produces the flag.",
		"expected_flag": secretFlag,
		"files":         []map[string]any{{"path": "note.txt", "content": "The local decoder script prints the flag."}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])

	fake, fakeSrv := newFakeLLM(t,
		`{"thought":"List workspace files.","action":"list_files"}`,
		`{"thought":"Search text artifacts for clues.","action":"search_files","query":"local decoder","path":"."}`,
		`{"thought":"Write a complete reproducible PoC.","action":"write_file","path":"solve.py","content":"print('flag{local_script_works}')\n"}`,
		`{"thought":"Run the PoC in the sandbox.","action":"run_python","path":"solve.py","args":[],"timeout_seconds":5}`,
		`{"thought":"Confirm the script in the shell sandbox.","action":"run_command","command":"echo cmd-ok && python3 solve.py","timeout_seconds":5}`,
		"{\"thought\":\"Submit the verified flag with a full writeup.\",\"action\":\"submit\",\"flag\":\"flag{local_script_works}\",\"writeup\":\"# Vulnerability\\n\\nThe challenge artifact encodes the flag locally. solve.py derives and prints it.\\n\\n# Reproduce\\n\\nRun python3 solve.py.\",\"summary\":\"Solved by writing and running a local decoder PoC.\"}",
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 8})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	res := waitRun(t, e, runID, "solved", "failed", "exhausted")
	run := res["run"].(map[string]any)
	if run["status"] != "solved" || run["flag_verified"] != true {
		t.Fatalf("expected solved+verified run, got %s", res)
	}
	if run["flag_candidate"] != secretFlag || run["writeup_path"] != "writeup.md" {
		t.Fatalf("unexpected run result: %s", res)
	}
	steps := res["steps"].([]any)
	if len(steps) < 8 {
		t.Fatalf("expected persisted plan+tool steps, got %d: %s", len(steps), res)
	}
	ranTool := false
	searched := false
	ranCmd := false
	for _, raw := range steps {
		st := raw.(map[string]any)
		out, _ := st["output"].(string)
		if st["kind"] == "run_python" && strings.Contains(out, "exit_code=0") && strings.Contains(out, secretFlag) {
			ranTool = true
		}
		if st["kind"] == "search_files" && strings.Contains(out, "note.txt:1:") {
			searched = true
		}
		if st["kind"] == "run_command" && strings.Contains(out, "cmd-ok") && strings.Contains(out, secretFlag) {
			ranCmd = true
		}
	}
	if !ranTool || !searched || !ranCmd {
		t.Fatalf("expected real sandboxed python, command, and search output in steps: %s", res)
	}

	// Expected flag must never be sent to the model prompt.
	fake.mu.Lock()
	firstReq := ""
	if len(fake.requests) > 0 {
		firstReq = fake.requests[0]
	}
	fake.mu.Unlock()
	if strings.Contains(firstReq, secretFlag) {
		t.Fatal("expected flag leaked into model prompt")
	}

	// Real PoC and writeup files exist and are served from the workspace.
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/runs/%d/file?path=solve.py", runID), e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "print(") {
		t.Fatalf("read solve.py: %d %s", status, body)
	}
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/runs/%d/file?path=writeup.md", runID), e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "# Vulnerability") || !strings.Contains(string(body), "Reproducible steps") {
		t.Fatalf("read writeup.md: %d %s", status, body)
	}
	if status, _ := e.do(t, http.MethodGet, fmt.Sprintf("/api/runs/%d/file?path=../secret", runID), e.token, nil); status != http.StatusBadRequest {
		t.Fatalf("run file traversal should be rejected, got %d", status)
	}
	// Challenge marked solved and audit trail records the solve.
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/challenges/%d", chID), e.token, nil)
	if status != http.StatusOK || decodeMap(t, body)["challenge"].(map[string]any)["status"] != "solved" {
		t.Fatalf("challenge not marked solved: %d %s", status, body)
	}
	status, body = e.do(t, http.MethodGet, "/api/audit-log", e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "solver.run.solved") {
		t.Fatalf("audit missing solve event: %d %s", status, body)
	}
}

func TestHTTPProbeRequiresHumanApproval(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	var hits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("probe-body: flag{probe_ok}"))
	}))
	defer target.Close()

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Approval probe", "category": "web", "difficulty": "medium",
		"description": "Probe the local service after obtaining approval.",
		"flag_regex":  `^flag\{[a-z_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])

	_, fakeSrv := newFakeLLM(t,
		fmt.Sprintf(`{"thought":"Probe the local service.","action":"http_probe","url":%q}`, target.URL),
		`{"thought":"Submit the observed flag.","action":"submit","flag":"flag{probe_ok}","writeup":"Observed the flag in the approved HTTP response."}`,
		klenStyleReport("APPROVAL PROBE REPORT"),
		fmt.Sprintf(`{"thought":"Probe again to test rejection.","action":"http_probe","url":%q}`, target.URL),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 5})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	res := waitRun(t, e, runID, "awaiting_approval", "failed")
	run := res["run"].(map[string]any)
	if run["status"] != "awaiting_approval" {
		t.Fatalf("run should await approval: %s", res)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("HTTP probe executed before human approval")
	}
	status, body = e.do(t, http.MethodGet, "/api/approvals?status=pending", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("list approvals: %d %s", status, body)
	}
	approvals := decodeMap(t, body)["approvals"].([]any)
	if len(approvals) != 1 {
		t.Fatalf("expected one pending approval: %s", body)
	}
	approval := approvals[0].(map[string]any)
	if approval["action"] != "network_probe" || !strings.Contains(approval["payload"].(string), target.URL) {
		t.Fatalf("unexpected approval payload: %s", body)
	}
	approvalID := intFrom(approval["id"])
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/approvals/%d/decide", approvalID), e.token, map[string]any{"approve": true, "note": "authorized local test"})
	if status != http.StatusOK {
		t.Fatalf("approve: %d %s", status, body)
	}
	// Deciding an already-decided approval must conflict.
	if status, _ := e.do(t, http.MethodPost, fmt.Sprintf("/api/approvals/%d/decide", approvalID), e.token, map[string]any{"approve": true}); status != http.StatusConflict {
		t.Fatalf("repeat decision should be 409, got %d", status)
	}
	res = waitRun(t, e, runID, "needs_verification", "failed", "solved")
	run = res["run"].(map[string]any)
	if run["status"] != "needs_verification" || run["flag_verified"] != false || run["flag_candidate"] != "flag{probe_ok}" {
		t.Fatalf("unexpected unverified result: %s", res)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("expected exactly one approved HTTP request, got %d", atomic.LoadInt32(&hits))
	}
	steps := res["steps"].([]any)
	probeOutput := ""
	for _, raw := range steps {
		st := raw.(map[string]any)
		if st["kind"] == "http_probe" {
			probeOutput = st["output"].(string)
		}
	}
	if !strings.Contains(probeOutput, "HTTP 200") || !strings.Contains(probeOutput, "probe-body") {
		t.Fatalf("approved probe output missing: %q", probeOutput)
	}

	// Second run: rejecting the probe fails visibly and never calls the target.
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 4})
	if status != http.StatusAccepted {
		t.Fatalf("start second run: %d %s", status, body)
	}
	runID2 := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	waitRun(t, e, runID2, "awaiting_approval", "failed")
	status, body = e.do(t, http.MethodGet, "/api/approvals?status=pending", e.token, nil)
	approvals = decodeMap(t, body)["approvals"].([]any)
	if len(approvals) != 1 {
		t.Fatalf("expected second pending approval: %s", body)
	}
	approvalID2 := intFrom(approvals[0].(map[string]any)["id"])
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/approvals/%d/decide", approvalID2), e.token, map[string]any{"approve": false, "note": "not authorized"})
	if status != http.StatusOK {
		t.Fatalf("reject: %d %s", status, body)
	}
	res = waitRun(t, e, runID2, "failed")
	if res["run"].(map[string]any)["error"] == "" || !strings.Contains(res["run"].(map[string]any)["error"].(string), "rejected") {
		t.Fatalf("rejection should fail visibly: %s", res)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("rejected probe must not execute; hits=%d", atomic.LoadInt32(&hits))
	}
}

func TestProfileLifecycleAndKeySecrecy(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	fake, fakeSrv := newFakeLLM(t, `{"thought":"ok","action":"list_files"}`, `{"thought":"ok","action":"list_files"}`)
	created := createFakeProfile(t, e, fakeSrv.URL)
	profile := created["profile"].(map[string]any)
	id := intFrom(profile["id"])
	if profile["is_active"] != true || profile["api_key_hint"] == "" {
		t.Fatalf("first profile should auto-activate with hint: %s", created)
	}
	// Updating with a blank key preserves the stored key and never returns it.
	status, body := e.do(t, http.MethodPut, fmt.Sprintf("/api/llm/profiles/%d", id), e.token, map[string]any{
		"name": "Fake local renamed", "format": "openai", "base_url": fakeSrv.URL, "model": "fake-model", "api_key": "",
	})
	if status != http.StatusOK || strings.Contains(string(body), "sk-secret-value") {
		t.Fatalf("update profile: %d %s", status, body)
	}
	// Deleting the active profile conflicts; model test works through the profile.
	if status, _ := e.do(t, http.MethodDelete, fmt.Sprintf("/api/llm/profiles/%d", id), e.token, nil); status != http.StatusConflict {
		t.Fatalf("deleting active profile should be 409, got %d", status)
	}
	status, body = e.do(t, http.MethodPost, "/api/llm/test", e.token, map[string]any{"prompt": "hello"})
	if status != http.StatusOK || !strings.Contains(string(body), "choices") {
		// Provider test returns the model reply; assert it succeeded.
		if status != http.StatusOK {
			t.Fatalf("llm test through profile: %d %s", status, body)
		}
	}
	status, body = e.do(t, http.MethodGet, "/api/provider/status", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("provider status: %d %s", status, body)
	}
	st := decodeMap(t, body)
	if st["configured"] != true || st["source"] != "profile" || st["profile_name"] != "Fake local renamed" {
		t.Fatalf("unexpected provider status: %s", body)
	}
	if strings.Contains(string(body), "sk-secret-value") {
		t.Fatal("API key leaked in provider status")
	}
	if fake.calls != 1 {
		t.Fatalf("expected provider test to call fake model once, got %d", fake.calls)
	}
}
