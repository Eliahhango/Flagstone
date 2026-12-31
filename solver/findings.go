package solver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
)

// findingCategoryLabel returns a readable vulnerability class for a challenge
// category.
func findingCategoryLabel(category string) string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "web":
		return "Web application exploit"
	case "pwn", "binary", "binary exploitation":
		return "Memory corruption exploit"
	case "crypto", "cryptography":
		return "Cryptographic weakness"
	case "rev", "reverse", "reversing", "reverse engineering":
		return "Reverse engineering disclosure"
	case "forensics", "forensic":
		return "Forensic artifact recovery"
	case "misc", "":
		return "Exploit and flag recovery"
	case "osint":
		return "Open-source intelligence disclosure"
	case "stego", "steganography":
		return "Steganographic secret recovery"
	default:
		return strings.TrimSpace(category) + " exploit"
	}
}

// findingSeverity derives a conservative starting severity from the
// challenge category, difficulty, and whether the flag was verified. Operators
// can edit it before publishing.
func findingSeverity(ch db.Challenge, verified bool) string {
	cat := strings.ToLower(strings.TrimSpace(ch.Category))
	diff := strings.ToLower(strings.TrimSpace(ch.Difficulty))
	severity := "medium"
	switch cat {
	case "pwn", "binary", "binary exploitation", "web", "exploit":
		if verified {
			severity = "high"
		} else {
			severity = "medium"
		}
	case "crypto", "cryptography", "rev", "reverse", "reversing", "reverse engineering":
		severity = "medium"
	}
	if verified && (diff == "hard" || diff == "insane") {
		switch severity {
		case "medium":
			severity = "high"
		case "high":
			if diff == "insane" && (cat == "pwn" || cat == "binary" || cat == "web") {
				severity = "critical"
			}
		}
	}
	return severity
}

func findingImpact(ch db.Challenge, flag string, verified bool) string {
	cat := strings.ToLower(strings.TrimSpace(ch.Category))
	verification := "The submitted flag matched the locally stored expected value."
	if verified && ch.ExpectedFlag == "" {
		verification = "The connected platform accepted the submitted flag."
	} else if !verified {
		verification = "The candidate flag matched the configured format but was not independently verified server-side."
	}
	var b strings.Builder
	b.WriteString("Exploiting the weakness demonstrated in this challenge allowed the solver to recover the protected flag")
	if flag != "" {
		fmt.Fprintf(&b, " (`%s`)", flag)
	}
	b.WriteString(".\n\n")
	switch cat {
	case "web":
		b.WriteString("In a real application, an equivalent flaw could let an attacker bypass authorization, read or modify protected data, or take over a user session. ")
	case "pwn", "binary", "binary exploitation":
		b.WriteString("In a real service, an equivalent memory-safety flaw could allow an attacker to crash the process, leak memory, or execute arbitrary code under the service account. ")
	case "crypto", "cryptography":
		b.WriteString("In a real system, an equivalent cryptographic weakness could allow an attacker to recover secrets, forge tokens, or decrypt protected data without authorization. ")
	case "rev", "reverse", "reversing", "reverse engineering":
		b.WriteString("In a real product, failing to protect client-side logic or embedded secrets could let an attacker extract keys, bypass licensing, or understand and defeat protections. ")
	default:
		b.WriteString("In a real deployment, the demonstrated weakness could allow an attacker to recover protected values or bypass the intended challenge. ")
	}
	b.WriteString(verification)
	return b.String()
}

func findingRemediation(ch db.Challenge) string {
	cat := strings.ToLower(strings.TrimSpace(ch.Category))
	switch cat {
	case "web":
		return "Validate and canonicalize all untrusted input on the server, enforce authentication and object-level authorization on every endpoint, avoid interpolating user input into queries or templates, and add regression tests for the reported request sequence."
	case "pwn", "binary", "binary exploitation":
		return "Replace unsafe memory operations with bounds-checked equivalents, enable compiler and OS mitigations (stack protector, ASLR, NX, RELRO, CFI), validate all lengths and indices before use, and add fuzzing or sanitizer coverage for the affected parser."
	case "crypto", "cryptography":
		return "Use standard, well-reviewed cryptographic primitives with adequate key sizes and fresh randomness, avoid reusing nonces or keys, authenticate ciphertexts, and never embed secrets in client-visible artifacts."
	case "rev", "reverse", "reversing", "reverse engineering":
		return "Remove embedded secrets and sensitive business logic from client-distributed artifacts, derive server-side authority for security decisions, and rotate any credential or key recovered during the exercise."
	default:
		return "Remove the exposed secret or weakness from the challenge artifact, enforce verification on the server, and apply the same input-validation and least-privilege principles in production systems."
	}
}

