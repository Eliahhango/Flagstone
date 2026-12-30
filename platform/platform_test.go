package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Eliahhango/Flagstone/db"
)

func TestSecretsRoundTrip(t *testing.T) {
	key := DeriveKey([]byte("jwt-signing-key"))
	enc, err := EncryptSecret(key, "hunter2-secret")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "hunter2") {
		t.Fatal("ciphertext leaked plaintext")
	}
	dec, err := DecryptSecret(key, enc)
	if err != nil || dec != "hunter2-secret" {
		t.Fatalf("round trip failed: %q %v", dec, err)
	}
	if _, err := DecryptSecret(DeriveKey([]byte("other-key")), enc); err == nil {
		t.Fatal("wrong key must fail")
	}
	empty, err := EncryptSecret(key, "")
	if err != nil || empty != "" {
		t.Fatalf("empty secret should stay empty: %q %v", empty, err)
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	for _, good := range []string{"http://127.0.0.1:8000", "https://ctf.example.com/ctfd/"} {
		if _, err := NormalizeBaseURL(good); err != nil {
			t.Fatalf("valid URL %q rejected: %v", good, err)
		}
	}
	for _, bad := range []string{
		"", "ftp://x", "http://user:pass@x", "http://169.254.169.254/latest/meta-data",
		"http://[fe80::1]/", "http://0.0.0.0/", "http://metadata.google.internal/",
	} {
		if _, err := NormalizeBaseURL(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestCTFdClientFlow(t *testing.T) {
	const flag = "flag{fake_platform_flag}"
	var attempts int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><body><form method="post"><input type="hidden" name="nonce" value="login-nonce"></form></body></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			if r.FormValue("name") != "player" || r.FormValue("password") != "pw123" || r.FormValue("nonce") != "login-nonce" {
				http.Error(w, "bad login", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-ok", Path: "/"})
			http.Redirect(w, r, "/challenges", http.StatusFound)
		case r.URL.Path == "/challenges":
			_, _ = fmt.Fprint(w, `<html><head><title>Challenges</title></head><body><a href="/scoreboard">Scoreboard</a><script>window.init={"csrfNonce":"api-nonce"}</script><div>Pick a challenge</div></body></html>`)
		case r.URL.Path == "/api/v1/challenges" && r.Method == http.MethodGet:
			if c, err := r.Cookie("session"); err != nil || c.Value != "sess-ok" {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			if r.Header.Get("CSRF-Token") != "api-nonce" {
				http.Error(w, `{"success":false,"errors":["csrf"]}`, http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": []map[string]any{
					{"id": 7, "name": "Warmup", "category": "misc", "value": 100, "solved_by_me": false},
				},
			})
		case r.URL.Path == "/api/v1/challenges/7":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"id": 7, "name": "Warmup", "category": "misc", "value": 100,
					"description":     "<p>Decode <b>this</b> file.</p>",
					"files":           []string{"/files/abc/chal.txt"},
					"connection_info": "nc " + strings.TrimPrefix(srv.URL, "http://"),
				},
			})
		case r.URL.Path == "/files/abc/chal.txt":
			if c, err := r.Cookie("session"); err != nil || c.Value != "sess-ok" {
				http.Error(w, "no session", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("attachment-bytes"))
		case r.URL.Path == "/api/v1/challenges/attempt":
			atomic.AddInt32(&attempts, 1)
			var body struct {
				ChallengeID int    `json:"challenge_id"`
				Submission  string `json:"submission"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			status := "incorrect"
			if body.ChallengeID == 7 && body.Submission == flag {
				status = "correct"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"status": status}})
		case r.URL.Path == "/scoreboard":
			_, _ = fmt.Fprint(w, `<html><head><title>Scoreboard</title></head><body><a href="/challenges">Back</a><a href="https://evil.example/x">Offsite</a><p>Team rank 3</p></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(nil, DeriveKey([]byte("test-jwt-key")))
	base := db.Platform{Name: "Local CTFd", Kind: KindCTFd, BaseURL: srv.URL, AuthMode: AuthPassword, Username: "player"}
	connected, err := svc.Connect(context.Background(), base, Credentials{AuthMode: AuthPassword, Username: "player", Secret: "pw123"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if connected.Status != "connected" || connected.Session == "" || connected.Credential == "" {
		t.Fatalf("connect did not create encrypted session/credential: %+v", connected)
	}
	if strings.Contains(connected.Session, "sess-ok") || strings.Contains(connected.Credential, "pw123") {
		t.Fatal("session or credential stored in plaintext")
	}
	// Wrong password must fail with ErrAuth.
	if _, err := svc.Connect(context.Background(), base, Credentials{AuthMode: AuthPassword, Username: "player", Secret: "wrong"}); err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("expected auth error, got %v", err)
	}

	c, err := svc.clientFor(context.Background(), connected)
	if err != nil {
		t.Fatalf("clientFor: %v", err)
	}
	list, err := c.ctfdChallenges(context.Background())
	if err != nil || len(list) != 1 || list[0].RemoteID != "7" || list[0].Title != "Warmup" {
		t.Fatalf("challenge list: %+v %v", list, err)
	}
	detail, err := c.ctfdChallenge(context.Background(), "7")
	if err != nil {
		t.Fatalf("challenge detail: %v", err)
	}
	if !strings.Contains(detail.Description, "Decode this file.") || len(detail.Files) != 1 || detail.Files[0].Name != "chal.txt" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	data, name, err := c.download(context.Background(), detail.Files[0].URL)
	if err != nil || string(data) != "attachment-bytes" || name != "chal.txt" {
		t.Fatalf("download: %q %q %v", data, name, err)
	}
	ok, err := c.ctfdAttempt(context.Background(), "7", "flag{wrong}")
	if err != nil || ok {
		t.Fatalf("wrong flag should be rejected cleanly: ok=%v err=%v", ok, err)
	}
	ok, err = c.ctfdAttempt(context.Background(), "7", flag)
	if err != nil || !ok {
		t.Fatalf("correct flag should verify: ok=%v err=%v", ok, err)
	}
	if atomic.LoadInt32(&attempts) != 2 {
		t.Fatalf("expected 2 attempts, got %d", atomic.LoadInt32(&attempts))
	}

	// Same-origin page browser: title/text/links extracted, offsite link dropped.
	page, err := c.fetchPage(context.Background(), "/scoreboard")
	if err != nil {
		t.Fatalf("browse: %v", err)
	}
	if page.Title != "Scoreboard" || !strings.Contains(page.Text, "Team rank 3") {
		t.Fatalf("unexpected page: %+v", page)
	}
	foundLocal := false
	for _, l := range page.Links {
		if strings.Contains(l.URL, "evil.example") {
			t.Fatalf("offsite link leaked into browser links: %+v", page.Links)
		}
		if l.Path == "/challenges" {
			foundLocal = true
		}
	}
	if !foundLocal {
		t.Fatalf("same-origin link missing: %+v", page.Links)
	}
	// Cross-host browse target must be rejected.
	if _, err := c.fetchPage(context.Background(), "https://evil.example/steal"); err == nil {
		t.Fatal("cross-host page fetch must fail")
	}
}

func TestCTFdTokenAuthAndRCTFFlow(t *testing.T) {
	ctfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token tok-123" {
			http.Error(w, `{"success":false}`, http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{}})
	}))
	defer ctfd.Close()
	svc := NewService(nil, DeriveKey([]byte("k")))
	if _, err := svc.Connect(context.Background(), db.Platform{BaseURL: ctfd.URL, Kind: KindCTFd}, Credentials{AuthMode: AuthToken, Secret: "tok-123"}); err != nil {
		t.Fatalf("ctfd token connect: %v", err)
	}
	if _, err := svc.Connect(context.Background(), db.Platform{BaseURL: ctfd.URL, Kind: KindCTFd}, Credentials{AuthMode: AuthToken, Secret: "bad"}); err == nil {
		t.Fatal("bad ctfd token must fail")
	}

	rctf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			var body struct {
				TeamToken string `json:"teamToken"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.TeamToken != "team-token" {
				_ = json.NewEncoder(w).Encode(map[string]any{"kind": "badToken", "message": "bad token"})
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "rctf", Value: "ok", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": "goodLogin"})
		case "/api/v1/challs":
			if c, err := r.Cookie("rctf"); err != nil || c.Value != "ok" {
				http.Error(w, "no session", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "goodChallenges",
				"data": []map[string]any{{
					"id": "abc-1", "name": "rCTF warmup", "category": "crypto", "description": "<p>solve me</p>",
					"points": 50, "files": []string{"/attachments/one.txt"},
				}},
			})
		case "/api/v1/challs/abc-1/submit":
			var body struct {
				Flag string `json:"flag"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			kind := "badFlag"
			if body.Flag == "flag{rctf_ok}" {
				kind = "goodFlag"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": kind})
		default:
			http.NotFound(w, r)
		}
	}))
	defer rctf.Close()
	connected, err := svc.Connect(context.Background(), db.Platform{BaseURL: rctf.URL, Kind: KindRCTF}, Credentials{AuthMode: AuthToken, Secret: "team-token"})
	if err != nil {
		t.Fatalf("rctf connect: %v", err)
	}
	c, err := svc.clientFor(context.Background(), connected)
	if err != nil {
		t.Fatalf("rctf client: %v", err)
	}
	list, err := c.rctfChallenges(context.Background())
	if err != nil || len(list) != 1 || list[0].RemoteID != "abc-1" || len(list[0].Files) != 1 {
		t.Fatalf("rctf list: %+v %v", list, err)
	}
	if ok, err := c.rctfAttempt(context.Background(), "abc-1", "flag{nope}"); err != nil || ok {
		t.Fatalf("rctf wrong flag: ok=%v err=%v", ok, err)
	}
	if ok, err := c.rctfAttempt(context.Background(), "abc-1", "flag{rctf_ok}"); err != nil || !ok {
		t.Fatalf("rctf correct flag: ok=%v err=%v", ok, err)
	}
	if _, err := svc.Connect(context.Background(), db.Platform{BaseURL: rctf.URL, Kind: KindRCTF}, Credentials{AuthMode: AuthToken, Secret: "wrong"}); err == nil {
		t.Fatal("bad rctf token must fail")
	}
}
