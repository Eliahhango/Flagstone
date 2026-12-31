package solver

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Eliahhango/Flagstone/db"
)

func TestParsePortSpec(t *testing.T) {
	ports, err := parsePortSpec("443,80,8000-8002,80")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{80, 443, 8000, 8001, 8002}
	if fmt.Sprint(ports) != fmt.Sprint(want) {
		t.Fatalf("ports=%v want %v", ports, want)
	}
	for _, bad := range []string{"0", "70000", "10-5", "80-" + "99999"} {
		if _, err := parsePortSpec(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestCommandPolicyBlocksDestructiveCommands(t *testing.T) {
	blocked := []string{
		"rm -rf /",
		"rm -rf /*",
		"mkfs.ext4 /dev/sda",
		"shutdown -h now",
		"sudo id",
		":(){ :|:& };:",
		"curl http://169.254.169.254/latest/meta-data/",
	}
	for _, cmd := range blocked {
		if err := checkCommandPolicy(cmd); err == nil {
			t.Fatalf("expected blocked: %s", cmd)
		}
	}
	for _, cmd := range []string{"file challenge", "python3 solve.py", "strings -n 5 bin | head"} {
		if err := checkCommandPolicy(cmd); err != nil {
			t.Fatalf("unexpected block %q: %v", cmd, err)
		}
	}
	if err := checkSQLMapPolicy("sqlmap -u http://x/?id=1 --os-shell"); err == nil {
		t.Fatal("expected destructive sqlmap flag blocked")
	}
}

func TestTrafficEvidenceChainAndTamperDetection(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		recordTraffic(dir, TrafficRecord{Action: "http_probe", Target: fmt.Sprintf("http://127.0.0.1/%d", i), Method: "GET", ResponseStatus: 200, ResponseBytes: 5})
	}
	records, valid := readTrafficRecords(dir)
	if !valid || len(records) != 3 {
		t.Fatalf("expected valid 3-record chain, got valid=%v len=%d", valid, len(records))
	}
	if records[0].Seq != 1 || records[2].PrevHash != records[1].Hash {
		t.Fatalf("chain fields invalid: %+v", records)
	}
	// Tamper with the middle record and verify detection.
	path := filepath.Join(dir, filepath.FromSlash(trafficLogRel))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), "http://127.0.0.1/1", "http://127.0.0.1/9", 1)
	if tampered == string(raw) {
		t.Fatal("tamper replacement did not change log")
	}
	if err := os.WriteFile(path, []byte(tampered), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, valid := readTrafficRecords(dir); valid {
		t.Fatal("tampered evidence chain must be reported invalid")
	}
}

func TestPortScanAndHTTPFuzzInScope(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			_, _ = conn.Write([]byte("banner-ok\n"))
			_ = conn.Close()
		}
	}()
	defer ln.Close()
	dir := t.TempDir()
	out, err := executePortScan(context.Background(), plan{Action: "port_scan", Host: "127.0.0.1", Ports: fmt.Sprintf("%d", port)}, dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, fmt.Sprintf("%d/tcp open", port)) || !strings.Contains(out, "banner-ok") {
		t.Fatalf("unexpected port scan output: %s", out)
	}
	records, valid := readTrafficRecords(dir)
	if !valid || len(records) == 0 || records[0].Action != "port_scan" {
		t.Fatalf("port scan traffic evidence missing: valid=%v %+v", valid, records)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<title>Admin Panel</title>secret"))
		case "/missing":
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	fuzzDir := t.TempDir()
	fuzzOut, err := executeHTTPFuzz(context.Background(), plan{
		Action: "http_fuzz", Method: "GET", URL: srv.URL, Paths: []string{"/admin", "/missing"},
	}, []db.ApprovedScopeEntry{{Host: "127.0.0.1", Port: portOfURL(t, srv.URL), Protocol: "http"}}, fuzzDir, 9)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fuzzOut, "200") || !strings.Contains(fuzzOut, "Admin Panel") || !strings.Contains(fuzzOut, "404") {
		t.Fatalf("unexpected fuzz output: %s", fuzzOut)
	}
	recs, valid := readTrafficRecords(fuzzDir)
	if !valid || len(recs) != 2 {
		t.Fatalf("expected 2 fuzz evidence records, got valid=%v len=%d", valid, len(recs))
	}
}

func portOfURL(t *testing.T, raw string) int {
	t.Helper()
	u, err := validateProbeURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	port := 80
	if p := u.Port(); p != "" {
		_, _ = fmt.Sscan(p, &port)
	}
	return port
}

func TestEvidenceGraphExtractsObservations(t *testing.T) {
	ch := db.Challenge{ID: 4, Category: "web"}
	steps := []db.SolverStep{
		{Kind: "http_session", Input: `{"urls":["http://127.0.0.1:8080/login"]}`, Output: "HTTP 200\nflag{candidate_from_tool}"},
		{Kind: "run_command", Input: `{"command":"strings bin"}`, Output: "interesting clue"},
	}
	dir := t.TempDir()
	g := buildEvidenceGraph(ch, dir, []string{"challenge.bin"}, steps)
	if len(g.Endpoints) == 0 || !strings.Contains(strings.Join(g.Endpoints, ","), "http://127.0.0.1:8080/login") {
		t.Fatalf("endpoint missing: %+v", g.Endpoints)
	}
	if len(g.CandidateFlags) != 1 || g.CandidateFlags[0] != "flag{candidate_from_tool}" {
		t.Fatalf("candidate flags missing: %+v", g.CandidateFlags)
	}
	if g.Phase != "verify" {
		t.Fatalf("expected verify phase, got %s", g.Phase)
	}
	section := evidenceGraphPromptSection(ch, dir, []string{"challenge.bin"}, steps)
	if !strings.Contains(section, "Observed endpoints") || !strings.Contains(section, "Flag-like strings") {
		t.Fatalf("graph prompt missing sections: %s", section)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(evidenceGraphRel))); err != nil {
		t.Fatalf("evidence graph file not written: %v", err)
	}
	raw, _ := json.Marshal(g)
	if !json.Valid(raw) {
		t.Fatal("graph JSON invalid")
	}
}

func TestProofLevel(t *testing.T) {
	if proofLevel(true, 0, 0) != "verified" {
		t.Fatal("verified flag must be verified proof")
	}
	if proofLevel(false, 1, 0) != "observed" || proofLevel(false, 0, 1) != "observed" {
		t.Fatal("recorded evidence must be observed proof")
	}
	if proofLevel(false, 0, 0) != "claimed" {
		t.Fatal("no evidence must be claimed proof")
	}
}

// Keep unused time import check anchored for future timing tests.
var _ = time.Second
