package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitCampaign(t *testing.T, e *testEnv, campaignID int64, want ...string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		status, body := e.do(t, http.MethodGet, fmt.Sprintf("/api/campaigns/%d", campaignID), e.token, nil)
		if status != http.StatusOK {
			t.Fatalf("get campaign: %d %s", status, body)
		}
		last = string(body)
		m := decodeMap(t, body)
		c := m["campaign"].(map[string]any)
		st := c["status"].(string)
		for _, w := range want {
			if st == w {
				return m
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("campaign %d did not reach %v; last: %s", campaignID, want, last)
	return nil
}

func TestPlatformCampaignAutoSolvesAndGeneratesFinding(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	campaignPollInterval = 25 * time.Millisecond

	const remoteFlag = "flag{campaign_verified_ok}"
	var attempts int32
	var solvedFlag atomic.Bool
	ctfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><body><form method="post"><input type="hidden" name="nonce" value="n-login"></form></body></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			if r.FormValue("name") != "player" || r.FormValue("password") != "pw123" || r.FormValue("nonce") != "n-login" {
				http.Error(w, "bad credentials", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-ok", Path: "/"})
			http.Redirect(w, r, "/challenges", http.StatusFound)
		case r.URL.Path == "/challenges":
			_, _ = fmt.Fprint(w, `<html><head><title>Campaign CTFd</title></head><body><script>window.init={"csrfNonce":"n-api"}</script></body></html>`)
		case r.URL.Path == "/api/v1/challenges" && r.Method == http.MethodGet:
			if r.Header.Get("CSRF-Token") != "n-api" {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			solved := solvedFlag.Load()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": []map[string]any{
					{"id": 7, "name": "Campaign warmup", "category": "crypto", "value": 100, "solved_by_me": solved},
					{"id": 8, "name": "Already done", "category": "misc", "value": 50, "solved_by_me": true},
				},
			})
		case r.URL.Path == "/api/v1/challenges/7":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"id": 7, "name": "Campaign warmup", "category": "crypto", "value": 100,
					"description": "<p>Use the clue to recover the flag.</p>",
				},
			})
		case r.URL.Path == "/api/v1/challenges/attempt":
			atomic.AddInt32(&attempts, 1)
			var body struct {
				ChallengeID int    `json:"challenge_id"`
				Submission  string `json:"submission"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			status := "incorrect"
			if body.ChallengeID == 7 && body.Submission == remoteFlag {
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
		"name": "Campaign CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "auth_mode": "password", "password": "pw123",
		"auto_submit": true, "flag_regex": `^flag\{[a-z0-9_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	platformID := intFrom(decodeMap(t, body)["platform"].(map[string]any)["id"])

	_, fakeSrv := newFakeLLM(t,
		fmt.Sprintf(`{"thought":"Submit the recovered flag.","action":"submit","flag":%q,"writeup":"# Method\n\nRecovered the flag from the challenge clue.","summary":"campaign solved the challenge"}`, remoteFlag),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{
		"max_steps": 3, "max_attempts": 1,
	})
	if status != http.StatusCreated {
		t.Fatalf("start campaign: %d %s", status, body)
	}
	campaignID := intFrom(decodeMap(t, body)["campaign"].(map[string]any)["id"])
	res := waitCampaign(t, e, campaignID, "completed", "failed", "cancelled")
	campaign := res["campaign"].(map[string]any)
	if campaign["status"] != "completed" || intFrom(campaign["total"]) != 1 || intFrom(campaign["solved"]) != 1 {
		t.Fatalf("unexpected campaign result: %s", res)
	}
	if intFrom(campaign["failed"]) != 0 || intFrom(campaign["skipped"]) != 0 {
		t.Fatalf("campaign should have no failures: %s", res)
	}
	if atomic.LoadInt32(&attempts) != 1 {
		t.Fatalf("expected one remote flag attempt, got %d", atomic.LoadInt32(&attempts))
	}

	// The automatic finding report must contain the full report sections, a
	// PoC, and links back to the challenge/run/platform.
	status, body = e.do(t, http.MethodGet, "/api/findings", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("list findings: %d %s", status, body)
	}
	findings := decodeMap(t, body)["findings"].([]any)
	if len(findings) != 1 {
		t.Fatalf("expected one auto finding: %s", body)
	}
	f := findings[0].(map[string]any)
	for _, field := range []string{"vulnerability", "impact", "reproduction", "remediation", "evidence", "poc_content"} {
		if s, _ := f[field].(string); strings.TrimSpace(s) == "" {
			t.Fatalf("auto finding missing %s: %s", field, body)
		}
	}
	if f["proof_level"] != "verified" {
		t.Fatalf("auto finding should be verified proof: %s", body)
	}
	if f["auto_generated"] != true || f["challenge_id"] == nil || f["run_id"] == nil || f["platform_id"] == nil {
		t.Fatalf("auto finding links missing: %s", body)
	}
	if !strings.Contains(f["evidence"].(string), "Flag verified: true") ||
		!strings.Contains(f["reproduction"].(string), remoteFlag) {
		t.Fatalf("auto finding evidence/reproduction incomplete: %s", body)
	}
	if p, _ := f["poc_path"].(string); p == "" {
		t.Fatalf("auto finding poc path missing: %s", body)
	}
	findingID := intFrom(f["id"])
	// Edit the finding like an operator would, then read it back.
	status, body = e.do(t, http.MethodPut, fmt.Sprintf("/api/findings/%d", findingID), e.token, map[string]any{
		"status": "confirmed", "severity": "high", "title": "Campaign warmup — confirmed finding",
	})
	if status != http.StatusOK {
		t.Fatalf("update finding: %d %s", status, body)
	}
	updated := decodeMap(t, body)["finding"].(map[string]any)
	if updated["status"] != "confirmed" || updated["severity"] != "high" || updated["title"] != "Campaign warmup — confirmed finding" {
		t.Fatalf("finding update not persisted: %s", body)
	}
	// Invalid enums are rejected visibly.
	if status, _ := e.do(t, http.MethodPut, fmt.Sprintf("/api/findings/%d", findingID), e.token, map[string]any{"severity": "catastrophic"}); status != http.StatusBadRequest {
		t.Fatalf("invalid severity should be 400, got %d", status)
	}
	// Filter by status/severity.
	status, body = e.do(t, http.MethodGet, "/api/findings?status=confirmed&severity=high", e.token, nil)
	if status != http.StatusOK || len(decodeMap(t, body)["findings"].([]any)) != 1 {
		t.Fatalf("filter findings: %d %s", status, body)
	}
	// Evidence bundle carries proof level, traffic chain state and artifact hashes.
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/findings/%d/bundle", findingID), e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("finding bundle: %d %s", status, body)
	}
	bundle := decodeMap(t, body)
	if bundle["proof_level"] != "verified" || bundle["traffic_chain_valid"] != true || bundle["bundle_sha256"] == "" {
		t.Fatalf("finding bundle incomplete: %s", body)
	}
	if artifacts, _ := bundle["artifacts"].([]any); len(artifacts) == 0 {
		t.Fatalf("finding bundle missing workspace artifacts: %s", body)
	}
	// Campaign conflict: a second running campaign cannot start for the same platform.
	// (Completed campaign no longer conflicts, so test that a new one can start.)

	// Audit log records campaign lifecycle.
	status, body = e.do(t, http.MethodGet, "/api/audit-log", e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "platform.campaign.completed") ||
		!strings.Contains(string(body), "platform.campaign.start") {
		t.Fatalf("campaign audit missing: %d %s", status, body)
	}

	// Manual finding CRUD.
	status, body = e.do(t, http.MethodPost, "/api/findings", e.token, map[string]any{
		"title": "Manual SSRF finding", "category": "web", "severity": "high", "status": "draft",
		"summary": "SSRF through the import URL fetcher.", "vulnerability": "The URL fetcher follows arbitrary schemes.",
		"impact": "Internal metadata exposure.", "reproduction": "1. POST a metadata URL.", "remediation": "Allowlist schemes and hosts.",
		"evidence": "Observed 200 response.", "poc_content": "curl -X POST /import -d url=http://169.254.169.254/",
	})
	if status != http.StatusCreated {
		t.Fatalf("create manual finding: %d %s", status, body)
	}
	manualID := intFrom(decodeMap(t, body)["finding"].(map[string]any)["id"])
	// Search filters across all findings, not only the loaded page.
	status, body = e.do(t, http.MethodGet, "/api/findings?q=metadata", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("search findings: %d %s", status, body)
	}
	searched := decodeMap(t, body)["findings"].([]any)
	if len(searched) != 1 || searched[0].(map[string]any)["id"] != float64(manualID) {
		t.Fatalf("unexpected search results: %s", body)
	}
	if status, _ := e.do(t, http.MethodGet, "/api/findings?q="+strings.Repeat("x", 201), e.token, nil); status != http.StatusBadRequest {
		t.Fatalf("oversized search query should be 400, got %d", status)
	}
	if status, _ := e.do(t, http.MethodGet, fmt.Sprintf("/api/findings/%d", manualID), e.token, nil); status != http.StatusOK {
		t.Fatalf("get manual finding: %d", status)
	}
	if status, _ := e.do(t, http.MethodDelete, fmt.Sprintf("/api/findings/%d", manualID), e.token, nil); status != http.StatusOK {
		t.Fatalf("delete manual finding: %d", status)
	}
	if status, _ := e.do(t, http.MethodGet, fmt.Sprintf("/api/findings/%d", manualID), e.token, nil); status != http.StatusNotFound {
		t.Fatalf("deleted finding should 404, got %d", status)
	}
}

func TestPlatformCampaignApprovalWaitAndCancel(t *testing.T) {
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
				{"id": 11, "name": "Needs approval", "category": "web", "value": 100, "solved_by_me": false},
			}})
		case r.URL.Path == "/api/v1/challenges/11":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"id": 11, "name": "Needs approval", "category": "web", "value": 100, "description": "<p>Probe the service.</p>",
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctfd.Close()

	status, body := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Approval CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "password": "pw123", "auth_mode": "password",
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	platformID := intFrom(decodeMap(t, body)["platform"].(map[string]any)["id"])

	_, fakeSrv := newFakeLLM(t,
		`{"thought":"Probe an external host.","action":"http_probe","url":"http://198.51.100.20:8080/flag"}`,
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{
		"max_steps": 2, "max_attempts": 1,
	})
	if status != http.StatusCreated {
		t.Fatalf("start campaign: %d %s", status, body)
	}
	campaignID := intFrom(decodeMap(t, body)["campaign"].(map[string]any)["id"])
	// The campaign must surface the approval wait honestly.
	res := waitCampaign(t, e, campaignID, "waiting_approval", "failed", "completed", "cancelled")
	if res["campaign"].(map[string]any)["status"] != "waiting_approval" {
		t.Fatalf("expected campaign to wait for approval: %s", res)
	}
	// A second campaign on the same platform conflicts while active.
	if status, _ := e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/campaigns", platformID), e.token, map[string]any{}); status != http.StatusConflict {
		t.Fatalf("active campaign conflict should be 409, got %d", status)
	}
	// Cancel stops the waiting campaign and its run.
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/campaigns/%d/cancel", campaignID), e.token, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("cancel campaign: %d %s", status, body)
	}
	res = waitCampaign(t, e, campaignID, "cancelled", "failed", "completed")
	if res["campaign"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("expected cancelled campaign: %s", res)
	}
	if run, _ := res["current_run"].(map[string]any); run != nil {
		if run["status"] != "cancelled" && run["status"] != "awaiting_approval" {
			t.Fatalf("unexpected run state after cancel: %s", res)
		}
	}
}
