package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Eliahhango/Flagstone/db"
)

func TestParseAdapterConfigValidation(t *testing.T) {
	good := json.RawMessage(`{
		"login_path":"/login","login_method":"form","username_field":"user","password_field":"pass",
		"challenges_path":"/api/tasks","submit_path":"/api/tasks/{id}/answer",
		"submit_id_field":"task_id","submit_method":"post","submit_format":"form",
		"login_extra":{"otp":"123456"}
	}`)
	cfg, normalized, err := ParseAdapterConfig(good)
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if cfg.LoginPath != "/login" || cfg.SubmitMethod != "POST" || cfg.SubmitFormat != "form" || len(normalized) == 0 {
		t.Fatalf("unexpected normalized config: %+v", cfg)
	}
	bad := []string{
		`{}`,
		`{"challenges_path":"https://evil.example/c","submit_path":"/s"}`,
		`{"challenges_path":"/c","submit_path":"/s/{nope}"}`,
		`{"challenges_path":"/c","submit_path":"/s","login_method":"oauth"}`,
		`{"challenges_path":"/c","submit_path":"/s","submit_method":"DELETE"}`,
		`{"challenges_path":"/c","submit_path":"/s","submit_method":"PUT","submit_format":"form"}`,
		`{"challenges_path":"/c","submit_path":"/s","unknown_field":true}`,
		`{"challenges_path":"/../x","submit_path":"/s"}`,
		`{"challenges_path":"/c","submit_path":"/s","login_extra":{"bad key":"x"}}`,
	}
	for _, raw := range bad {
		if _, _, err := ParseAdapterConfig(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected config to be rejected: %s", raw)
		}
	}
}

