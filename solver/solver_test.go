package solver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Eliahhango/Flagstone/db"
)

func TestParsePlan(t *testing.T) {
	p, err := parsePlan("```json\n{\"thought\":\"look\",\"action\":\"read_file\",\"path\":\"note.txt\"}\n```")
	if err != nil || p.Action != "read_file" || p.Path != "note.txt" {
		t.Fatalf("parse fenced plan: %+v %v", p, err)
	}
	if _, err := parsePlan(`{"action":"shell"}`); err == nil || !strings.Contains(err.Error(), "unknown action") {
		t.Fatalf("expected unknown action error, got %v", err)
	}
	if _, err := parsePlan(`{"action":"write_file"}`); err == nil {
		t.Fatal("write_file without path must fail")
	}
	if _, err := parsePlan(`not json`); err == nil {
		t.Fatal("non-JSON must fail")
	}
	p, err = parsePlan(`{"action":"run_python","path":"a.py","timeout_seconds":999}`)
	if err != nil || p.TimeoutSeconds != 600 {
		t.Fatalf("run_python timeout should clamp to 600: %+v %v", p, err)
	}
	p, err = parsePlan(`{"action":"run_command","command":"echo ok","timeout_seconds":45}`)
	if err != nil || p.TimeoutSeconds != 45 {
		t.Fatalf("run_command timeout up to 600 should be accepted: %+v %v", p, err)
	}
	if _, err := parsePlan(`{"action":"http_probe","url":"https://example.com","timeout_seconds":99}`); err != nil {
		t.Fatalf("http_probe parse failed: %v", err)
	} else {
		p, _ = parsePlan(`{"action":"http_probe","url":"https://example.com","timeout_seconds":99}`)
		if p.TimeoutSeconds != 30 {
			t.Fatalf("non-shell timeout should clamp to 30, got %d", p.TimeoutSeconds)
		}
	}
	if _, err := parsePlan(`{"action":"run_command"}`); err == nil || !strings.Contains(err.Error(), "requires command") {
		t.Fatalf("run_command without command must fail, got %v", err)
	}
	if _, err := parsePlan(`{"action":"search_files"}`); err == nil || !strings.Contains(err.Error(), "requires query") {
		t.Fatalf("search_files without query must fail, got %v", err)
	}
	p, err = parsePlan(`{"action":"http_probe","url":"https://example.com","headers":{"Cookie":"a=b"},"method":"post","body":"x=1"}`)
	if err != nil || p.Method != "POST" || p.Headers["Cookie"] != "a=b" || p.Body != "x=1" {
		t.Fatalf("http_probe normalization: %+v %v", p, err)
	}
	if _, err := parsePlan(`{"action":"http_probe","url":"https://example.com","headers":{"Bad Header":"x"}}`); err == nil {
		t.Fatal("invalid header name must fail")
	}
	if _, err := parsePlan(`{"action":"http_probe","url":"https://example.com","method":"TRACE"}`); err == nil {
		t.Fatal("disallowed HTTP method must fail")
	}
	p, err = parsePlan(`{"action":"tcp_probe","host":"127.0.0.1","port":1337,"data":"hi"}`)
	if err != nil || p.Host != "127.0.0.1" || p.Port != 1337 || p.Data != "hi" {
		t.Fatalf("tcp_probe parse: %+v %v", p, err)
	}
	for _, bad := range []string{
		`{"action":"tcp_probe","host":"http://x","port":80}`,
		`{"action":"tcp_probe","host":"localhost","port":0}`,
		`{"action":"tcp_probe","host":"localhost","port":70000}`,
	} {
		if _, err := parsePlan(bad); err == nil {
			t.Fatalf("expected tcp_probe rejection for %s", bad)
		}
	}
	if _, err := parsePlan(`{"action":"read_file","path":"x","unknown":1}`); err == nil {
		t.Fatal("unknown fields must be rejected")
	}
}

