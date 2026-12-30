package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResumeAfterExhausted(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Resume after exhausted", "category": "misc", "difficulty": "easy",
		"description": "Resume test challenge.", "expected_flag": "flag{resumed_ok}",
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])
	_, fakeSrv := newFakeLLM(t,
		`{"thought":"List files first.","action":"list_files"}`,
		`{"thought":"Submit the flag.","action":"submit","flag":"flag{resumed_ok}","writeup":"# Resume\n\nSolved after an explicit resume."}`,
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 1})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	res := waitRun(t, e, runID, "exhausted")
	run := res["run"].(map[string]any)
	if intFrom(run["steps_used"]) != 1 || intFrom(run["max_steps"]) != 1 {
		t.Fatalf("expected 1/1 exhausted run: %s", res)
	}

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/runs/%d/resume", runID), e.token, map[string]any{})
	if status != http.StatusAccepted {
		t.Fatalf("resume run: %d %s", status, body)
	}
	res = waitRun(t, e, runID, "solved", "failed", "exhausted", "needs_verification")
	run = res["run"].(map[string]any)
	if run["status"] != "solved" || run["flag_verified"] != true {
		t.Fatalf("expected solved after resume: %s", res)
	}
	if intFrom(run["max_steps"]) <= 1 {
		t.Fatalf("resume must reserve extra steps: %s", res)
	}
	status, body = e.do(t, http.MethodGet, "/api/audit-log", e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "solver.run.resume") {
		t.Fatalf("audit missing solver.run.resume: %d %s", status, body)
	}
}

func TestSessionWithinApprovedScopeNeedsNoSecondApproval(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	var hits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte("session-ok flag{session_scope_ok}"))
	}))
	defer target.Close()

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Scoped session", "category": "web", "difficulty": "medium",
		"description": "Use an approved session against the local service.",
		"flag_regex":  `^flag\{[a-z_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])
	_, fakeSrv := newFakeLLM(t,
		fmt.Sprintf(`{"thought":"Probe the target once for approval.","action":"http_probe","url":%q}`, target.URL+"/start"),
		fmt.Sprintf(`{"thought":"Use a session within approved scope.","action":"http_session","method":"GET","urls":[%q,%q]}`, target.URL+"/a", target.URL+"/b"),
		`{"thought":"Submit observed flag.","action":"submit","flag":"flag{session_scope_ok}","writeup":"Observed through the approved session."}`,
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 6})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	res := waitRun(t, e, runID, "awaiting_approval")
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("probe executed before approval")
	}
	status, body = e.do(t, http.MethodGet, "/api/approvals?status=pending", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("list approvals: %d %s", status, body)
	}
	approvals := decodeMap(t, body)["approvals"].([]any)
	if len(approvals) != 1 {
		t.Fatalf("expected one pending approval: %s", body)
	}
	approvalID := intFrom(approvals[0].(map[string]any)["id"])
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/approvals/%d/decide", approvalID), e.token, map[string]any{"approve": true, "note": "scope test"})
	if status != http.StatusOK {
		t.Fatalf("approve: %d %s", status, body)
	}
	res = waitRun(t, e, runID, "needs_verification", "solved", "failed", "awaiting_approval")
	run := res["run"].(map[string]any)
	if run["status"] == "awaiting_approval" {
		t.Fatalf("session inside approved scope triggered a second approval: %s", res)
	}
	scope, _ := run["approved_scope"].([]any)
	if len(scope) == 0 {
		t.Fatalf("approved scope not persisted on run: %s", res)
	}
	if atomic.LoadInt32(&hits) != 3 {
		t.Fatalf("expected 1 approved probe + 2 session requests = 3 hits, got %d", atomic.LoadInt32(&hits))
	}
	status, body = e.do(t, http.MethodGet, "/api/approvals?status=pending", e.token, nil)
	if status != http.StatusOK || decodeMap(t, body)["pending_count"].(float64) != 0 {
		t.Fatalf("expected no pending approvals after scoped session: %d %s", status, body)
	}
	foundSession := false
	for _, raw := range res["steps"].([]any) {
		st := raw.(map[string]any)
		if st["kind"] == "http_session" && strings.Contains(st["output"].(string), "flag{session_scope_ok}") && st["error"] == "" {
			foundSession = true
		}
	}
	if !foundSession {
		t.Fatalf("expected real http_session step output in transcript: %s", res)
	}
}

func TestParseRetryDoesNotConsumeStepBudget(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Parse retry", "category": "misc", "difficulty": "easy",
		"description": "Invalid replies must not consume the step budget.", "expected_flag": "flag{unused}",
		"files": []map[string]any{{"path": "a.txt", "content": "hello"}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])
	fake, fakeSrv := newFakeLLM(t,
		`this is not valid json`,
		`{"thought":"List after parse retry.","action":"list_files"}`,
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 1})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	res := waitRun(t, e, runID, "exhausted", "failed")
	run := res["run"].(map[string]any)
	if run["status"] != "exhausted" || intFrom(run["steps_used"]) != 1 {
		t.Fatalf("parse retry should not consume extra step budget: %s", res)
	}
	if fake.calls != 2 {
		t.Fatalf("expected invalid + retried model call (2), got %d", fake.calls)
	}
	sawList := false
	for _, raw := range res["steps"].([]any) {
		st := raw.(map[string]any)
		switch st["kind"] {
		case "list_files":
			sawList = true
		case "plan":
			if st["error"] != "" {
				t.Fatalf("parse retry created an error plan step even though retry succeeded: %s", res)
			}
		}
	}
	if !sawList {
		t.Fatalf("retried valid action did not execute: %s", res)
	}
}