func findingVulnerability(ch db.Challenge, p plan, steps []db.SolverStep) string {
	var b strings.Builder
	if w := strings.TrimSpace(p.Writeup); w != "" {
		b.WriteString(w)
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(ch.Description) != "" {
		b.WriteString("### Challenge context\n\n")
		b.WriteString(truncateText(strings.TrimSpace(ch.Description), 4000))
		b.WriteString("\n")
	}
	var thoughts []string
	for _, st := range steps {
		if st.Kind == "plan" && strings.TrimSpace(st.Thought) != "" {
			thoughts = append(thoughts, fmt.Sprintf("- %s", oneLine(st.Thought, 400)))
		}
	}
	if len(thoughts) > 0 {
		b.WriteString("\n### Analytical path\n\n")
		limit := len(thoughts)
		if limit > 25 {
			limit = 25
		}
		b.WriteString(strings.Join(thoughts[:limit], "\n"))
		b.WriteString("\n")
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		out = "The solver analysed the supplied challenge artifacts with confined tools and derived the flag from observed evidence."
	}
	return truncateText(out, 60000)
}

func findingReproduction(ch db.Challenge, run db.SolverRun, p plan, flag string, steps []db.SolverStep) string {
	var b strings.Builder
	fmt.Fprintf(&b, "1. Create or import the challenge `%s` (category: %s, difficulty: %s).\n", ch.Title, ch.Category, ch.Difficulty)
	if strings.TrimSpace(ch.SourceURL) != "" {
		fmt.Fprintf(&b, "2. Source: %s\n", ch.SourceURL)
	}
	b.WriteString("\n### Recorded solver actions\n\n")
	n := 1
	for _, st := range steps {
		if st.Kind == "plan" || st.Kind == "" {
			continue
		}
		n++
		fmt.Fprintf(&b, "%d. Run `%s`", n, st.Kind)
		if st.Action != "" && st.Action != st.Kind {
			fmt.Fprintf(&b, " (%s)", st.Action)
		}
		b.WriteString(".\n")
		if strings.TrimSpace(st.Input) != "" {
			fmt.Fprintf(&b, "   - Input: `%s`\n", oneLine(st.Input, 600))
		}
		if strings.TrimSpace(st.Output) != "" {
			fmt.Fprintf(&b, "   - Observed output:\n\n     ```\n%s\n     ```\n", indent(truncateText(strings.TrimSpace(st.Output), 1800), "     "))
		}
		if st.Error != "" {
			fmt.Fprintf(&b, "   - Error: %s\n", oneLine(st.Error, 400))
		}
	}
	if n == 1 {
		b.WriteString("No tool steps were recorded for this run.\n")
	}
	n++
	fmt.Fprintf(&b, "%d. Submit the recovered flag `%s` to the challenge. ", n, flag)
	if run.FlagVerified {
		b.WriteString("Flagstone verified the flag and marked the run solved.\n")
	} else {
		b.WriteString("The flag matched the configured format and remains marked needs_verification.\n")
	}
	if strings.TrimSpace(p.Writeup) != "" {
		b.WriteString("\n### Method notes\n\n")
		b.WriteString(strings.TrimSpace(p.Writeup))
		b.WriteString("\n")
	}
	return truncateText(b.String(), 60000)
}

func findingEvidence(ch db.Challenge, run db.SolverRun, dir, writeupRel, writeup string, flag string, verified bool, steps []db.SolverStep, files []string) string {
	var b strings.Builder
	b.WriteString("## Verification\n\n")
	fmt.Fprintf(&b, "- Run: #%d (%s)\n", run.ID, run.Status)
	fmt.Fprintf(&b, "- Model: %s\n", run.Model)
	fmt.Fprintf(&b, "- Steps: %d/%d\n", run.StepsUsed, run.MaxSteps)
	fmt.Fprintf(&b, "- Flag verified: %v\n", verified)
	fmt.Fprintf(&b, "- Flag candidate: `%s`\n", flag)
	if writeupRel != "" {
		fmt.Fprintf(&b, "- Writeup: `%s`\n", writeupRel)
	}
	if ch.ExpectedFlag == "" && verified {
		b.WriteString("- Verification source: connected CTF platform accepted the flag.\n")
	} else if verified {
		b.WriteString("- Verification source: stored expected flag matched exactly.\n")
	}
	b.WriteString("\n## Workspace artifacts\n\n")
	for _, f := range files {
		if sum, err := fileSHA256(dir, f); err == nil {
			fmt.Fprintf(&b, "- `%s` (sha256 `%s`)\n", f, sum)
		} else {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
	}
	b.WriteString("\n## Tool output excerpts\n\n")
	count := 0
	for _, st := range steps {
		if st.Kind == "" || st.Kind == "plan" {
			continue
		}
		count++
		if count > 30 {
			b.WriteString("- Additional tool steps omitted.\n")
			break
		}
		fmt.Fprintf(&b, "### Step %d — %s\n\n", st.StepNumber, st.Kind)
		if strings.TrimSpace(st.Input) != "" {
			fmt.Fprintf(&b, "Input: `%s`\n\n", oneLine(st.Input, 600))
		}
		if strings.TrimSpace(st.Output) != "" {
			fmt.Fprintf(&b, "```\n%s\n```\n\n", truncateText(strings.TrimSpace(st.Output), 3000))
		}
		if st.Error != "" {
			fmt.Fprintf(&b, "Error: %s\n\n", oneLine(st.Error, 500))
		}
	}
	if count == 0 {
		b.WriteString("No tool steps were recorded.\n")
	}
	if records, valid := readTrafficRecords(dir); len(records) > 0 {
		b.WriteString("\n## Hash-chained traffic evidence\n\n")
		fmt.Fprintf(&b, "- Log: `%s` (%d record(s), chain valid: %v)\n", trafficLogRel, len(records), valid)
		if logData, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(trafficLogRel))); err == nil {
			fmt.Fprintf(&b, "- Log sha256: `%s`\n", sha256Hex(logData))
		}
		startIdx := 0
		if len(records) > 25 {
			startIdx = len(records) - 25
			fmt.Fprintf(&b, "- Showing the last %d records.\n", len(records)-startIdx)
		}
		b.WriteString("\n")
		for _, rec := range records[startIdx:] {
			fmt.Fprintf(&b, "- #%d `%s` `%s %s`", rec.Seq, rec.Action, rec.Method, rec.Target)
			if rec.ResponseStatus > 0 {
				fmt.Fprintf(&b, " -> HTTP %d (%d bytes, sha256 `%s`)", rec.ResponseStatus, rec.ResponseBytes, rec.ResponseSHA256)
			} else if rec.ResponseBytes > 0 {
				fmt.Fprintf(&b, " -> %d bytes (sha256 `%s`)", rec.ResponseBytes, rec.ResponseSHA256)
			}
			if rec.Error != "" {
				fmt.Fprintf(&b, " error: %s", oneLine(rec.Error, 200))
			}
			fmt.Fprintf(&b, " hash `%s`\n", rec.Hash)
		}
	}
	if strings.TrimSpace(writeup) != "" && len(writeup) < 20000 {
		b.WriteString("\n## Solver writeup\n\n")
		b.WriteString(writeup)
	}
	return truncateText(b.String(), 120000)
}

