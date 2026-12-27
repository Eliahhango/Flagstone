// Package logbuf provides a bounded in-memory system log ring with optional
// SSE fan-out and a line writer that mirrors standard log output.
package logbuf

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"
)

type Line struct {
	Seq   int64     `json:"seq"`
	TS    time.Time `json:"ts"`
	Level string    `json:"level"`
	Tag   string    `json:"tag"`
	Text  string    `json:"text"`
}

type Ring struct {
	mu    sync.Mutex
	max   int
	seq   int64
	lines []Line
	subs  map[chan Line]struct{}
}

func NewRing(max int) *Ring {
	if max <= 0 {
		max = 2000
	}
	return &Ring{max: max, subs: map[chan Line]struct{}{}}
}

var Default = NewRing(2000)

func (r *Ring) Emit(level, tag, text string) Line {
	if level != "warn" && level != "error" {
		level = "info"
	}
	if tag == "" {
		tag = "app"
	}
	text = strings.TrimRight(text, "\r\n")
	r.mu.Lock()
	r.seq++
	line := Line{Seq: r.seq, TS: time.Now(), Level: level, Tag: tag, Text: text}
	r.lines = append(r.lines, line)
	if len(r.lines) > r.max {
		r.lines = append([]Line(nil), r.lines[len(r.lines)-r.max:]...)
	}
	subs := make([]chan Line, 0, len(r.subs))
	for ch := range r.subs {
		subs = append(subs, ch)
	}
	r.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- line:
		default:
			// Slow consumer: drop this update rather than blocking logging.
		}
	}
	return line
}

// Logf writes a tagged log line through the standard logger (whose output is
// wired to NewWriter in main) so it is captured in the ring and stderr.
func Logf(level, tag, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Printf("[%s] [%s] %s", strings.ToUpper(level), tag, msg)
}

func Infof(tag, format string, args ...any)  { Logf("info", tag, format, args...) }
func Warnf(tag, format string, args ...any)  { Logf("warn", tag, format, args...) }
func Errorf(tag, format string, args ...any) { Logf("error", tag, format, args...) }

func (r *Ring) List(limit int) []Line {
	if limit <= 0 || limit > r.max {
		limit = 200
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	start := len(r.lines) - limit
	if start < 0 {
		start = 0
	}
	out := make([]Line, len(r.lines)-start)
	copy(out, r.lines[start:])
	return out
}

func (r *Ring) LatestSeq() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seq
}

func (r *Ring) Since(seq int64) []Line {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Line{}
	for _, l := range r.lines {
		if l.Seq > seq {
			out = append(out, l)
		}
	}
	return out
}

func (r *Ring) History(before int64, limit int) ([]Line, bool) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := len(r.lines)
	if before > 0 {
		idx = 0
		for i, l := range r.lines {
			if l.Seq >= before {
				idx = i
				break
			}
		}
	}
	start := idx - limit
	if start < 0 {
		start = 0
	}
	out := make([]Line, idx-start)
	copy(out, r.lines[start:idx])
	return out, start > 0
}

func (r *Ring) Subscribe() (<-chan Line, func()) {
	ch := make(chan Line, 256)
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	cancel := func() {
		r.mu.Lock()
		if _, ok := r.subs[ch]; ok {
			delete(r.subs, ch)
			close(ch)
		}
		r.mu.Unlock()
	}
	return ch, cancel
}

type Writer struct {
	base io.Writer
	ring *Ring
	mu   sync.Mutex
	buf  bytes.Buffer
}

// NewWriter returns an io.Writer that mirrors bytes to base and emits complete
// lines into the ring. It recognizes "[LEVEL] [tag] message" prefixes.
func NewWriter(base io.Writer, ring *Ring) *Writer {
	if ring == nil {
		ring = Default
	}
	return &Writer{base: base, ring: ring}
}

func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.base != nil {
		_, _ = w.base.Write(p)
	}
	_, _ = w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			// Put the partial line back.
			if line != "" {
				w.buf.WriteString(line)
			}
			break
		}
		w.emitLine(strings.TrimRight(line, "\r\n"))
	}
	return len(p), nil
}

func (w *Writer) emitLine(raw string) {
	// Strip the standard log timestamp prefix "2006/01/02 15:04:05 ".
	text := raw
	sc := bufio.NewScanner(strings.NewReader(text))
	if sc.Scan() {
		text = sc.Text()
	}
	if len(text) >= 20 && text[4] == '/' && text[7] == '/' && text[10] == ' ' && text[13] == ':' && text[16] == ':' {
		text = strings.TrimSpace(text[20:])
	}
	level := "info"
	tag := "app"
	lower := strings.ToLower(text)
	switch {
	case strings.HasPrefix(text, "[ERROR] "):
		level = "error"
		text = strings.TrimPrefix(text, "[ERROR] ")
	case strings.HasPrefix(text, "[WARN] "):
		level = "warn"
		text = strings.TrimPrefix(text, "[WARN] ")
	case strings.HasPrefix(text, "[INFO] "):
		text = strings.TrimPrefix(text, "[INFO] ")
	case strings.Contains(lower, "panic") || strings.Contains(lower, "fatal"):
		level = "error"
	}
	if strings.HasPrefix(text, "[") {
		if idx := strings.Index(text, "] "); idx > 1 && idx < 32 {
			tag = text[1:idx]
			text = text[idx+2:]
		}
	}
	w.ring.Emit(level, tag, text)
}
