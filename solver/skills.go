package solver

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/security"
)

const (
	playbookIndexMaxChars = 4000
	playbookFileMaxBytes  = 2 << 20
)

var skillCategoryRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// routeSkillCategory maps a challenge category and attachment signature to one
// of the flat playbooks under skills/<category>.md.
func routeSkillCategory(ch db.Challenge) string {
	raw := strings.ToLower(strings.TrimSpace(ch.Category))
	title := strings.ToLower(ch.Category + " " + ch.Title + " " + ch.Description)
	cat := ""
	switch raw {
	case "web", "web exploitation", "web-exploitation", "http":
		cat = "web"
	case "pwn", "pwnable", "binary", "binary exploitation", "binexp", "heap":
		cat = "pwn"
	case "rev", "reversing", "reverse", "reverse engineering", "reverse-engineering":
		cat = "rev"
	case "crypto", "cryptography", "cryptanalysis":
		cat = "crypto"
	case "forensics", "forensic", "stego", "steganography", "image", "network":
		cat = "forensics"
	case "ai-ml", "ai", "ml", "machine learning", "ai/ml":
		cat = "ai-ml"
	case "malware", "malware analysis", "malware-analysis":
		cat = "malware"
	case "dfir", "incident response", "disk", "memory":
		cat = "dfir"
	case "privesc", "privilege escalation", "linux-privesc", "windows-privesc":
		cat = "privesc"
	case "ad", "active directory", "active-directory", "kerberos":
		cat = "ad"
	case "osint", "open source intelligence":
		cat = "osint"
	case "jail", "jail/sandbox", "sandbox", "escape", "pyjail", "shellcode":
		cat = "jail-sandbox"
	case "misc", "miscellaneous", "misc.":
		cat = "misc"
	}

	// Attachment signatures refine an unlabeled or generic challenge.
	exts := map[string]bool{}
	for _, f := range ch.Files {
		exts[strings.ToLower(filepath.Ext(f))] = true
	}
	if cat == "" || cat == "misc" {
		switch {
		case exts[".pcap"] || exts[".pcapng"] || exts[".dd"] || exts[".raw"] || exts[".mem"] || exts[".img"]:
			cat = "forensics"
		case exts[".apk"] || exts[".dex"] || exts[".wasm"]:
			cat = "rev"
		case exts[".pyc"] || exts[".elf"] || exts[".so"]:
			cat = "rev"
		case exts[".tif"] || exts[".tiff"] || exts[".dll"] || exts[".exe"]:
			cat = "malware"
		case exts[".pem"] || exts[".pub"] || exts[".key"] || exts[".enc"] || exts[".gpg"]:
			cat = "crypto"
		}
	}
	if cat == "" {
		switch {
		case strings.Contains(title, "active directory") || strings.Contains(title, "kerberoast") || strings.Contains(title, "ntlm"):
			cat = "ad"
		case strings.Contains(title, "privilege escalation") || strings.Contains(title, "privesc") || strings.Contains(title, "setuid"):
			cat = "privesc"
		case strings.Contains(title, "pyjail") || strings.Contains(title, "jail") || strings.Contains(title, "sandbox escape"):
			cat = "jail-sandbox"
		case strings.Contains(title, "malware") || strings.Contains(title, "ransomware") || strings.Contains(title, "beacon"):
			cat = "malware"
		case strings.Contains(title, "osint") || strings.Contains(title, "geolocation"):
			cat = "osint"
		case strings.Contains(title, "incident") || strings.Contains(title, "dfir") || strings.Contains(title, "memory dump"):
			cat = "dfir"
		case strings.Contains(title, "llm") || strings.Contains(title, "prompt injection") || strings.Contains(title, "neural") || strings.Contains(title, "machine learning"):
			cat = "ai-ml"
		case strings.Contains(title, "reversing") || strings.Contains(title, "decompile") || strings.Contains(title, "disassemble"):
			cat = "rev"
		case strings.Contains(title, "http") || strings.Contains(title, "sql injection") || strings.Contains(title, "xss") || strings.Contains(title, "web"):
			cat = "web"
		case strings.Contains(title, "pwn") || strings.Contains(title, "rop") || strings.Contains(title, "buffer overflow"):
			cat = "pwn"
		case strings.Contains(title, "crypto") || strings.Contains(title, "cipher") || strings.Contains(title, "rsa") || strings.Contains(title, "aes"):
			cat = "crypto"
		default:
			cat = "misc"
		}
	}
	return cat
}

