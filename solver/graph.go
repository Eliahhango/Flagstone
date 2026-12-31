package solver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/db"
)

var (
	graphURLRe       = regexp.MustCompile(`https?://[^\s"'<>\\]+`)
	graphCandidateRe = regexp.MustCompile(`[A-Za-z0-9_]{1,24}\{[^{}\r\n]{1,200}\}`)
	graphHostPortRe  = regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)*[a-z0-9-]+:\d{1,5}\b`)
)

// EvidenceGraph is a deterministic summary of what the solver has actually
// observed: workspace artifacts, endpoints, candidate flags and progress phase.
type EvidenceGraph struct {
	GeneratedAt    string            `json:"generated_at"`
	ChallengeID    int64             `json:"challenge_id"`
	Category       string            `json:"category"`
	Phase          string            `json:"phase"`
	Artifacts      []string          `json:"artifacts"`
	ArtifactHashes map[string]string `json:"artifact_hashes,omitempty"`
	Endpoints      []string          `json:"endpoints"`
	CandidateFlags []string          `json:"candidate_flags"`
	NotesPresent   bool              `json:"notes_present"`
	StepCount      int               `json:"step_count"`
	ToolSteps      int               `json:"tool_steps"`
}

func uniqueStrings(in []string, max int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func graphPhase(steps []db.SolverStep, hasFlags, hasEndpoints bool) string {
	toolSteps, wrotePoC, network := 0, false, false
	for _, st := range steps {
		if st.Kind == "plan" || st.Kind == "" || st.Kind == "triage" {
			continue
		}
		toolSteps++
		switch st.Kind {
		case "write_file":
			if strings.Contains(strings.ToLower(st.Input), "solve") || strings.Contains(strings.ToLower(st.Input), "exploit") || strings.Contains(strings.ToLower(st.Input), "poc") {
				wrotePoC = true
			}
		case "http_probe", "tcp_probe", "http_session", "tcp_session", "port_scan", "http_fuzz":
			network = true
		}
	}
	switch {
	case hasFlags:
		return "verify"
	case wrotePoC:
		return "exploit"
	case network && hasEndpoints:
		return "exploit"
	case toolSteps >= 2:
		return "analyze"
	case toolSteps > 0:
		return "inspect"
	default:
		return "triage"
	}
}

func buildEvidenceGraph(ch db.Challenge, dir string, files []string, steps []db.SolverStep) EvidenceGraph {
	g := EvidenceGraph{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		ChallengeID: ch.ID,
		Category:    ch.Category,
		Artifacts:   uniqueStrings(files, 100),
	}
	if dir != "" {
		g.NotesPresent = fileExists(filepath.Join(dir, "notes.md"))
	}
	if len(g.Artifacts) > 0 && dir != "" {
		hashes := map[string]string{}
		for _, f := range g.Artifacts {
			if strings.HasPrefix(f, ".flagstone/") {
				continue
			}
			if sum, err := fileSHA256(dir, f); err == nil {
				hashes[f] = sum
			}
		}
		if len(hashes) > 0 {
			g.ArtifactHashes = hashes
		}
	}
	var endpoints, candidates []string
	seenOutputs := map[string]bool{}
	for _, st := range steps {
		if st.Kind == "plan" || st.Kind == "" {
			continue
		}
		g.StepCount++
		if st.Kind != "triage" {
			g.ToolSteps++
		}
		text := st.Input + "\n" + st.Output
		for _, u := range graphURLRe.FindAllString(text, 30) {
			u = strings.TrimRight(u, ").,;]")
			endpoints = append(endpoints, u)
		}
		for _, hp := range graphHostPortRe.FindAllString(text, 20) {
			if !strings.Contains(hp, "://") {
				endpoints = append(endpoints, hp)
			}
		}
		// Only harvest candidate flags from actual tool output, never from
		// descriptions or the prompt. This keeps the graph evidence-based.
		if st.Output != "" && !seenOutputs[st.Output] {
			seenOutputs[st.Output] = true
			for _, m := range graphCandidateRe.FindAllString(st.Output, 12) {
				candidates = append(candidates, m)
			}
		}
	}
	g.Endpoints = uniqueStrings(endpoints, 40)
	g.CandidateFlags = uniqueStrings(candidates, 10)
	g.Phase = graphPhase(steps, len(g.CandidateFlags) > 0, len(g.Endpoints) > 0)
	return g
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func writeEvidenceGraph(dir string, g EvidenceGraph) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	raw, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(dir, filepath.FromSlash(evidenceGraphRel))
	if old, err := os.ReadFile(path); err == nil && string(old) == string(raw) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return
	}
	_ = os.WriteFile(path, raw, 0o640)
}

// evidenceGraphPromptSection gives the model a compact, deterministic view of
// observed endpoints and candidate flags so it spends steps on exploitation,
// not on re-reading what earlier tool output already proved.
func evidenceGraphPromptSection(ch db.Challenge, dir string, files []string, steps []db.SolverStep) string {
	g := buildEvidenceGraph(ch, dir, files, steps)
	writeEvidenceGraph(dir, g)
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Evidence graph (deterministic)\nPhase: %s | tool steps: %d | notes: %v\n", g.Phase, g.ToolSteps, g.NotesPresent)
	if len(g.Artifacts) > 0 {
		var shown []string
		for _, a := range g.Artifacts {
			if strings.HasPrefix(a, ".flagstone/") {
				continue
			}
			shown = append(shown, a)
			if len(shown) >= 20 {
				break
			}
		}
		if len(shown) > 0 {
			fmt.Fprintf(&b, "Artifacts: %s\n", strings.Join(shown, ", "))
		}
	}
	if len(g.Endpoints) > 0 {
		fmt.Fprintf(&b, "Observed endpoints: %s\n", strings.Join(g.Endpoints, ", "))
	}
	if len(g.CandidateFlags) > 0 {
		fmt.Fprintf(&b, "Flag-like strings observed in tool output: %s\n", strings.Join(g.CandidateFlags, ", "))
	}
	switch g.Phase {
	case "verify":
		b.WriteString("Next: verify the candidate flag against the challenge evidence, write a clean PoC/writeup, then submit.\n")
	case "exploit":
		b.WriteString("Next: turn the observed weakness into a reproducible PoC and verify its output before submitting.\n")
	case "analyze":
		b.WriteString("Next: test the strongest hypothesis with a concrete command or request; record each result in notes.\n")
	case "inspect":
		b.WriteString("Next: inspect the most promising artifact or read the matching playbook section before probing.\n")
	default:
		b.WriteString("Next: triage artifacts, read the challenge carefully, and form a hypothesis.\n")
	}
	return b.String()
}

// sortedKeys is a small helper kept here for deterministic logs/tests.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
