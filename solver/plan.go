package solver

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
)

type plan struct {
	Thought        string   `json:"thought"`
	Action         string   `json:"action"`
	Path           string   `json:"path"`
	Content        string   `json:"content"`
	Args           []string `json:"args"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	URL            string   `json:"url"`
	Flag           string   `json:"flag"`
	Writeup        string   `json:"writeup"`
	Summary        string   `json:"summary"`
}

var allowedActions = map[string]bool{
	"list_files": true,
	"read_file":  true,
	"write_file": true,
	"run_python": true,
	"http_probe": true,
	"submit":     true,
}

// parsePlan extracts a strict JSON action object from a model reply. Code
// fences are tolerated; unknown actions and missing required fields fail.
func parsePlan(reply string) (plan, error) {
	raw := strings.TrimSpace(reply)
	if strings.HasPrefix(raw, "```") {
		if i := strings.Index(raw, "\n"); i >= 0 {
			raw = raw[i+1:]
		}
		raw = strings.TrimSuffix(strings.TrimSpace(raw), "```")
	}
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return plan{}, fmt.Errorf("reply did not contain a JSON object")
	}
	var p plan
	dec := json.NewDecoder(strings.NewReader(raw[start : end+1]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return plan{}, fmt.Errorf("invalid action JSON: %w", err)
	}
	p.Action = strings.ToLower(strings.TrimSpace(p.Action))
	if !allowedActions[p.Action] {
		return plan{}, fmt.Errorf("unknown action %q", p.Action)
	}
	if len([]rune(p.Thought)) > 2000 {
		p.Thought = string([]rune(p.Thought)[:2000])
	}
	switch p.Action {
	case "read_file", "write_file", "run_python":
		if strings.TrimSpace(p.Path) == "" {
			return p, fmt.Errorf("action %s requires path", p.Action)
		}
	case "http_probe":
		if strings.TrimSpace(p.URL) == "" {
			return p, fmt.Errorf("action http_probe requires url")
		}
	case "submit":
		if strings.TrimSpace(p.Flag) == "" && strings.TrimSpace(p.Writeup) == "" {
			return p, fmt.Errorf("action submit requires flag and writeup")
		}
	}
	if p.TimeoutSeconds <= 0 {
		p.TimeoutSeconds = 8
	}
	if p.TimeoutSeconds > 15 {
		p.TimeoutSeconds = 15
	}
	return p, nil
}

const systemPrompt = `You are Flagstone, an autonomous CTF challenge solver. You solve authorized capture-the-flag challenges quickly and leave a complete, reproducible proof of concept in the challenge workspace.

You must reply with ONE JSON object and nothing else. No markdown fences, no prose outside the object. Allowed shapes:
{"thought":"brief reasoning","action":"list_files"}
{"thought":"...","action":"read_file","path":"challenge.py"}
{"thought":"...","action":"write_file","path":"solve.py","content":"...full script..."}
{"thought":"...","action":"run_python","path":"solve.py","args":[],"timeout_seconds":8}
{"thought":"...","action":"http_probe","url":"http://..."}
{"thought":"...","action":"submit","flag":"flag{...}","writeup":"# ...explanation of vulnerability and exploit steps...","summary":"one line"}

Rules:
- Work only inside the challenge workspace using the provided actions. Paths are relative; no absolute paths or "..".
- run_python executes in a bubblewrap sandbox with NO network, read-only system mounts, and only the workspace writable. Use it to inspect files, decode data, or run your exploit against local artifacts.
- http_probe requires explicit human approval and makes a single bounded GET request to the exact URL you provide. Prefer local analysis first.
- Before submitting, write a complete reproducible PoC script (for example solve.py) into the workspace when the challenge requires one, and include a full writeup explaining the vulnerability, method, and how the script derives/verifies the flag.
- Do not guess wildly. Observe tool output, iterate, and stay within the step budget. Submit once you have the flag.`

func buildPrompt(ch db.Challenge, run db.SolverRun, files []string, steps []db.SolverStep) string {
	var b strings.Builder
	b.WriteString(systemPrompt)
	b.WriteString("\n\n## Challenge\n")
	fmt.Fprintf(&b, "Title: %s\nCategory: %s\nDifficulty: %s\n", ch.Title, ch.Category, ch.Difficulty)
	b.WriteString("Description:\n")
	b.WriteString(ch.Description)
	b.WriteString("\n\n## Workspace files\n")
	if len(files) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, f := range files {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	fmt.Fprintf(&b, "\n## Budget\nStep %d of %d. Steps remaining (including this one): %d.\n",
		run.StepsUsed+1, run.MaxSteps, run.MaxSteps-run.StepsUsed)
	if strings.TrimSpace(run.Instructions) != "" {
		b.WriteString("\n## Operator instructions\n")
		b.WriteString(run.Instructions)
		b.WriteString("\n")
	}
	b.WriteString("\n## Transcript so far\n")
	if len(steps) == 0 {
		b.WriteString("(no actions yet)\n")
	} else {
		for _, st := range steps {
			switch st.Kind {
			case "plan":
				fmt.Fprintf(&b, "[step %d decision] thought=%s action=%s input=%s\n", st.StepNumber, truncateText(st.Thought, 800), st.Action, truncateText(st.Input, 600))
			default:
				fmt.Fprintf(&b, "[step %d %s] %s\n", st.StepNumber, st.Kind, truncateText(st.Output, 3500))
				if st.Error != "" {
					fmt.Fprintf(&b, "[step %d error] %s\n", st.StepNumber, truncateText(st.Error, 800))
				}
			}
		}
	}
	b.WriteString("\nRespond with the next JSON action object now.")
	return b.String()
}
