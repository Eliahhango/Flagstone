package solver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
)

type plan struct {
	Thought        string            `json:"thought"`
	Action         string            `json:"action"`
	Path           string            `json:"path"`
	Content        string            `json:"content"`
	Command        string            `json:"command"`
	Query          string            `json:"query"`
	Args           []string          `json:"args"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers"`
	Body           string            `json:"body"`
	Host           string            `json:"host"`
	Port           int               `json:"port"`
	Data           string            `json:"data"`
	Flag           string            `json:"flag"`
	Writeup        string            `json:"writeup"`
	Summary        string            `json:"summary"`
	Text           string            `json:"text"`
	Urls           []string          `json:"urls"`
	Exchanges      []exchange        `json:"exchanges"`
	Framing        string            `json:"framing"`
}

// exchange is one send/recv round in a tcp_session action.
type exchange struct {
	Data      string `json:"data"`
	RecvBytes int    `json:"recv_bytes,omitempty"`
	WaitMS    int    `json:"wait_ms,omitempty"`
}

var allowedActions = map[string]bool{
	"list_files":   true,
	"read_file":    true,
	"write_file":   true,
	"search_files": true,
	"run_python":   true,
	"run_command":  true,
	"http_probe":   true,
	"tcp_probe":    true,
	"http_session": true,
	"tcp_session":  true,
	"add_note":     true,
	"read_notes":   true,
	"submit":       true,
}