// pickFindingPoC returns the most relevant agent-created workspace artifact as
// PoC content, or synthesizes poc.md when no script-like file was produced.
func (s *Service) pickFindingPoC(dir string, ch db.Challenge, files []string, p plan, flag string, steps []db.SolverStep) (path, content string) {
	attachments := map[string]bool{}
	for _, f := range ch.Files {
		attachments[f] = true
	}
	best := ""
	bestScore := -1
	for _, f := range files {
		if f == "writeup.md" || f == "poc.md" || attachments[f] {
			continue
		}
		lower := strings.ToLower(f)
		score := 0
		switch {
		case strings.HasSuffix(lower, ".py"), strings.HasSuffix(lower, ".sh"), strings.HasSuffix(lower, ".js"),
			strings.HasSuffix(lower, ".rb"), strings.HasSuffix(lower, ".pl"), strings.HasSuffix(lower, ".c"),
			strings.HasSuffix(lower, ".cpp"), strings.HasSuffix(lower, ".go"):
			score += 3
		case strings.HasSuffix(lower, ".txt"), strings.HasSuffix(lower, ".md"), strings.HasSuffix(lower, ".json"):
			score += 1
		default:
			continue
		}
		for _, kw := range []string{"poc", "solve", "exploit", "exp", "script"} {
			if strings.Contains(lower, kw) {
				score += 3
				break
			}
		}
		if score > bestScore {
			best = f
			bestScore = score
		}
	}
	if best != "" {
		if data, err := readTextFile(dir, best, 250<<10); err == nil && strings.TrimSpace(data) != "" {
			return best, truncateText(data, 300000)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# PoC — %s\n\n", ch.Title)
	b.WriteString("The solver did not leave a standalone exploit script; below are the exact commands and requests that reproduced the result.\n\n")
	if w := strings.TrimSpace(p.Writeup); w != "" {
		b.WriteString(w)
		b.WriteString("\n\n")
	}
	b.WriteString("## Commands and requests\n\n```sh\n")
	count := 0
	for _, st := range steps {
		if st.Kind == "plan" || st.Kind == "" {
			continue
		}
		count++
		if st.Kind == "run_command" || st.Kind == "run_python" {
			fmt.Fprintf(&b, "# step %d (%s)\n%s\n\n", st.StepNumber, st.Kind, oneLine(st.Input, 1200))
		} else {
			fmt.Fprintf(&b, "# step %d (%s): %s\n\n", st.StepNumber, st.Kind, oneLine(st.Input, 600))
		}
		if count >= 40 {
			break
		}
	}
	fmt.Fprintf(&b, "# submit flag\n# flag: %s\n```\n", flag)
	content = truncateText(b.String(), 300000)
	if _, err := writeTextFile(dir, "poc.md", []byte(content)); err == nil {
		return "poc.md", content
	}
	return "", content
}

// recordAutoFinding creates or updates the detailed finding report linked to a
// solver run. Failure to record a report is logged and never hides the solve.
func (s *Service) recordAutoFinding(ctx context.Context, ch db.Challenge, run db.SolverRun, dir string, p plan, flag string, verified bool, writeupRel, writeup string, steps []db.SolverStep, files []string) {
	summary := strings.TrimSpace(p.Summary)
	if summary == "" {
		if verified {
			summary = "Autonomous solver recovered and verified the challenge flag; detailed reproduction and PoC were generated from recorded tool steps."
		} else {
			summary = "Autonomous solver produced a candidate flag matching the challenge format; server-side verification was not available."
		}
	}
	if len([]rune(summary)) > 4000 {
		summary = string([]rune(summary)[:4000])
	}
	pocPath, pocContent := s.pickFindingPoC(dir, ch, files, p, flag, steps)
	trafficRecords, trafficValid := readTrafficRecords(dir)
	graph := buildEvidenceGraph(ch, dir, files, steps)
	writeEvidenceGraph(dir, graph)
	observedSteps := 0
	for _, st := range steps {
		if st.Kind != "" && st.Kind != "plan" {
			observedSteps++
		}
	}
	challengeID := ch.ID
	runID := run.ID
	f := db.Finding{
		Title:         truncateText(fmt.Sprintf("%s — %s", ch.Title, findingCategoryLabel(ch.Category)), 200),
		ChallengeID:   &challengeID,
		RunID:         &runID,
		PlatformID:    ch.PlatformID,
		Category:      ch.Category,
		Severity:      findingSeverity(ch, verified),
		Status:        "draft",
		Summary:       summary,
		Vulnerability: findingVulnerability(ch, p, steps),
		Impact:        findingImpact(ch, flag, verified),
		Reproduction:  findingReproduction(ch, run, p, flag, steps),
		Remediation:   findingRemediation(ch),
		Evidence:      findingEvidence(ch, run, dir, writeupRel, writeup, flag, verified, steps, files),
		PocPath:       pocPath,
		PocContent:    pocContent,
		FlagCandidate: flag,
		WriteupPath:   writeupRel,
		AutoGenerated: true,
		ProofLevel:    proofLevel(verified, len(trafficRecords), observedSteps),
	}
	f.Report = buildFallbackDetailedReport(ch, f, graph, trafficRecords, trafficValid, writeup)
	saved, err := s.store.UpsertFindingForRun(ctx, f)
	if err != nil {
		logbuf.Warnf("solver", "run #%d auto finding report failed: %v", run.ID, err)
		return
	}
	logbuf.Infof("solver", "run #%d auto-generated finding #%d (%s, %s)", run.ID, saved.ID, saved.Severity, saved.Status)
}
