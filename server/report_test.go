package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func klenStyleReport(marker string) string {
	return fmt.Sprintf(`## Overview

%s: the admin endpoint trusts a client-supplied role header.

## Impact

A normal user can read protected admin configuration.

## Affected scope

- Asset: http://127.0.0.1:8080/admin
- Parameter: X-Role header

## Reproduction steps

1. Send GET /admin with header X-Role: admin.
2. Observe HTTP 200 and admin configuration data.

## Evidence

`+"```"+`http
GET /admin HTTP/1.1
X-Role: admin
`+"```"+`

## PoC

`+"```"+`sh
curl -H 'X-Role: admin' http://127.0.0.1:8080/admin
`+"```"+`

## Root cause

The server reads authorization from a client header instead of the session.

## Remediation

Use only the server-side session role for authorization and add a regression test.
`, marker)
}

func TestDetailedReportWriterAutoAndManual(t *testing.T) {
	e := setupEnv(t)
	e.auth(t)
	const secretFlag = "flag{report_writer_ok}"

	status, body := e.do(t, http.MethodPost, "/api/challenges", e.token, map[string]any{
		"title": "Report writer demo", "category": "web", "difficulty": "medium",
		"description":   "A protected admin endpoint trusts a client-supplied role header.",
		"expected_flag": secretFlag,
		"files":         []map[string]any{{"path": "solve.sh", "content": "echo report-writer-demo\n"}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create challenge: %d %s", status, body)
	}
	chID := intFrom(decodeMap(t, body)["challenge"].(map[string]any)["id"])

	submit := fmt.Sprintf(`{"thought":"Submit the verified flag.","action":"submit","flag":%q,"writeup":"# Method\n\nVerified the admin role header bypass and submitted the flag.","summary":"Verified admin role bypass."}`, secretFlag)
	fake, fakeSrv := newFakeLLM(t,
		submit,
		klenStyleReport("AUTO REPORT MARKER"),
		klenStyleReport("MANUAL REPORT MARKER"),
	)
	createFakeProfile(t, e, fakeSrv.URL)

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/challenges/%d/runs", chID), e.token, map[string]any{"max_steps": 2})
	if status != http.StatusAccepted {
		t.Fatalf("start run: %d %s", status, body)
	}
	runID := intFrom(decodeMap(t, body)["run"].(map[string]any)["id"])
	res := waitRun(t, e, runID, "solved", "failed", "exhausted", "needs_verification")
	if res["run"].(map[string]any)["status"] != "solved" {
		t.Fatalf("unexpected run result: %s", res)
	}

	status, body = e.do(t, http.MethodGet, "/api/findings", e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("list findings: %d %s", status, body)
	}
	findings := decodeMap(t, body)["findings"].([]any)
	if len(findings) != 1 {
		t.Fatalf("expected one auto finding: %s", body)
	}
	findingID := intFrom(findings[0].(map[string]any)["id"])

	status, body = e.do(t, http.MethodGet, fmt.Sprintf("/api/findings/%d", findingID), e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("get finding: %d %s", status, body)
	}
	f := decodeMap(t, body)["finding"].(map[string]any)
	report, _ := f["report"].(string)
	if !strings.Contains(report, "AUTO REPORT MARKER") {
		t.Fatalf("auto report writer output not saved: %s", body)
	}
	for _, heading := range []string{"## Overview", "## Impact", "## Affected scope", "## Reproduction steps", "## Evidence", "## PoC", "## Root cause", "## Remediation"} {
		if !strings.Contains(report, heading) {
			t.Fatalf("auto detailed report missing %q: %s", heading, report)
		}
	}

	status, body = e.do(t, http.MethodPost, fmt.Sprintf("/api/findings/%d/report", findingID), e.token, nil)
	if status != http.StatusOK {
		t.Fatalf("generate finding report: %d %s", status, body)
	}
	updated := decodeMap(t, body)["finding"].(map[string]any)
	report, _ = updated["report"].(string)
	if !strings.Contains(report, "MANUAL REPORT MARKER") {
		t.Fatalf("manual report writer output not saved: %s", body)
	}

	fake.mu.Lock()
	calls := fake.calls
	fake.mu.Unlock()
	if calls != 3 {
		t.Fatalf("expected submit + auto report + manual report calls (3), got %d", calls)
	}
}
