package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eliahhango/Flagstone/db"
)

// TestCampaignRetryResumesSameRun verifies that a campaign retry extends the
// existing run (keeping triage, notes, PoC files and transcript) instead of
// starting from zero context.
// TestPausedCampaignResume verifies the resume API queues a paused campaign
// and continues the paused solver run for the challenge instead of starting a
// fresh run.
func TestPausedCampaignResume(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	campaignPollInterval = 25 * time.Millisecond

	const remoteFlag = "flag{paused_campaign_resumed}"
	var solvedFlag atomic.Bool
	ctfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><input name="nonce" value="n-login"></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-ok", Path: "/"})
			http.Redirect(w, r, "/challenges", http.StatusFound)
		case r.URL.Path == "/challenges":
			_, _ = fmt.Fprint(w, `<html><script>window.init={"csrfNonce":"n-api"}</script></html>`)
		case r.URL.Path == "/api/v1/challenges":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{
				{"id": 31, "name": "Paused target", "category": "misc", "value": 100, "solved_by_me": solvedFlag.Load()},
			}})
		case r.URL.Path == "/api/v1/challenges/31":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"id": 31, "name": "Paused target", "category": "misc", "value": 100, "description": "<p>Resume the paused challenge.</p>",
			}})
		case r.URL.Path == "/api/v1/challenges/attempt":
			var body struct {
				ChallengeID int    `json:"challenge_id"`
				Submission  string `json:"submission"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			status := "incorrect"
			if body.ChallengeID == 31 && body.Submission == remoteFlag {
				status = "correct"
				solvedFlag.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"status": status}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctfd.Close()

	status, body := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Paused Resolve CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "auth_mode": "password", "password": "pw123",
		"auto_submit": true, "flag_regex": `^flag\{[a-z0-9_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	platformID := intFrom(decodeMap(t, body)["platform"].(map[string]any)["id"])

	_, fakeSrv := newFakeLLM(t,
		fmt.Sprintf(`{"thought":"Submit the recovered flag.","action":"submit","flag":%q,"writeup":"# Method\n\nResumed the paused run.","summary":"paused campaign resumed"}`, remoteFlag),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/challenges/31/import", platformID), e.token, map[string]any{"start_run": false})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("import challenge: %d %s", status, body)
	}
	challengeID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])

	ctx := context.Background()
	run, err := e.store.CreateSolverRun(ctx, challengeID, "Paused target", "misc", "resume test", 1)
	if err != nil {
		t.Fatal(err)
	}
	run.Status = "paused"
	run.Error = "interrupted by server restart"
	if err := e.store.UpdateSolverRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	camp, err := e.store.CreatePlatformCampaign(ctx, db.PlatformCampaign{
		PlatformID: platformID, Status: "paused", MaxSteps: 1, MaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/campaigns/%d/resume", camp.ID), e.token, map[string]any{})
	if status != http.StatusAccepted {
		t.Fatalf("resume campaign: %d %s", status, body)
	}
	res := waitCampaign(t, e, camp.ID, "completed", "failed", "cancelled")
	result := res["campaign"].(map[string]any)
	if result["status"] != "completed" || intFrom(result["solved"]) != 1 {
		t.Fatalf("unexpected resumed campaign result: %s", res)
	}
	runs, err := e.store.ListSolverRuns(ctx, challengeID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != run.ID || runs[0].Status != "solved" {
		t.Fatalf("expected the paused run to continue and solve, runs=%+v", runs)
	}
	if status, _ = e.do(t, http.MethodPost, fmt.Sprintf("/api/campaigns/%d/resume", camp.ID), e.token, map[string]any{}); status != http.StatusConflict {
		t.Fatalf("resuming a completed campaign should conflict, got %d", status)
	}
}

// TestResumeKeepsCumulativeTokenBudget verifies a resumed run cannot spend a
// fresh token budget after the run already used its full allowance.
func TestResumeKeepsCumulativeTokenBudget(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Budget target", "category": "misc", "description": "Solve with a bounded budget.",
		"expected_flag": "flag{budget_ok}",
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	challengeID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])
	fake, fakeSrv := newFakeLLM(t, `{"thought":"Should never run.","action":"submit","flag":"flag{budget_ok}"}`)
	createFakeProfile(t, e, fakeSrv.URL)

	ctx := context.Background()
	run, err := e.store.CreateSolverRun(ctx, challengeID, "Budget target", "misc", "budget test", 1)
	if err != nil {
		t.Fatal(err)
	}
	run.Status = "paused"
	run.TotalTokens = e.cfg.MaxTokens
	if err := e.store.UpdateSolverRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/runs/%d/resume", run.ID), e.token, map[string]any{})
	if status != http.StatusAccepted {
		t.Fatalf("resume run: %d %s", status, body)
	}
	res := waitRun(t, e, run.ID, "exhausted", "solved", "failed")
	if res["run"].(map[string]any)["status"] != "exhausted" {
		t.Fatalf("expected token-exhausted run: %s", res)
	}
	fake.mu.Lock()
	calls := fake.calls
	fake.mu.Unlock()
	if calls != 0 {
		t.Fatalf("token-exhausted resume must not call the model, calls=%d", calls)
	}
}

// TestServerShutdownPausesActiveRun verifies a clean shutdown pauses an active
// solver run so it remains resumable instead of looking cancelled.
func TestServerShutdownPausesActiveRun(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Shutdown target", "category": "misc", "description": "Wait for the model.",
		"expected_flag": "flag{shutdown_ok}",
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	challengeID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])

	started := make(chan struct{})
	release := make(chan struct{})
	blocking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer blocking.Close()
	defer close(release)
	createFakeProfile(t, e, blocking.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", challengeID), e.token, map[string]any{"max_steps": 3})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("model call did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e.srv.Shutdown(ctx)
	res := waitRun(t, e, runID, "paused", "cancelled", "failed")
	run := res["run"].(map[string]any)
	if run["status"] != "paused" || !strings.Contains(run["error"].(string), "server shutdown") {
		t.Fatalf("expected paused run after shutdown: %s", res)
	}
}

