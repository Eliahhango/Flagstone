package solver

import (
	"errors"
	"regexp"
	"strings"
)

// commandPolicyPatterns block commands that can damage the host or escape the
// intended CTF sandbox boundary. The bubblewrap sandbox is the primary control;
// this policy adds a second, visible refusal for clearly destructive intent.
var commandPolicyPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"recursive delete of root", regexp.MustCompile(`(?i)\brm\s+(-[a-z]*[rf][a-z]*\s+)+/($|\s|\*|\.\.)`)},
	{"filesystem format", regexp.MustCompile(`(?i)\b(mkfs(\.[a-z0-9]+)?|wipefs|fdisk|parted|sfdisk)\b`)},
	{"raw disk write", regexp.MustCompile(`(?i)(of=|>\s*)/dev/(sd|hd|vd|nvme|mmcblk|disk)`)},
	{"host shutdown", regexp.MustCompile(`(?i)\b(shutdown|reboot|poweroff|halt|telinit\s+0)\b`)},
	{"fork bomb", regexp.MustCompile(`:\s*\(\s*\)\s*\{.*:\s*\|\s*:`)},
	{"kill init", regexp.MustCompile(`(?i)\bkill\s+(-[a-z]+\s+)*1\b`)},
	{"privilege escalation", regexp.MustCompile(`(?i)(^|[;&|]\s*)(sudo|doas|pkexec)\b`)},
	{"world-writable root", regexp.MustCompile(`(?i)\bchmod\s+(-[a-z]+\s+)*777\s+/($|\s)`)},
	{"host metadata access", regexp.MustCompile(`(?i)169\.254\.169\.254|metadata\.google\.internal|metadata\.azure\.com`)},
}

// checkCommandPolicy returns a visible error when a shell command matches a
// destructive pattern. It never executes the command in that case.
func checkCommandPolicy(command string) error {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return errors.New("command is required")
	}
	for _, pattern := range commandPolicyPatterns {
		if pattern.re.MatchString(cmd) {
			return errors.New("command blocked by safety policy: " + pattern.name)
		}
	}
	return nil
}

// checkSQLMapPolicy keeps sqlmap-style tooling away from destructive flags
// such as --os-shell/--os-pwn/--file-write. CTF PoCs should stay reversible.
func checkSQLMapPolicy(command string) error {
	lower := strings.ToLower(command)
	if !strings.Contains(lower, "sqlmap") {
		return nil
	}
	for _, flag := range []string{"--os-shell", "--os-pwn", "--os-cmd", "--os-smbrelay", "--file-write", "--file-dest", "--sql-shell", "--reg-add", "--reg-del"} {
		if strings.Contains(lower, flag) {
			return errors.New("command blocked by safety policy: destructive sqlmap flag " + flag)
		}
	}
	return nil
}