func TestCleanPathAndWriteRead(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{"", "../x", "/etc/passwd", "a/../../x", ".git/config", "a\x00b", `a\b`} {
		if _, err := cleanRelPath(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
	if _, err := writeTextFile(dir, "poc/solve.py", []byte("print('ok')\n")); err != nil {
		t.Fatal(err)
	}
	got, err := readTextFile(dir, "poc/solve.py", MaxFileBytes)
	if err != nil || got != "print('ok')\n" {
		t.Fatalf("read back: %q %v", got, err)
	}
	if _, err := writeTextFile(dir, "binary.bin", []byte{0, 1, 2}); err == nil {
		t.Fatal("NUL bytes must be rejected")
	}
	if _, err := writeTextFile(dir, "big.txt", make([]byte, MaxFileBytes+1)); err == nil {
		t.Fatal("oversized file must be rejected")
	}
}

func TestRunPythonSandbox(t *testing.T) {
	dir := t.TempDir()
	script := `import os, socket
print("sum", 2 + 3)
print("netblocked", end=" ")
try:
    s = socket.socket()
    s.settimeout(0.2)
    s.connect(("1.1.1.1", 80))
    print("NO")
except OSError:
    print("YES")
try:
    open("/etc/flagstone-write-test", "w").write("x")
    print("system_write NO")
except OSError:
    print("system_write YES")
open("out.txt", "w").write("workspace-writable")
print("cwd", os.path.isdir(os.getcwd()))
`
	if _, err := writeTextFile(dir, "check.py", []byte(script)); err != nil {
		t.Fatal(err)
	}
	out, code, err := runPython(context.Background(), dir, "check.py", nil, 10*time.Second, false)
	if err != nil {
		t.Fatalf("sandbox run failed: %v", err)
	}
	if code != 0 {
		t.Fatalf("unexpected exit code %d output=%s", code, out)
	}
	for _, want := range []string{"sum 5", "netblocked YES", "system_write YES", "cwd True"} {
		if !strings.Contains(out, want) {
			t.Fatalf("sandbox output missing %q:\n%s", want, out)
		}
	}
	if data, err := readTextFile(dir, "out.txt", 1024); err != nil || data != "workspace-writable" {
		t.Fatalf("workspace write not visible: %q %v", data, err)
	}
	if _, _, err := runPython(context.Background(), dir, "missing.py", nil, time.Second, false); err == nil {
		t.Fatal("missing script must fail")
	}
	if _, err := writeTextFile(dir, "loop.py", []byte("while True:\n    pass\n")); err != nil {
		t.Fatal(err)
	}
	_, _, err = runPython(context.Background(), dir, "loop.py", nil, 300*time.Millisecond, false)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestSandboxHidesHostHomeAndSecrets(t *testing.T) {
	dir := t.TempDir()
	hostSecret, err := os.CreateTemp("", "flagstone-host-secret-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(hostSecret.Name())
	if _, err := hostSecret.WriteString("do-not-leak"); err != nil {
		t.Fatal(err)
	}
	_ = hostSecret.Close()
	script := `import os
print("host_home_hidden", end=" ")
print("YES" if not os.path.exists("/home/eliah") else "NO")
print("host_tmp_secret_hidden", end=" ")
print("YES" if not os.path.exists(` + strconv.Quote(hostSecret.Name()) + `) else "NO")
`
	if _, err := writeTextFile(dir, "check.py", []byte(script)); err != nil {
		t.Fatal(err)
	}
	out, code, err := runPython(context.Background(), dir, "check.py", nil, 10*time.Second, false)
	if err != nil || code != 0 {
		t.Fatalf("sandbox python failed: code=%d err=%v out=%s", code, err, out)
	}
	for _, want := range []string{"host_home_hidden YES", "host_tmp_secret_hidden YES"} {
		if !strings.Contains(out, want) {
			t.Fatalf("sandbox leaked host directories, missing %q:\n%s", want, out)
		}
	}
	cmd := `if [ -e /home/eliah ]; then echo host_home NO; else echo host_home YES; fi`
	out, code, err = runCommand(context.Background(), dir, cmd, 10*time.Second, false)
	if err != nil || code != 0 || !strings.Contains(out, "host_home YES") {
		t.Fatalf("run_command leaked host home: code=%d err=%v out=%s", code, err, out)
	}
}

func TestValidateProbeURL(t *testing.T) {
	if _, err := validateProbeURL("https://example.com/path?q=1"); err != nil {
		t.Fatalf("valid URL rejected: %v", err)
	}
	for _, bad := range []string{"", "file:///etc/passwd", "ftp://x", "http://user:pass@x/", "javascript:alert(1)"} {
		if _, err := validateProbeURL(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestRunCommandSandbox(t *testing.T) {
	dir := t.TempDir()
	netcheck := `import socket
try:
    s = socket.socket()
    s.settimeout(0.2)
    s.connect(("1.1.1.1", 80))
    print("netblocked NO")
except OSError:
    print("netblocked YES")
`
	if _, err := writeTextFile(dir, "netcheck.py", []byte(netcheck)); err != nil {
		t.Fatal(err)
	}
	cmd := `printf 'cmd-ok\n' > out.txt
cat out.txt
echo sum=$((2+3))
python3 netcheck.py
if (echo x > /etc/flagstone-cmd-test) 2>/dev/null; then echo system_write NO; else echo system_write YES; fi`
	out, code, err := runCommand(context.Background(), dir, cmd, 10*time.Second, false)
	if err != nil {
		t.Fatalf("run_command failed: %v", err)
	}
	if code != 0 {
		t.Fatalf("unexpected exit code %d output=%s", code, out)
	}
	for _, want := range []string{"cmd-ok", "sum=5", "netblocked YES", "system_write YES"} {
		if !strings.Contains(out, want) {
			t.Fatalf("run_command output missing %q:\n%s", want, out)
		}
	}
	if data, err := readTextFile(dir, "out.txt", 1024); err != nil || data != "cmd-ok\n" {
		t.Fatalf("workspace write not visible: %q %v", data, err)
	}
	if _, _, err := runCommand(context.Background(), dir, "", time.Second, false); err == nil {
		t.Fatal("empty command must fail")
	}
	_, _, err = runCommand(context.Background(), dir, "sleep 2", 300*time.Millisecond, false)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected command timeout, got %v", err)
	}
}

func TestSearchWorkspace(t *testing.T) {
	dir := t.TempDir()
	if _, err := writeTextFile(dir, "notes/a.txt", []byte("alpha key=flag{one}\nbeta line\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := writeTextFile(dir, "notes/b.txt", []byte("nothing here\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeBinaryFile(dir, "blob.bin", []byte{'f', 'l', 'a', 'g', 0, '{', 'x', '}'}); err != nil {
		t.Fatal(err)
	}
	out, err := searchWorkspace(dir, `flag\{[a-z]+\}`, "")
	if err != nil || !strings.Contains(out, "notes/a.txt:1:") || strings.Contains(out, "blob.bin") {
		t.Fatalf("search workspace: %q %v", out, err)
	}
	out, err = searchWorkspace(dir, "beta", "notes/a.txt")
	if err != nil || !strings.Contains(out, "notes/a.txt:2:") {
		t.Fatalf("file search should match beta: %q %v", out, err)
	}
	out, err = searchWorkspace(dir, "alpha", "notes")
	if err != nil || !strings.Contains(out, "notes/a.txt:1:") {
		t.Fatalf("subdir search: %q %v", out, err)
	}
	if _, err := searchWorkspace(dir, "([", ""); err == nil {
		t.Fatal("invalid regex must fail")
	}
	if _, err := searchWorkspace(dir, "x", "../escape"); err == nil {
		t.Fatal("path escape must fail")
	}
	out, err = searchWorkspace(dir, "does-not-exist", "")
	if err != nil || !strings.Contains(out, "no matches") {
		t.Fatalf("no matches output: %q %v", out, err)
	}
}

func TestExecuteHTTPProbeRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Probe", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, "method=%s header=%s body=%s", r.Method, r.Header.Get("X-Test"), string(body))
	}))
	defer srv.Close()
	scopeEntry, err := httpProbeScope(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	out, err := executeHTTPProbe(context.Background(), plan{
		URL: srv.URL + "/echo", Method: "POST",
		Headers: map[string]string{"X-Test": "abc", "Content-Type": "text/plain"},
		Body:    "hello",
	}, []db.ApprovedScopeEntry{scopeEntry})
	if err != nil {
		t.Fatalf("executeHTTPProbe: %v", err)
	}
	for _, want := range []string{"HTTP 201", "X-Probe: yes", "method=POST header=abc body=hello"} {
		if !strings.Contains(out, want) {
			t.Fatalf("probe output missing %q:\n%s", want, out)
		}
	}
	if _, err := executeHTTPProbe(context.Background(), plan{URL: "file:///etc/passwd"}, []db.ApprovedScopeEntry{scopeEntry}); err == nil {
		t.Fatal("non-http URL must fail")
	}
}

func TestExecuteTCPProbe(t *testing.T) {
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
		buf := make([]byte, 4)
		_, _ = io.ReadFull(conn, buf)
		_, _ = conn.Write([]byte("pong:" + string(buf)))
	}()
	addr := ln.Addr().(*net.TCPAddr)
	out, err := executeTCPProbe(context.Background(), plan{Host: "127.0.0.1", Port: addr.Port, Data: "ping"})
	if err != nil {
		t.Fatalf("executeTCPProbe: %v", err)
	}
	if !strings.Contains(out, "pong:ping") || !strings.Contains(out, "sent 4 bytes") {
		t.Fatalf("unexpected tcp output: %q", out)
	}
	if _, err := executeTCPProbe(context.Background(), plan{Host: "http://x", Port: 80}); err == nil {
		t.Fatal("invalid tcp host must fail")
	}
}

var _ = json.Marshal
var _ = strconv.Itoa