// TestCampaignPauseKeepsRunResumable verifies an operator can pause an active
// campaign without cancelling its solver run or pending approvals.
func TestCampaignPauseKeepsRunResumable(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	campaignPollInterval = 25 * time.Millisecond

	ctfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><input name="nonce" value="n-login"></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-ok", Path: "/"})
			http.Redirect(w, r, "/challenges", http.StatusFound)
		case r.URL.Path == "/challenges":
			_, _ = fmt.Fprint(w, `<html><script>window.init={"csrfNonce":"n-api"}</script></html>`)
		case r.URL.Path == "/api/v1/challenges":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{
				{"id": 41, "name": "Pause target", "category": "web", "value": 100, "solved_by_me": false},
			}})
		case r.URL.Path == "/api/v1/challenges/41":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"id": 41, "name": "Pause target", "category": "web", "value": 100, "description": "<p>Probe the service.</p>",
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctfd.Close()

	status, body := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Pause CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "password": "pw123", "auth_mode": "password",
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	platformID := intFrom(decodeMap(t, body)["platform"].(map[string]any)["id"])
	_, fakeSrv := newFakeLLM(t, `{"thought":"Probe an external host.","action":"http_probe","url":"http://198.51.100.20:8080/flag"}`)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{
		"max_steps": 2, "max_attempts": 1,
	})
	if status != http.StatusCreated {
		t.Fatalf("start campaign: %d %s", status, body)
	}
	campaignID := intFrom(decodeMap(t, body)["campaign"].(map[string]any)["id"])
	res := waitCampaign(t, e, campaignID, "waiting_approval", "failed", "completed", "cancelled")
	if res["campaign"].(map[string]any)["status"] != "waiting_approval" {
		t.Fatalf("expected campaign to wait for approval: %s", res)
	}
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/campaigns/%d/pause", campaignID), e.token, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("pause campaign: %d %s", status, body)
	}
	res = waitCampaign(t, e, campaignID, "paused", "cancelled", "failed")
	campaign := res["campaign"].(map[string]any)
	if campaign["status"] != "paused" || !strings.Contains(campaign["error"].(string), "paused by operator") {
		t.Fatalf("unexpected paused campaign: %s", res)
	}
	run, ok := res["current_run"].(map[string]any)
	if !ok || run["status"] != "paused" {
		t.Fatalf("expected paused current run: %s", res)
	}
	if pending, err := e.store.ListRunApprovals(context.Background(), "pending", 20); err != nil || len(pending) != 0 {
		t.Fatalf("pause must cancel pending approvals, pending=%v err=%v", pending, err)
	}
}

