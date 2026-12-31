package solver

import (
	"strings"
	"testing"

	"github.com/Eliahhango/Flagstone/db"
)

const goodDetailedReport = `## Overview

Broken access control on /admin.

## Impact

A normal user can read admin data.

## Affected scope

- Asset: http://127.0.0.1:8080/admin
- Parameter: X-Role header

## Reproduction steps

1. Send GET /admin with X-Role: admin.

## Evidence

` + "```" + `http
GET /admin HTTP/1.1
X-Role: admin
` + "```" + `

## PoC

` + "```" + `sh
curl -H 'X-Role: admin' http://127.0.0.1:8080/admin
` + "```" + `

## Root cause

The server trusts a client role header.

## Remediation

Read the role from the server session only.
`

func TestDetailedReportValidationAndNormalization(t *testing.T) {
	if err := validateDetailedReport(goodDetailedReport); err != nil {
		t.Fatalf("valid report rejected: %v", err)
	}
	if err := validateDetailedReport("## Overview\n\nOnly one section."); err == nil {
		t.Fatal("incomplete report should be rejected")
	}
	normalized, err := normalizeDetailedReport("```markdown\n" + strings.TrimSpace(goodDetailedReport) + "\n```")
	if err != nil {
		t.Fatalf("fenced report rejected: %v", err)
	}
	if strings.HasPrefix(normalized, "```") || !strings.Contains(normalized, "## Remediation") {
		t.Fatalf("unexpected normalized report: %q", normalized)
	}
}

func TestFallbackDetailedReportHasAllSectionsAndEvidence(t *testing.T) {
	ch := db.Challenge{ID: 9, Title: "Demo web target", Category: "web", Difficulty: "medium", Description: "A demo application."}
	f := db.Finding{
		Title:         "Demo finding",
		Category:      "web",
		Severity:      "high",
		Status:        "draft",
		ProofLevel:    "verified",
		Summary:       "A protected endpoint trusts a client role header.",
		Vulnerability: "The server trusts X-Role.",
		Impact:        "Admin data disclosure.",
		Reproduction:  "1. Send GET /admin with X-Role: admin.",
		Remediation:   "Use the session role.",
		Evidence:      "## Verification\n\n- Flag verified: true\n\n## Tool output excerpts\n\n```\nHTTP 200 admin\n```",
		PocPath:       "poc.sh",
		PocContent:    "curl -H 'X-Role: admin' http://127.0.0.1:8080/admin\n",
	}
	graph := EvidenceGraph{Endpoints: []string{"http://127.0.0.1:8080/admin"}, Artifacts: []string{"poc.sh"}}
	report := buildFallbackDetailedReport(ch, f, graph, []TrafficRecord{{Seq: 1}}, true, "# Writeup\n\nObserved admin access.")
	for _, section := range detailedReportSections {
		if !strings.Contains(report, "## "+section+"\n") {
			t.Fatalf("fallback report missing section %q:\n%s", section, report)
		}
	}
	if !strings.Contains(report, "### Verification") || strings.Contains(report, "\n## Verification") {
		t.Fatalf("evidence headings were not nested under Evidence:\n%s", report)
	}
	if !strings.Contains(report, "http://127.0.0.1:8080/admin") || !strings.Contains(report, "poc.sh") {
		t.Fatalf("fallback report missed scope evidence:\n%s", report)
	}
}

func TestDetailedReportPromptDoesNotIncludeStoredExpectedFlag(t *testing.T) {
	secret := "flag{stored_expected_value}"
	ch := db.Challenge{ID: 3, Title: "Prompt test", ExpectedFlag: secret, Description: "Find the flag."}
	prompt := buildDetailedReportPrompt(db.Finding{Title: "Finding", Category: "web"}, &ch, nil)
	if strings.Contains(prompt, secret) {
		t.Fatal("stored expected flag leaked into report writer prompt")
	}
	for _, section := range detailedReportSections {
		if !strings.Contains(prompt, "## "+section) {
			t.Fatalf("report writer prompt missing section %q", section)
		}
	}
}