func TestCustomAdapterFormLoginAutoCSRFCSRFSubmit(t *testing.T) {
	var loginHits int
	const taskFlag = "flag{custom_form_ok}"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `<html><body><form method="post"><input type="hidden" name="_token" value="csrf-abc"></form></body></html>`)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			loginHits++
			_ = r.ParseForm()
			if r.FormValue("user") != "player" || r.FormValue("pass") != "pw123" ||
				r.FormValue("_token") != "csrf-abc" || r.FormValue("otp") != "123456" {
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, "invalid login attempt")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "ok", Path: "/"})
			http.Redirect(w, r, "/home", http.StatusFound)
		case r.URL.Path == "/api/tasks":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "ok" {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{{
				"slug": "t1", "name": "Task One", "kind": "web", "text": "<p>Inspect the request.</p>",
				"done": false, "attachments": []string{"/files/clue.txt"},
			}}})
		case r.URL.Path == "/api/tasks/t1":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "ok" {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			// Detail response omits id; adapter must fall back to the requested remote id.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "Task One Detail", "kind": "web", "text": "<p>Detailed clue.</p>",
				"attachments": []string{"/files/clue.txt"},
			})
		case r.URL.Path == "/files/clue.txt":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "ok" {
				http.Error(w, "no", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("attachment-data"))
		case r.URL.Path == "/api/tasks/t1/answer" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			if r.FormValue("task_id") != "t1" {
				_, _ = fmt.Fprint(w, "rejected")
				return
			}
			if r.FormValue("answer") == taskFlag {
				_, _ = fmt.Fprint(w, "flag accepted")
			} else {
				_, _ = fmt.Fprint(w, "flag rejected")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rawCfg := json.RawMessage(`{
		"login_path":"/login","login_method":"form","login_failure_contains":"invalid login",
		"username_field":"user","password_field":"pass","login_extra":{"otp":"123456"},
		"challenges_path":"/api/tasks","items_path":"tasks",
		"id_field":"slug","title_field":"name","category_field":"kind","description_field":"text",
		"solved_field":"done","files_field":"attachments",
		"challenge_detail_path":"/api/tasks/{id}",
		"submit_path":"/api/tasks/{id}/answer","submit_method":"POST","submit_format":"form",
		"submit_id_field":"task_id","submit_flag_field":"answer",
		"submit_success_contains":"flag accepted","submit_failure_contains":"flag rejected"
	}`)
	cfg, normalized, err := ParseAdapterConfig(rawCfg)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil, DeriveKey([]byte("test-key")))
	base := db.Platform{
		Name: "Custom", Kind: KindCustom, BaseURL: srv.URL, AuthMode: AuthPassword,
		Username: "player", Config: normalized,
	}
	connected, err := svc.Connect(context.Background(), base, Credentials{
		AuthMode: AuthPassword, Username: "player", Secret: "pw123",
	})
	if err != nil {
		t.Fatalf("custom connect: %v", err)
	}
	if connected.Status != "connected" || connected.Session == "" || connected.Credential == "" {
		t.Fatalf("custom connect did not store encrypted credential/session: %+v", connected)
	}
	if strings.Contains(connected.Session, "ok") || strings.Contains(connected.Credential, "pw123") {
		t.Fatal("custom platform stored plaintext secret/session")
	}
	// Wrong password must be rejected using login_failure_contains.
	if _, err := svc.Connect(context.Background(), base, Credentials{
		AuthMode: AuthPassword, Username: "player", Secret: "wrong",
	}); err == nil || !errors.Is(err, ErrAuth) {
		t.Fatalf("expected auth error for bad form login, got %v", err)
	}

	list, err := svc.FetchChallenges(context.Background(), connected)
	if err != nil || len(list) != 1 {
		t.Fatalf("custom list: %+v %v", list, err)
	}
	if list[0].RemoteID != "t1" || list[0].Title != "Task One" || list[0].Category != "web" ||
		list[0].Description != "Inspect the request." || len(list[0].Files) != 1 {
		t.Fatalf("unexpected custom challenge: %+v", list[0])
	}
	detail, err := svc.FetchChallenge(context.Background(), connected, "t1")
	if err != nil {
		t.Fatalf("custom detail: %v", err)
	}
	if detail.RemoteID != "t1" || detail.Title != "Task One Detail" || detail.Description != "Detailed clue." {
		t.Fatalf("detail fallback lost fields: %+v", detail)
	}
	data, _, err := svc.DownloadFile(context.Background(), connected, "/files/clue.txt")
	if err != nil || string(data) != "attachment-data" {
		t.Fatalf("custom download: %q %v", data, err)
	}
	c, err := svc.clientFor(context.Background(), connected)
	if err != nil {
		t.Fatalf("clientFor: %v", err)
	}
	if c.custom == nil || c.custom.ChallengesPath != cfg.ChallengesPath {
		t.Fatalf("custom config not attached: %+v", c.custom)
	}
	if ok, err := c.customAttempt(context.Background(), "t1", "flag{wrong}"); err != nil || ok {
		t.Fatalf("wrong custom flag: ok=%v err=%v", ok, err)
	}
	if ok, err := c.customAttempt(context.Background(), "t1", taskFlag); err != nil || !ok {
		t.Fatalf("correct custom flag: ok=%v err=%v", ok, err)
	}
	if loginHits == 0 {
		t.Fatal("expected at least one form login request")
	}
}