func TestApprovalTimeoutFailsRun(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Timeout approval", "category": "web", "description": "Probe the service.",
		"expected_flag": "flag{timeout_ok}",
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	challengeID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])
	_, fakeSrv := newFakeLLM(t, `{"thought":"Probe an external host.","action":"http_probe","url":"http://198.51.100.20:8080/flag"}`)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", challengeID), e.token, map[string]any{"max_steps": 2})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	waitRun(t, e, runID, "awaiting_approval")
	if n := e.srv.expireStaleApprovals(context.Background(), time.Now().Add(time.Hour)); n != 1 {
		t.Fatalf("expected one expired approval, got %d", n)
	}
	res := waitRun(t, e, runID, "failed", "solved", "awaiting_approval")
	run := res["run"].(map[string]any)
	if run["status"] != "failed" || !strings.Contains(run["error"].(string), "approval timed out") {
		t.Fatalf("expected timed-out approval to fail the run: %s", res)
	}
	if pending, err := e.store.ListRunApprovals(context.Background(), "pending", 20); err != nil || len(pending) != 0 {
		t.Fatalf("timed-out approval must not stay pending: %v err=%v", pending, err)
	}
}

func TestCampaignTokenBudgetStopsCampaign(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	campaignPollInterval = 25 * time.Millisecond

	ctfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><input name="nonce" value="n-login"></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-ok", Path: "/"})
			http.Redirect(w, r, "/challenges", http.StatusFound)
		case r.URL.Path == "/challenges":
			_, _ = fmt.Fprint(w, `<html><script>window.init={"csrfNonce":"n-api"}</script></html>`)
		case r.URL.Path == "/api/v1/challenges":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{
				{"id": 51, "name": "Budget target", "category": "misc", "value": 100, "solved_by_me": false},
			}})
		case r.URL.Path == "/api/v1/challenges/51":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"id": 51, "name": "Budget target", "category": "misc", "value": 100, "description": "<p>Use the clue.</p>",
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctfd.Close()

	status, body := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Budget CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "password": "pw123", "auth_mode": "password",
		"auto_submit": true, "flag_regex": `^flag\{[a-z0-9_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	platformID := intFrom(decodeMap(t, body)["platform"].(map[string]any)["id"])
	_, fakeSrv := newFakeLLM(t, `{"thought":"Save a note.","action":"add_note","text":"clue"}`)
	createFakeProfile(t, e, fakeSrv.URL)

	if status, _ := e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{"max_tokens": -1}); status != http.StatusBadRequest {
		t.Fatalf("negative campaign budget should be 400, got %d", status)
	}
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{
		"max_steps": 1, "max_attempts": 1, "max_tokens": 1, "max_duration_minutes": 5,
	})
	if status != http.StatusCreated {
		t.Fatalf("start campaign: %d %s", status, body)
	}
	created := decodeMap(t, body)["campaign"].(map[string]any)
	if intFrom(created["max_tokens"]) != 1 || intFrom(created["max_duration_minutes"]) != 5 {
		t.Fatalf("campaign budgets not persisted: %s", body)
	}
	campaignID := intFrom(created["id"])
	res := waitCampaign(t, e, campaignID, "failed", "completed", "cancelled")
	campaign := res["campaign"].(map[string]any)
	if campaign["status"] != "failed" || !strings.Contains(campaign["error"].(string), "token budget exhausted") {
		t.Fatalf("expected token budget failure: %s", res)
	}
	if intFrom(campaign["total_tokens"]) <= 0 {
		t.Fatalf("campaign token usage was not recorded: %s", res)
	}
}

func TestCampaignRetryResumesSameRun(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	campaignPollInterval = 25 * time.Millisecond

	const remoteFlag = "flag{resumed_in_place}"
	var solvedFlag atomic.Bool
	ctfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><input name="nonce" value="n-login"></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			_, _ = r.Cookie("session")
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-ok", Path: "/"})
			http.Redirect(w, r, "/challenges", http.StatusFound)
		case r.URL.Path == "/challenges":
			_, _ = fmt.Fprint(w, `<html><script>window.init={"csrfNonce":"n-api"}</script></html>`)
		case r.URL.Path == "/api/v1/challenges":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{
				{"id": 21, "name": "Resume target", "category": "misc", "value": 100, "solved_by_me": solvedFlag.Load()},
			}})
		case r.URL.Path == "/api/v1/challenges/21":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"id": 21, "name": "Resume target", "category": "misc", "value": 100, "description": "<p>Solve the resumed run.</p>",
			}})
		case r.URL.Path == "/api/v1/challenges/attempt":
			var body struct {
				ChallengeID int    `json:"challenge_id"`
				Submission  string `json:"submission"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			status := "incorrect"
			if body.ChallengeID == 21 && body.Submission == remoteFlag {
				status = "correct"
				solvedFlag.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"status": status}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctfd.Close()

	status, body := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Resume CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "auth_mode": "password", "password": "pw123",
		"auto_submit": true, "flag_regex": `^flag\{[a-z0-9_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	platformID := intFrom(decodeMap(t, body)["platform"].(map[string]any)["id"])

	_, fakeSrv := newFakeLLM(t,
		`{"thought":"Write a note and spend the only step.","action":"add_note","text":"clue: resume preserves context"}`,
		fmt.Sprintf(`{"thought":"Resumed run submits the verified flag.","action":"submit","flag":%q,"writeup":"# Method\n\nResumed the same run and submitted the flag.","summary":"resumed run solved"}`, remoteFlag),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{
		"max_steps": 1, "max_attempts": 2,
	})
	if status != http.StatusCreated {
		t.Fatalf("start campaign: %d %s", status, body)
	}
	campaignID := intFrom(decodeMap(t, body)["campaign"].(map[string]any)["id"])
	res := waitCampaign(t, e, campaignID, "completed", "failed", "cancelled")
	campaign := res["campaign"].(map[string]any)
	if campaign["status"] != "completed" || intFrom(campaign["solved"]) != 1 || intFrom(campaign["failed"]) != 0 {
		t.Fatalf("unexpected campaign result: %s", res)
	}

	var challengeID int64
	if err := e.store.Pool.QueryRow(context.Background(),
		`SELECT imported_challenge_id FROM platform_challenges WHERE platform_id=$1 AND remote_id='21'`, platformID).Scan(&challengeID); err != nil {
		t.Fatalf("load imported challenge: %v", err)
	}
	runs, err := e.store.ListSolverRuns(context.Background(), challengeID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected one resumed solver run, got %d", len(runs))
	}
	if runs[0].Status != "solved" || !runs[0].FlagVerified || runs[0].MaxSteps < 2 {
		t.Fatalf("unexpected resumed run state: %+v", runs[0])
	}
	steps, err := e.store.ListSolverSteps(context.Background(), runs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	noteKept := false
	for _, st := range steps {
		if st.Kind == "add_note" && strings.Contains(st.Input, "resume preserves context") {
			noteKept = true
		}
	}
	if !noteKept {
		t.Fatal("resumed run lost its earlier note step/transcript")
	}
}