// parsePlan extracts a strict JSON action object from a model reply. Code
// fences are tolerated; unknown actions, missing required fields, and trailing
// garbage after the JSON object fail.
func parsePlan(reply string) (plan, error) {
	raw := strings.TrimSpace(reply)
	if strings.HasPrefix(raw, "```") {
		if i := strings.Index(raw, "\n"); i >= 0 {
			raw = raw[i+1:]
		}
		raw = strings.TrimSuffix(strings.TrimSpace(raw), "```")
	}
	start := strings.Index(raw, "{")
	if start < 0 {
		return plan{}, fmt.Errorf("reply did not contain a JSON object")
	}
	var p plan
	dec := json.NewDecoder(strings.NewReader(raw[start:]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return plan{}, fmt.Errorf("invalid action JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return plan{}, errors.New("invalid action JSON: trailing data after JSON object")
		}
		return plan{}, fmt.Errorf("invalid action JSON: trailing data after JSON object: %w", err)
	}
	p.Action = strings.ToLower(strings.TrimSpace(p.Action))
	if !allowedActions[p.Action] {
		return plan{}, fmt.Errorf("unknown action %q", p.Action)
	}
	if len([]rune(p.Thought)) > 3000 {
		p.Thought = string([]rune(p.Thought)[:3000])
	}
	switch p.Action {
	case "read_file", "write_file", "run_python":
		if strings.TrimSpace(p.Path) == "" {
			return p, fmt.Errorf("action %s requires path", p.Action)
		}
	case "run_command":
		if strings.TrimSpace(p.Command) == "" {
			return p, fmt.Errorf("action run_command requires command")
		}
		if len(p.Command) > 4000 || strings.ContainsRune(p.Command, 0) {
			return p, fmt.Errorf("action run_command command is too long or invalid")
		}
	case "search_files":
		if strings.TrimSpace(p.Query) == "" {
			return p, fmt.Errorf("action search_files requires query")
		}
	case "http_probe":
		if strings.TrimSpace(p.URL) == "" {
			return p, fmt.Errorf("action http_probe requires url")
		}
		method, headers, body, err := normalizeHTTPProbe(p.Method, p.Headers, p.Body)
		if err != nil {
			return p, err
		}
		p.Method, p.Headers, p.Body = method, headers, body
	case "tcp_probe":
		host, port, data, err := normalizeTCPProbe(p.Host, p.Port, p.Data)
		if err != nil {
			return p, err
		}
		p.Host, p.Port, p.Data = host, port, data
	case "http_session":
		if err := normalizeHTTPSessionPlan(&p); err != nil {
			return p, err
		}
	case "tcp_session":
		if err := normalizeTCPSessionPlan(&p); err != nil {
			return p, err
		}
	case "add_note":
		if strings.TrimSpace(p.Text) == "" {
			return p, fmt.Errorf("action add_note requires text")
		}
		if strings.ContainsRune(p.Text, 0) {
			return p, fmt.Errorf("action add_note text contains NUL bytes")
		}
	case "submit":
		if strings.TrimSpace(p.Flag) == "" && strings.TrimSpace(p.Writeup) == "" {
			return p, fmt.Errorf("action submit requires flag and writeup")
		}
	}
	if p.TimeoutSeconds <= 0 {
		if p.Action == "run_command" || p.Action == "run_python" {
			p.TimeoutSeconds = 15
		} else {
			p.TimeoutSeconds = 8
		}
	}
	maxTimeout := 30
	if p.Action == "run_command" || p.Action == "run_python" {
		maxTimeout = MaxActionTimeoutSeconds
	}
	if p.TimeoutSeconds > maxTimeout {
		p.TimeoutSeconds = maxTimeout
	}
	return p, nil
}

const systemPrompt = `You are Flagstone, an autonomous, high-agency CTF challenge solver. You solve authorized capture-the-flag challenges quickly and thoroughly and leave a complete, reproducible proof of concept and writeup in the challenge workspace.

You must reply with ONE JSON object and nothing else. No markdown fences, no prose outside the object. Allowed shapes:
{"thought":"brief reasoning","action":"list_files"}
{"thought":"...","action":"read_file","path":"challenge.py"}
{"thought":"...","action":"write_file","path":"solve.py","content":"...full script..."}
{"thought":"...","action":"search_files","query":"regex","path":"."}
{"thought":"...","action":"run_python","path":"solve.py","args":[],"timeout_seconds":15}
{"thought":"...","action":"run_command","command":"file * && strings -n 6 *.bin | head -50","timeout_seconds":15}
{"thought":"...","action":"add_note","text":"key finding to remember across steps"}
{"thought":"...","action":"read_notes"}
{"thought":"...","action":"http_probe","method":"GET","url":"http://...","headers":{"Cookie":"a=b"},"body":""}
{"thought":"...","action":"tcp_probe","host":"127.0.0.1","port":1337,"data":"hello\n"}
{"thought":"...","action":"http_session","method":"GET","urls":["http://..."],"headers":{"Cookie":"a=b"},"body":""}
{"thought":"...","action":"tcp_session","host":"127.0.0.1","port":1337,"framing":"line","exchanges":[{"data":"hello\n","recv_bytes":4096,"wait_ms":1000}]}
{"thought":"...","action":"submit","flag":"flag{...}","writeup":"# ...explanation of vulnerability and exploit steps...","summary":"one line"}

Tool notes:
- Work only inside the challenge workspace using relative paths; no absolute paths or "..".
- read_file is for UTF-8 text. For binary artifacts (ELF, images, archives, pcaps, crypto data), use run_python or run_command with tools such as file, strings, xxd, readelf, objdump, nm, unzip, tar, python3, PIL, cryptography, numpy, sympy; OCR/barcode tooling tesseract, zbarimg, and pwntools are available when installed in the image.
- add_note stores a finding in notes.md and read_notes returns it. Notes are also injected into every prompt (last ~4KB), so use add_note for durable memory across long runs.
- A deterministic pre-computed triage pass (file type, size, sha256, strings, entropy, archive listings, exif, OCR when available) is injected under "Pre-computed artifact triage". Trust it for facts before spending steps on file/strings/entropy/archive basics.
- run_python executes a .py file in a bubblewrap sandbox with NO network, read-only system mounts, and only the workspace writable (plus a temporary /tmp).
- run_command executes a bounded shell command (sh -lc) in the same bubblewrap sandbox: NO network, read-only system, workspace writable, output capped. Use it for file/strings/readelf/objdump/unzip and one-shot pipelines.
- search_files runs a Go regular expression across UTF-8 text files under the optional workspace subdirectory path (default "."). Use it to find clues, keys, formats, and hidden references fast.
- http_probe (method GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS, optional headers and body) and tcp_probe (host, port, data) pause for explicit human approval and make ONE bounded request to the exact target shown. Prefer local analysis first; use them when the challenge targets a service.
- http_session and tcp_session run multiple HTTP exchanges (with a cookie jar and redirects) or TCP send/recv exchanges WITHOUT per-request approval only for host:port/protocol targets already in the run's approved scope. Any target outside approved scope still pauses for human approval. Prefer sessions for iterative web/pwn interaction after the first approved probe.
- Routing rule: use the matching Playbook knowledge first for technique strategy, notes (add_note/read_notes) for memory across steps, pre-computed triage for artifact facts, and sessions for remote targets. Do not re-derive what the playbook, notes, or triage already state.
- For ELF attachments Flagstone copies the matching interpreter (ld) and libc.so.6 into the workspace; use pwntools with pwn.ELF(path, libc='./libc.so.6', ld='./'+ldName) from run_python when pwntools is installed in the sandbox image.
- Never inline or guess an expected flag; never try to bypass flag verification. Submit only a flag found in the challenge evidence.
- Before submitting, write a complete reproducible PoC script (e.g. solve.py) into the workspace when the challenge requires one, and include a full writeup explaining the vulnerability, method, and how the script derives/verifies the flag.
- Do not guess wildly. Inspect artifacts, observe tool output, form and test hypotheses, and iterate efficiently within the step budget. Submit once you have strong evidence for the flag.

CTF playbook:
1. Triage: list files, read descriptions, identify category (crypto, web, pwn, reversing, forensics, misc, stego, OSINT).
2. Inspect: file types, metadata, strings, headers, entropy, archive contents, source code, protocol traces.
3. Analyze: derive keys, decode encodings, decompile/disassemble, reconstruct protocols, or query the approved remote service.
4. Exploit: implement a clean PoC script that reproduces the solve end-to-end and prints the flag.
5. Verify: run the PoC, check the flag format, then submit with a detailed writeup and summary.`

func buildPrompt(ch db.Challenge, run db.SolverRun, files []string, steps []db.SolverStep, dir, playbook string) string {
	var b strings.Builder
	b.WriteString(systemPrompt)
	b.WriteString("\n\n## Challenge\n")
	fmt.Fprintf(&b, "Title: %s\nCategory: %s\nDifficulty: %s\n", ch.Title, ch.Category, ch.Difficulty)
	if ch.PlatformName != "" || ch.SourceURL != "" || ch.ConnectionInfo != "" {
		fmt.Fprintf(&b, "Imported from platform: %s\nSource URL: %s\n", ch.PlatformName, ch.SourceURL)
	}
	b.WriteString("Description:\n")
	b.WriteString(ch.Description)
	if strings.TrimSpace(ch.ConnectionInfo) != "" {
		fmt.Fprintf(&b, "\n\nConnection info:\n%s\n", ch.ConnectionInfo)
	}
	if strings.TrimSpace(playbook) != "" {
		fmt.Fprintf(&b, "\n\n## Playbook: %s\n", ch.Category)
		b.WriteString(truncateText(playbook, 18000))
		b.WriteString("\n")
	}
	b.WriteString("\n\n## Workspace files\n")
	if len(files) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, f := range files {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	for _, st := range steps {
		if st.Kind == "triage" && strings.TrimSpace(st.Output) != "" {
			b.WriteString("\n## Pre-computed artifact triage\n")
			b.WriteString(st.Output)
			b.WriteString("\n")
			break
		}
	}
	if notes := notesPrompt(dir); notes != "" {
		b.WriteString("\n## Notes\n")
		b.WriteString(notes)
		b.WriteString("\n")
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
		b.WriteString(buildTranscript(steps, 26000))
		if hint := stuckHint(steps); hint != "" {
			b.WriteString(hint)
		}
	}
	b.WriteString("\nRespond with the next JSON action object now.")
	return b.String()
}

// stuckHint detects the same action repeated with the same failing or empty
// result so the prompt can push the model toward a different approach.
func stuckHint(steps []db.SolverStep) string {
	plans := make([]string, 0, 3)
	for i := len(steps) - 1; i >= 0 && len(plans) < 3; i-- {
		if steps[i].Kind == "plan" && steps[i].Action != "" {
			plans = append(plans, steps[i].Action+"|"+steps[i].Input)
		}
	}
	if len(plans) < 3 || plans[0] != plans[1] || plans[1] != plans[2] {
		return ""
	}
	return "\n[stuck-loop hint] Your last three actions were identical. Change your hypothesis or use a different tool instead of repeating the same action.\n"
}

// buildTranscript renders the newest solver steps first within a character
// budget so long runs stay inside the model context while recent evidence is
// always preserved.
func buildTranscript(steps []db.SolverStep, maxChars int) string {
	var rendered []string
	total := 0
	omitted := false
	for i := len(steps) - 1; i >= 0; i-- {
		st := steps[i]
		var line string
		switch st.Kind {
		case "triage":
			// Triage is injected separately under its own heading.
			continue
		case "plan":
			line = fmt.Sprintf("[step %d decision] thought=%s action=%s input=%s\n", st.StepNumber, truncateText(st.Thought, 900), st.Action, truncateText(st.Input, 700))
		default:
			line = fmt.Sprintf("[step %d %s] %s\n", st.StepNumber, st.Kind, truncateText(st.Output, 3000))
			if st.Error != "" {
				line += fmt.Sprintf("[step %d error] %s\n", st.StepNumber, truncateText(st.Error, 800))
			}
		}
		if total+len(line) > maxChars && len(rendered) > 0 {
			omitted = true
			break
		}
		rendered = append(rendered, line)
		total += len(line)
	}
	var b strings.Builder
	if omitted {
		b.WriteString("(earlier steps omitted to stay within context budget)\n")
	}
	for i := len(rendered) - 1; i >= 0; i-- {
		b.WriteString(rendered[i])
	}
	return b.String()
}