func TestCustomAdapterJSONTokenLoginAndTokenAuth(t *testing.T) {
	const flag = "flag{custom_token_ok}"
	var loginCalls, submitCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/auth/login" && r.Method == http.MethodPost:
			loginCalls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["login"] != "player" || body["secret"] != "pw123" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"error":"invalid login"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"access_token": "tok-xyz"}})
		case r.URL.Path == "/api/challenges" && r.Method == http.MethodGet:
			if r.Header.Get("Authorization") != "Bearer tok-xyz" && r.Header.Get("X-API-Key") != "static-key" {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"challenges": []map[string]any{{
				"id": 42, "title": "Token Task", "category": "misc", "description": "Use the token.",
			}}})
		case r.URL.Path == "/api/challenges/42/solve" && r.Method == http.MethodPatch:
			submitCalls++
			if r.Header.Get("Authorization") != "Bearer tok-xyz" && r.Header.Get("X-API-Key") != "static-key" {
				http.Error(w, `{"ok":false}`, http.StatusUnauthorized)
				return
			}
			var body struct {
				ID   int    `json:"id"`
				Flag string `json:"flag"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": body.ID == 42 && body.Flag == flag})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, normalized, err := ParseAdapterConfig(json.RawMessage(`{
		"login_path":"/auth/login","login_method":"json","login_failure_contains":"invalid login",
		"username_field":"login","password_field":"secret","login_token_field":"access_token",
		"challenges_path":"/api/challenges","id_field":"id","title_field":"title",
		"description_field":"description",
		"submit_path":"/api/challenges/{id}/solve","submit_method":"PATCH","submit_format":"json",
		"submit_id_field":"id","submit_id_numeric":true,"submit_flag_field":"flag",
		"submit_success_field":"ok"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil, DeriveKey([]byte("test-key")))
	base := db.Platform{
		Name: "JSON Custom", Kind: KindCustom, BaseURL: srv.URL, AuthMode: AuthPassword,
		Username: "player", Config: normalized,
	}
	connected, err := svc.Connect(context.Background(), base, Credentials{
		AuthMode: AuthPassword, Username: "player", Secret: "pw123",
	})
	if err != nil {
		t.Fatalf("json login connect: %v", err)
	}
	if connected.Status != "connected" {
		t.Fatalf("json login not connected: %+v", connected)
	}
	list, err := svc.FetchChallenges(context.Background(), connected)
	if err != nil || len(list) != 1 || list[0].RemoteID != "42" || list[0].Title != "Token Task" {
		t.Fatalf("json token list: %+v %v", list, err)
	}
	if loginCalls == 0 {
		t.Fatal("expected JSON login to be called")
	}
	client, err := svc.clientFor(context.Background(), connected)
	if err != nil {
		t.Fatalf("json clientFor: %v", err)
	}
	if ok, err := client.customAttempt(context.Background(), "42", "flag{wrong}"); err != nil || ok {
		t.Fatalf("json wrong flag: ok=%v err=%v", ok, err)
	}
	if ok, err := client.customAttempt(context.Background(), "42", flag); err != nil || !ok {
		t.Fatalf("json correct flag: ok=%v err=%v", ok, err)
	}
	if submitCalls != 2 {
		t.Fatalf("expected 2 submit calls, got %d", submitCalls)
	}

	// Token-mode config with static API key header and JSON submit by id.
	tokenCfg, normalizedToken, err := ParseAdapterConfig(json.RawMessage(`{
		"token_header":"X-API-Key","token_prefix":"",
		"challenges_path":"/api/challenges","id_field":"id","title_field":"title",
		"description_field":"description",
		"submit_path":"/api/challenges/{id}/solve","submit_method":"PATCH","submit_format":"json",
		"submit_id_field":"id","submit_id_numeric":true,"submit_flag_field":"flag",
		"submit_success_field":"ok"
	}`))
	if err != nil || tokenCfg.TokenHeader != "X-API-Key" {
		t.Fatalf("token config parse: %+v %v", tokenCfg, err)
	}
	tokenBase := db.Platform{
		Name: "Token Custom", Kind: KindCustom, BaseURL: srv.URL, AuthMode: AuthToken,
		Config: normalizedToken,
	}
	// A static token platform with no login form must fail when the token is wrong.
	if _, err := svc.Connect(context.Background(), tokenBase, Credentials{AuthMode: AuthToken, Secret: "wrong-key"}); err == nil {
		t.Fatal("wrong static token must fail")
	}
	connectedToken, err := svc.Connect(context.Background(), tokenBase, Credentials{AuthMode: AuthToken, Secret: "static-key"})
	if err != nil {
		t.Fatalf("token connect: %v", err)
	}
	tokenList, err := svc.FetchChallenges(context.Background(), connectedToken)
	if err != nil || len(tokenList) != 1 || tokenList[0].RemoteID != "42" {
		t.Fatalf("token list: %+v %v", tokenList, err)
	}
	tokenClient, err := svc.clientFor(context.Background(), connectedToken)
	if err != nil {
		t.Fatalf("token clientFor: %v", err)
	}
	if ok, err := tokenClient.customAttempt(context.Background(), "42", flag); err != nil || !ok {
		t.Fatalf("token correct flag: ok=%v err=%v", ok, err)
	}
}
