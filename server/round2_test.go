package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func freeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func stepWithKind(t *testing.T, res map[string]any, kind string) map[string]any {
	t.Helper()
	for _, raw := range res["steps"].([]any) {
		st := raw.(map[string]any)
		if st["kind"] == kind {
			return st
		}
	}
	t.Fatalf("no step of kind %q in %v", kind, res["steps"])
	return nil
}

func TestRound2CommandServiceTCPSessionRecvUntilAndLength4(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	const flag = "flag{tcp_session_cookie_ok}"
	port := freeLocalPort(t)

	script := fmt.Sprintf(`import socket, struct, threading, time
PORT = %d
FLAG = %q

def handle(conn):
    try:
        req = conn.recv(64)
        if b"ping" in req:
            conn.sendall(b"Wel")
            time.sleep(0.05)
            conn.sendall(b"come agent\r\nPING> ")
        elif b"go" in req:
            time.sleep(0.05)
            data = FLAG.encode()
            conn.sendall(struct.pack(">I", len(data)) + data)
    except Exception:
        pass
    finally:
        conn.close()

srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", PORT))
srv.listen(5)
while True:
    conn, _ = srv.accept()
    threading.Thread(target=handle, args=(conn,), daemon=True).start()
`, port, flag)

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "TCP command service", "category": "pwn", "difficulty": "easy",
		"description":   "Connect to the local command service and collect the framed flag.",
		"expected_flag": flag,
		"files":         []map[string]any{{"path": "server.py", "content": script}},
		"service":       map[string]any{"type": "command", "command": "python3 server.py", "ports": []int{port}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])

	_, fakeSrv := newFakeLLM(t,
		fmt.Sprintf(`{"thought":"Read the prompt with recv_until.","action":"tcp_session","host":"127.0.0.1","port":%d,"framing":"recv_until","exchanges":[{"data":"ping\n","until":"PING> ","max_wait_ms":2000}]}`, port),
		fmt.Sprintf(`{"thought":"Read the length-prefixed flag.","action":"tcp_session","host":"127.0.0.1","port":%d,"framing":"length4","exchanges":[{"data":"go\n","recv_bytes":1024,"wait_ms":3000}]}`, port),
		fmt.Sprintf(`{"thought":"Submit the framed flag.","action":"submit","flag":%q,"writeup":"# TCP session\n\nUsed recv_until to read the prompt and length4 framing to read the flag from the local command service."}`, flag),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 8})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])

	res := waitRun(t, e, runID, "solved", "failed", "exhausted", "needs_verification")
	run := res["run"].(map[string]any)
	if run["status"] != "solved" || run["flag_verified"] != true {
		t.Fatalf("expected solved run: %s", res)
	}
	first := stepWithKind(t, res, "tcp_session")
	if first["error"] != "" || !strings.Contains(first["output"].(string), "PING> ") {
		t.Fatalf("recv_until step output: %+v", first)
	}
	foundLength4 := false
	for _, raw := range res["steps"].([]any) {
		st := raw.(map[string]any)
		if st["kind"] == "tcp_session" && st["error"] == "" && strings.Contains(st["output"].(string), flag) {
			foundLength4 = true
		}
	}
	if !foundLength4 {
		t.Fatalf("length4 step did not return the flag: %s", res)
	}
}

func TestRound2OutOfScopeRedirectBlockedAndRecorded(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	var attackerHits int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attackerHits, 1)
		_, _ = w.Write([]byte("attacker-should-not-be-hit"))
	}))
	defer attacker.Close()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, attacker.URL+"/steal", http.StatusFound)
	}))
	defer target.Close()

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Redirect out of scope", "category": "web", "difficulty": "medium",
		"description": "The target redirects to an out-of-scope attacker.", "flag_regex": `^flag\{[a-z_]+\}$`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])
	_, fakeSrv := newFakeLLM(t,
		fmt.Sprintf(`{"thought":"Probe the approved target.","action":"http_probe","url":%q}`, target.URL+"/start"),
		`{"thought":"List files after failure.","action":"list_files"}`,
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 1})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	waitRun(t, e, runID, "awaiting_approval")
	status, body = e.do(t, http.MethodGet, "/api/approvals?status=pending", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("list approvals: %d %s", status, body)
	}
	approvals := decodeMap(t, body)["approvals"].([]any)
	if len(approvals) != 1 {
		t.Fatalf("expected one pending approval: %s", body)
	}
	approvalID := intFrom(approvals[0].(map[string]any)["id"])
	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/approvals/%d/decide", approvalID), e.token, map[string]any{"approve": true, "note": "redirect scope test"})
	if status != http.StatusOK {
		t.Fatalf("approve: %d %s", status, body)
	}
	res := waitRun(t, e, runID, "exhausted", "failed", "solved", "needs_verification")
	probe := stepWithKind(t, res, "http_probe")
	combined := probe["error"].(string) + " " + probe["output"].(string)
	if !strings.Contains(combined, "outside approved scope") {
		t.Fatalf("redirect denial was not recorded on the step: %+v", probe)
	}
	if atomic.LoadInt32(&attackerHits) != 0 {
		t.Fatalf("attacker received %d request(s) despite out-of-scope redirect", atomic.LoadInt32(&attackerHits))
	}
}

func TestRound2SolveBatchLimitSettingAndValidation(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)

	status, body := e.do(t, http.MethodGet, "/api/settings", e.token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"solve_batch_limit":3`) {
		t.Fatalf("default solve_batch_limit should be 3: %d %s", status, body)
	}
	status, body = e.do(t, http.MethodPut, "/api/settings", e.token, map[string]any{"solve_batch_limit": 11})
	if status != http.StatusBadRequest {
		t.Fatalf("expected 400 for solve_batch_limit 11, got %d %s", status, body)
	}
	status, body = e.do(t, http.MethodPut, "/api/settings", e.token, map[string]any{"solve_batch_limit": 5})
	if status != http.StatusOK || !strings.Contains(string(body), `"solve_batch_limit":5`) {
		t.Fatalf("settings update solve_batch_limit: %d %s", status, body)
	}
	// Without an LLM provider, an in-range limit reaches the provider check (503);
	// an out-of-range limit is rejected first (400).
	status, body = e.do(t, http.MethodPost, "/api/platforms/1/solve-batch", e.token, map[string]any{"limit": 4})
	if status != http.StatusServiceUnavailable || !strings.Contains(string(body), "not configured") {
		t.Fatalf("limit 4 should be allowed when configured limit is 5: %d %s", status, body)
	}
	status, body = e.do(t, http.MethodPost, "/api/platforms/1/solve-batch", e.token, map[string]any{"limit": 6})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "limit must be 1-5") {
		t.Fatalf("limit 6 should be rejected: %d %s", status, body)
	}
}
