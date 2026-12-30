package solver

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Eliahhango/Flagstone/security"
)

const (
	notesRelPath        = "notes.md"
	notesPromptBytes    = 4 << 10
	notesMaxBytes       = 256 << 10
	maxTriageNoteRunes  = 4000
	maxTriageOutput     = 16 << 10
	maxTriageFiles      = 40
	maxTriageFileBytes  = 4 << 20
	maxOCRImageBytes    = 8 << 20
	maxTriageStrings    = 24
	maxTriageStringLen  = 200
	triageCommandTimout = 6 * time.Second
)

// notesPrompt extracts the condensed trailing notes section for prompts.
func notesPrompt(dir string) string {
	return notesPromptLimit(dir, notesPromptBytes)
}

// notesPromptLimit is notesPrompt with a caller-supplied byte budget used by
// prompt compaction. A non-positive limit disables the notes section.
func notesPromptLimit(dir string, limit int) string {
	if limit <= 0 {
		return ""
	}
	data, err := security.ReadFileWithin(dir, notesRelPath, notesMaxBytes)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return ""
	}
	if len(data) > limit {
		data = data[len(data)-limit:]
		// Avoid starting in the middle of a UTF-8 rune.
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
		}
	}
	return strings.TrimSpace(string(data))
}

// addWorkspaceNote appends a note to notes.md through the confined text write
// path. Older content is trimmed if the file would exceed notesMaxBytes.
func addWorkspaceNote(dir, text string, step int) (string, int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", 0, errors.New("add_note requires non-empty text")
	}
	if len([]rune(text)) > maxTriageNoteRunes {
		text = string([]rune(text)[:maxTriageNoteRunes])
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return "", 0, errors.New("note must be UTF-8 text without NUL bytes")
	}
	existing := ""
	if data, err := security.ReadFileWithin(dir, notesRelPath, notesMaxBytes); err == nil {
		existing = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", 0, err
	}
	entry := fmt.Sprintf("- [step %d] %s\n", step, strings.ReplaceAll(text, "\n", "\n  "))
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	combined := existing + entry
	if len(combined) > notesMaxBytes {
		combined = combined[len(combined)-notesMaxBytes:]
		for len(combined) > 0 && !utf8.RuneStart(combined[0]) {
			combined = combined[1:]
		}
	}
	n, err := writeTextFile(dir, notesRelPath, []byte(combined))
	if err != nil {
		return "", 0, err
	}
	return entry, int(n), nil
}

