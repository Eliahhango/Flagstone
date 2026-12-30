package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlatformLoginBrowseImportSolveAndRemoteVerify(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	const remoteFlag = "flag{remote_platform_ok}"
	var ctfd *httptest.Server
	ctfd = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			_, _ = fmt.Fprint(w, `<html><head><title>CTFd Challenges</title></head><body><h1>Challenges</h1><a href="/scoreboard">Scoreboard</a><script>window.init={"csrfNonce":"n-api"}</script></body></html>`)
		case r.URL.Path == "/scoreboard":
			_, _ = fmt.Fprint(w, `<html><head><title>Scoreboard</title></head><body><p>Team rank 1</p></body></html>`)
		case r.URL.Path == "/api/v1/challenges" && r.Method == http.MethodGet:
			if c, err := r.Cookie("session"); err != nil || c.Value != "sess-ok" {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			if r.Header.Get("CSRF-Token") != "n-api" {
				http.Error(w, `{"success":false,"errors":["csrf"]}`, http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": []map[string]any{
					{"id": 7, "name": "Remote warmup", "category": "crypto", "value": 100, "solved_by_me": false},
				},
			})
		case r.URL.Path == "/api/v1/challenges/7":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"id": 7, "name": "Remote warmup", "category": "crypto", "value": 100,
					"description": "<p>Read the attached note.</p>",
					"files":       []string{"/files/note.txt"},
				},
			})
		case r.URL.Path == "/files/note.txt":
			if c, err := r.Cookie("session"); err != nil || c.Value != "sess-ok" {
				http.Error(w, "no session", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("remote attachment clue"))
		case r.URL.Path == "/api/v1/challenges/attempt":
			if r.Header.Get("CSRF-Token") != "n-api" {
				http.Error(w, `{"success":false,"errors":["csrf"]}`, http.StatusForbidden)
				return
			}
			var body struct {
				ChallengeID int    `json:"challenge_id"`
				Submission  string `json:"submission"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			status := "incorrect"
			if body.ChallengeID == 7 && body.Submission == remoteFlag {
				status = "correct"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"status": status}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctfd.Close()

	// Create platform with password login. Secrets must never be echoed.
	status, body := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Local CTFd", "kind": "ctfd", "base_url": ctfd.URL,
		"username": "player", "auth_mode": "password", "password": "pw123",
		"auto_submit": true, "flag_regex": `^flag\{[a-z0-9_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create platform: %d %s", status, body)
	}
	if strings.Contains(string(body), "pw123") || strings.Contains(string(body), "sess-ok") {
		t.Fatalf("platform secret leaked in response: %s", body)
	}
	plat := decodeMap(t, body)["platform"].(map[string]any)
	if plat["status"] != "connected" || plat["has_session"] != true {
		t.Fatalf("platform not connected: %s", body)
	}
	platformID := intFrom(plat["id"])

	// Invalid platform input is rejected clearly.
	if status, _ := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Bad", "kind": "nope", "base_url": ctfd.URL, "password": "x",
	}); status != http.StatusBadRequest {
		t.Fatalf("bad kind should be 400, got %d", status)
	}
	if status, _ := e.do(t, http.MethodPost, "/api/platforms", e.token, map[string]any{
		"name": "Meta", "kind": "ctfd", "base_url": "http://169.254.169.254", "password": "x",
	}); status != http.StatusBadRequest {
		t.Fatalf("metadata URL should be 400, got %d", status)
	}

	// Session browser: authenticated page fetch, same-origin content only.
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/platforms/%d/browse?path=/challenges", platformID), e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("browse: %d %s", status, body)
	}
	page := decodeMap(t, body)
	if page["title"] != "CTFd Challenges" || !strings.Contains(page["text"].(string), "Scoreboard") {
		t.Fatalf("unexpected browser page: %s", body)
	}
	if status, _ := e.do(t, http.MethodGet, fmt.Sprintf("/api/platforms/%d/browse?path=https://evil.example/", platformID), e.token, nil); status != http.StatusBadGateway {
		t.Fatalf("cross-host browse should fail, got %d", status)
	}

	// Sync stores the remote challenge list.
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/sync", platformID), e.token, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("sync: %d %s", status, body)
	}
	synced := decodeMap(t, body)
	if intFrom(synced["synced"]) != 1 {
		t.Fatalf("expected 1 synced challenge: %s", body)
	}

	// Import with auto-solve. The fake model first submits a wrong flag (the
	// platform rejects it), then the correct flag, which the platform verifies.
	_, fakeSrv := newFakeLLM(t,
		`{"thought":"Try a candidate flag.","action":"submit","flag":"flag{wrong_guess}","writeup":"first try"}`,
		fmt.Sprintf(`{"thought":"Submit the platform-verified flag from the attachment.","action":"submit","flag":%q,"writeup":"# Method\n\nThe attachment held the flag for the remote platform.","summary":"solved via platform verification"}`, remoteFlag),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/challenges/7/import", platformID), e.token, map[string]any{
		"start_run": true, "max_steps": 5,
	})
	if status != http.StatusCreated {
		t.Fatalf("import: %d %s", status, body)
	}
	imported := decodeMap(t, body)
	ch := imported["challenge"].(map[string]any)
	if ch["platform_name"] != "Local CTFd" || ch["remote_id"] != "7" || !strings.Contains(ch["source_url"].(string), "/challenges#7") {
		t.Fatalf("imported challenge missing platform link: %s", body)
	}
	files := ch["files"].([]any)
	if len(files) != 1 || files[0] != "note.txt" {
		t.Fatalf("expected downloaded attachment note.txt, got %s", body)
	}
	run := imported["run"].(map[string]any)
	runID := intFrom(run["id"])

	res := waitRun(t, e, runID, "solved", "failed", "exhausted")
	got := res["run"].(map[string]any)
	if got["status"] != "solved" || got["flag_verified"] != true || got["flag_candidate"] != remoteFlag {
		t.Fatalf("expected platform-verified solve, got run=%s", got)
	}
	steps := res["steps"].([]any)
	sawRejected := false
	for _, raw := range steps {
		st := raw.(map[string]any)
		out, _ := st["output"].(string)
		if strings.Contains(out, "platform rejected that flag") {
			sawRejected = true
		}
	}
	if !sawRejected {
		t.Fatalf("expected the wrong flag to be rejected by the platform: %s", res)
	}

	// Imported challenge is linked, marked solved locally and on the remote list.
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/challenges/%d", intFrom(ch["id"])), e.token, nil)
	if status != http.StatusOK || decodeMap(t, body)["challenge"].(map[string]any)["status"] != "solved" {
		t.Fatalf("imported challenge should be solved: %d %s", status, body)
	}
	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/platforms/%d", platformID), e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("get platform: %d %s", status, body)
	}
	pcList := decodeMap(t, body)["challenges"].([]any)
	if len(pcList) != 1 {
		t.Fatalf("expected 1 platform challenge: %s", body)
	}
	pc := pcList[0].(map[string]any)
	if pc["solved"] != true || pc["imported_challenge_id"] == nil {
		t.Fatalf("platform challenge not linked/solved: %s", body)
	}

	// Re-importing returns the existing challenge instead of duplicating it.
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/platforms/%d/challenges/7/import", platformID), e.token, map[string]any{})
	if status != http.StatusOK || decodeMap(t, body)["already_imported"] != true {
		t.Fatalf("re-import should reuse link: %d %s", status, body)
	}

	// Audit trail records the platform activity.
	status, body = e.do(t, http.MethodGet, "/api/audit-log", e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "platform.challenge.import") || !strings.Contains(string(body), "platform.sync") {
		t.Fatalf("audit missing platform events: %d %s", status, body)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	// e.auth already used one login from this client address; the limiter is
	// fixed-window per test server, so exhaust the remaining attempts.
	var last int
	for i := 0; i < 15; i++ {
		last, _ = e.do(t, http.MethodPost, "/api/auth/login", "", map[string]any{"password": "wrong-password"})
		if last == http.StatusTooManyRequests {
			break
		}
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after repeated failed logins, got %d", last)
	}
}
