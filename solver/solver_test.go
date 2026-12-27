package solver

import (
	"context"
	"strings"
	"testing"
	"time"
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
	p, err = parsePlan(`{"action":"run_python","path":"a.py","timeout_seconds":99}`)
	if err != nil || p.TimeoutSeconds != 15 {
		t.Fatalf("timeout should clamp: %+v %v", p, err)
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
	out, code, err := runPython(context.Background(), dir, "check.py", nil, 10*time.Second)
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
	if _, _, err := runPython(context.Background(), dir, "missing.py", nil, time.Second); err == nil {
		t.Fatal("missing script must fail")
	}
	if _, err := writeTextFile(dir, "loop.py", []byte("while True:\n    pass\n")); err != nil {
		t.Fatal(err)
	}
	_, _, err = runPython(context.Background(), dir, "loop.py", nil, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout, got %v", err)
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