func readWorkspaceNotes(dir string) (string, error) {
	data, err := security.ReadFileWithin(dir, notesRelPath, MaxFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// runTriage performs a deterministic, bounded inspection of workspace files so
// the model does not spend steps on file/strings/entropy/archive basics.
func runTriage(ctx context.Context, dir string) (string, []string, error) {
	files, err := listWorkspaceFiles(dir)
	if err != nil {
		return "", nil, err
	}
	if len(files) == 0 {
		return "(no workspace files to triage)", files, nil
	}
	notes := []string{}
	scanned := 0
	for _, rel := range files {
		if rel == notesRelPath || rel == "writeup.md" || rel == "solve.py" {
			continue
		}
		if len(notes) >= maxTriageFiles {
			notes = append(notes, fmt.Sprintf("... triage truncated at %d files", maxTriageFiles))
			break
		}
		entry := triageFile(ctx, dir, rel)
		if entry == "" {
			continue
		}
		scanned++
		notes = append(notes, entry)
	}
	if len(notes) == 0 {
		return "(no triageable workspace files)", files, nil
	}
	out := strings.Join(notes, "\n")
	if len(out) > maxTriageOutput {
		out = out[:maxTriageOutput] + "\n...[triage truncated]"
	}
	_ = scanned
	return out, files, nil
}

func triageFile(ctx context.Context, dir, rel string) string {
	abs, err := security.SafeJoin(dir, rel)
	if err != nil {
		return ""
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n", rel)
	fmt.Fprintf(&b, "size: %d bytes\n", info.Size())

	// sha256 over the file (attachments are capped by upload limits).
	f, err := os.Open(abs)
	if err == nil {
		h := sha256.New()
		_, cerr := io.Copy(h, io.LimitReader(f, MaxAttachmentSz))
		_ = f.Close()
		if cerr == nil && info.Size() <= MaxAttachmentSz {
			fmt.Fprintf(&b, "sha256: %s\n", hex.EncodeToString(h.Sum(nil)))
		}
	}

	kind := fileKind(ctx, abs, rel)
	if kind != "" {
		fmt.Fprintf(&b, "type: %s\n", kind)
	}

	// Read a bounded head for magic/entropy/strings/OCR.
	head, tail := readHeadTail(abs, 256<<10)
	if len(head) > 0 {
		if ent, ok := entropyEstimate(head); ok {
			fmt.Fprintf(&b, "entropy(first %d bytes): %.3f bits/byte\n", len(head), ent)
		}
	}
	isBinary := bytes.IndexByte(head, 0) >= 0
	if !isBinary && utf8.Valid(head) && info.Size() <= MaxFileBytes {
		// Small text files are already readable; just note line count.
		lines := bytes.Count(head, []byte("\n")) + 1
		fmt.Fprintf(&b, "text preview: %d line(s); first line: %s\n", lines, truncateText(firstNonEmptyLine(head), 160))
	} else {
		first := extractStrings(head, maxTriageStrings)
		last := extractStrings(tail, 10)
		if len(first) > 0 {
			fmt.Fprintf(&b, "strings(first):\n%s\n", strings.Join(first, "\n"))
		}
		if len(last) > 0 && stringSliceDiff(last, first) {
			fmt.Fprintf(&b, "strings(last):\n%s\n", strings.Join(last, "\n"))
		}
	}

	// Archive listings (zip via archive/zip, tar/gzip via Go or CLI fallback).
	if listing := listArchive(abs, rel, kind); listing != "" {
		b.WriteString(listing)
	}

	// EXIF metadata when exiftool is available.
	if isImagePath(rel) || strings.Contains(strings.ToLower(kind), "image") {
		if out := runHostTool(ctx, dir, 4*time.Second, "exiftool", "-s", "-S", "-ImageSize", "-MIMEType", "-DateTimeOriginal", "-GPSPosition", "--", rel); out != "" {
			fmt.Fprintf(&b, "exif:\n%s\n", truncateText(out, 1200))
		}
		// Auto-OCR fallback for image attachments when tesseract is present.
		if info.Size() <= maxOCRImageBytes {
			if out := runHostTool(ctx, dir, 20*time.Second, "tesseract", rel, "stdout", "--psm", "6"); out != "" {
				fmt.Fprintf(&b, "ocr (tesseract):\n%s\n", truncateText(out, 2000))
			} else if _, lerr := exec.LookPath("tesseract"); lerr != nil {
				b.WriteString("ocr: unavailable (tesseract not installed in host toolbox)\n")
			}
			if out := runHostTool(ctx, dir, 8*time.Second, "zbarimg", "--quiet", rel); out != "" {
				fmt.Fprintf(&b, "barcodes (zbarimg):\n%s\n", truncateText(out, 1000))
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func firstNonEmptyLine(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func stringSliceDiff(a, b []string) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if a[i] != b[i] {
			return true
		}
	}
	return false
}

func readHeadTail(abs string, n int64) ([]byte, []byte) {
	f, err := os.Open(abs)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil
	}
	head := make([]byte, minInt64(n, info.Size()))
	_, _ = io.ReadFull(f, head)
	if info.Size() <= n {
		return head, head
	}
	tail := make([]byte, minInt64(n, info.Size()))
	_, _ = f.ReadAt(tail, info.Size()-int64(len(tail)))
	return head, tail
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func fileKind(ctx context.Context, abs, rel string) string {
	if out := runHostTool(ctx, filepath.Dir(abs), triageCommandTimout, "file", "-b", "--", rel); out != "" {
		return truncateText(out, 300)
	}
	// Fallback based on extension and magic.
	f, err := os.Open(abs)
	if err != nil {
		return ""
	}
	buf := make([]byte, 16)
	n, _ := f.Read(buf)
	_ = f.Close()
	buf = buf[:n]
	switch {
	case bytes.HasPrefix(buf, []byte("\x7fELF")):
		return "ELF executable/library"
	case bytes.HasPrefix(buf, []byte("PK\x03\x04")):
		return "Zip archive (magic)"
	case bytes.HasPrefix(buf, []byte("%PDF-")):
		return "PDF document"
	case bytes.HasPrefix(buf, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG image"
	case bytes.HasPrefix(buf, []byte("\xff\xd8\xff")):
		return "JPEG image"
	case bytes.HasPrefix(buf, []byte("GIF8")):
		return "GIF image"
	case bytes.HasPrefix(buf, []byte("ustar")):
		return "tar archive"
	}
	return "data (" + filepath.Ext(rel) + ")"
}

func runHostTool(ctx context.Context, dir string, timeout time.Duration, name string, args ...string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, args...)
	cmd.Dir = dir
	out := &limitedBuffer{max: 64 << 10}
	cmd.Stdout = out
	cmd.Stderr = nil
	_ = cmd.Run()
	return strings.TrimSpace(out.String())
}

func entropyEstimate(data []byte) (float64, bool) {
	if len(data) == 0 {
		return 0, false
	}
	var counts [256]int
	for _, b := range data {
		counts[b]++
	}
	total := float64(len(data))
	ent := 0.0
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / total
		ent -= p * math.Log2(p)
	}
	return ent, true
}

func extractStrings(data []byte, max int) []string {
	out := []string{}
	var cur []rune
	flush := func() {
		if len(cur) >= 6 && len(out) < max {
			s := string(cur)
			if len(s) > maxTriageStringLen {
				s = s[:maxTriageStringLen] + "…"
			}
			out = append(out, s)
		}
		cur = cur[:0]
	}
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		data = data[size:]
		if r == utf8.RuneError && size == 1 {
			flush()
			continue
		}
		if unicode.IsPrint(r) || r == '\t' {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func isImagePath(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".tif", ".tiff":
		return true
	}
	return false
}

func listArchive(abs, rel, kind string) string {
	lower := strings.ToLower(rel)
	lowerKind := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(lower, ".zip") || strings.Contains(lowerKind, "zip archive"):
		zr, err := zip.OpenReader(abs)
		if err == nil {
			defer zr.Close()
			var b strings.Builder
			fmt.Fprintf(&b, "archive entries (%d):\n", len(zr.File))
			for i, f := range zr.File {
				if i >= 80 {
					b.WriteString("... (more entries)\n")
					break
				}
				fmt.Fprintf(&b, "- %s (%d bytes)\n", f.Name, f.UncompressedSize64)
			}
			return b.String()
		}
		if out := runHostTool(context.Background(), filepath.Dir(abs), triageCommandTimout, "unzip", "-l", "--", rel); out != "" {
			return "archive listing (unzip):\n" + truncateText(out, 3000) + "\n"
		}
	case strings.HasSuffix(lower, ".tar") || strings.Contains(lowerKind, "tar archive"):
		if f, err := os.Open(abs); err == nil {
			defer f.Close()
			tr := tar.NewReader(f)
			var b strings.Builder
			count := 0
			b.WriteString("archive entries:\n")
			for {
				hdr, err := tr.Next()
				if err != nil {
					break
				}
				if count >= 80 {
					b.WriteString("... (more entries)\n")
					break
				}
				fmt.Fprintf(&b, "- %s (%d bytes)\n", hdr.Name, hdr.Size)
				count++
			}
			if count > 0 {
				return b.String()
			}
		}
	case strings.HasSuffix(lower, ".gz") || strings.Contains(lowerKind, "gzip"):
		if f, err := os.Open(abs); err == nil {
			defer f.Close()
			if gz, gerr := gzip.NewReader(f); gerr == nil {
				defer gz.Close()
				return fmt.Sprintf("gzip stream: name=%q comment=%q modtime=%s\n", gz.Name, gz.Comment, gz.ModTime.Format(time.RFC3339))
			}
		}
	}
	return ""
}
