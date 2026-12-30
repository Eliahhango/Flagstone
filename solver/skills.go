package solver

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
)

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

// loadPlaybook reads skills/<category>.md from disk at prompt build time so
// playbook edits take effect on the next step without a restart.
func (s *Service) loadPlaybook(ch db.Challenge) string {
	if strings.TrimSpace(s.skillsDir) == "" {
		return ""
	}
	cat := routeSkillCategory(ch)
	path := filepath.Join(s.skillsDir, cat+".md")
	data, err := os.ReadFile(path)
	if err != nil {
		if cat != "misc" {
			if fallback, ferr := os.ReadFile(filepath.Join(s.skillsDir, "misc.md")); ferr == nil {
				return string(fallback)
			}
		}
		logbuf.Warnf("skills", "load playbook %s failed: %v", cat, err)
		return ""
	}
	return string(data)
}
