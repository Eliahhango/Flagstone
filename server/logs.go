package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/logbuf"
)

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	limit := 500
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			writeErr(w, http.StatusBadRequest, "limit must be 1-1000")
			return
		}
		limit = n
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines":      logbuf.Default.List(limit),
		"latest_seq": logbuf.Default.LatestSeq(),
	})
}

func (s *Server) handleLogsHistory(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			writeErr(w, http.StatusBadRequest, "limit must be 1-500")
			return
		}
		limit = n
	}
	var before int64
	if raw := strings.TrimSpace(r.URL.Query().Get("before")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "invalid before cursor")
			return
		}
		before = n
	}
	items, more := logbuf.Default.History(before, limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "has_more": more})
}

func writeSSE(w http.ResponseWriter, line logbuf.Line) error {
	b, err := json.Marshal(line)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", b)
	return err
}

func (s *Server) handleLogsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	// SSE connections can outlive the server's default write timeout.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	since := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			since = n
		}
	}
	ch, cancel := logbuf.Default.Subscribe()
	defer cancel()
	// Replay ring lines newer than the cursor before streaming new lines.
	for _, line := range logbuf.Default.Since(since) {
		if err := writeSSE(w, line); err != nil {
			return
		}
	}
	flusher.Flush()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case line, open := <-ch:
			if !open {
				return
			}
			// Skip duplicate replay if a line arrived between Since() and Subscribe().
			if line.Seq <= since {
				continue
			}
			if err := writeSSE(w, line); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