// readSkillFile reads skills/<category>.md with a fallback to misc.md. The
// category is checked against a strict charset and basename to block traversal.
func (s *Service) readSkillFile(category string) (string, string, error) {
	dir := strings.TrimSpace(s.skillsDir)
	if dir == "" {
		return "", "", errors.New("skills directory is not configured")
	}
	if !skillCategoryRe.MatchString(category) || filepath.Base(category) != category {
		return "", "", errors.New("playbook category must match ^[a-z0-9-]{1,40}$")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	dir = absDir
	read := func(cat string) ([]byte, error) {
		return security.ReadFileWithin(dir, cat+".md", playbookFileMaxBytes)
	}
	data, err := read(category)
	if err == nil {
		return string(data), category, nil
	}
	if category != "misc" {
		if fallback, ferr := read("misc"); ferr == nil {
			logbuf.Warnf("skills", "playbook %s missing (%v); falling back to misc.md", category, err)
			return string(fallback), "misc", nil
		}
	}
	return "", "", fmt.Errorf("load playbook %s: %w", category, err)
}

// buildPlaybookIndex makes a compact table of contents: first lines after each
// "## Source:" heading plus all ## / ### technique headings.
func buildPlaybookIndex(content string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = playbookIndexMaxChars
	}
	const sourcePreviewLines = 6
	var b strings.Builder
	b.WriteString("# Playbook index\n")
	inSource := false
	previewLeft := 0
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## Source:") {
			inSource = true
			previewLeft = sourcePreviewLines
			b.WriteByte('\n')
			b.WriteString(truncateText(line, 200))
			b.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ") {
			inSource = false
			previewLeft = 0
			b.WriteString(truncateText(line, 180))
			b.WriteByte('\n')
			continue
		}
		if inSource && previewLeft > 0 {
			previewLeft--
			b.WriteString("  ")
			b.WriteString(truncateText(line, 220))
			b.WriteByte('\n')
		}
	}
	out := b.String()
	if len(out) > maxChars {
		const suffix = "\n...[index truncated]"
		cut := maxChars - len(suffix)
		if cut < 0 {
			cut = maxChars
		}
		out = out[:cut] + suffix
	}
	return out
}

// loadPlaybookIndex returns only the compact index injected into prompts.
func (s *Service) loadPlaybookIndex(ch db.Challenge) string {
	content, _, err := s.readSkillFile(routeSkillCategory(ch))
	if err != nil {
		logbuf.Warnf("skills", "load playbook index failed: %v", err)
		return ""
	}
	return buildPlaybookIndex(content, playbookIndexMaxChars)
}

// loadPlaybook reads the full playbook text (kept for diagnostics/tests).
func (s *Service) loadPlaybook(ch db.Challenge) string {
	content, _, err := s.readSkillFile(routeSkillCategory(ch))
	if err != nil {
		logbuf.Warnf("skills", "load playbook failed: %v", err)
		return ""
	}
	return content
}

// readPlaybookPage returns a byte range of skills/<category>.md (misc fallback).
func (s *Service) readPlaybookPage(category string, offset, limit int) (string, error) {
	category = strings.TrimSpace(category)
	content, used, err := s.readSkillFile(category)
	if err != nil {
		return "", err
	}
	total := len(content)
	if offset < 0 {
		return "", errors.New("offset must be >= 0")
	}
	if limit <= 0 {
		limit = 20000
	}
	if limit > MaxOutputBytes {
		limit = MaxOutputBytes
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := content[offset:end]
	var b strings.Builder
	if used != category {
		fmt.Fprintf(&b, "playbook %s (fallback to %s.md): total %d bytes, offset %d, returned %d bytes\n", category, used, total, offset, len(page))
	} else {
		fmt.Fprintf(&b, "playbook %s: total %d bytes, offset %d, returned %d bytes\n", category, total, offset, len(page))
	}
	b.WriteString(page)
	if end < total {
		fmt.Fprintf(&b, "\n[next offset %d]", end)
	}
	return b.String(), nil
}
