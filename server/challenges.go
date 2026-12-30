package server

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/solver"
)

func (s *Server) handleListChallenges(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListChallenges(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list challenges failed")
		return
	}
	runs, _ := s.store.ListSolverRuns(r.Context(), 0, 500)
	writeJSON(w, http.StatusOK, map[string]any{"challenges": list, "runs": runs})
}

func (s *Server) handleCreateChallenge(w http.ResponseWriter, r *http.Request) {
	var in solver.ChallengeInput
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes*8, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ch, err := s.solver.CreateChallenge(r.Context(), authSubject, in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"challenge": ch})
}

func (s *Server) handleGetChallenge(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	ch, err := s.store.GetChallenge(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	files, _ := s.solver.ListChallengeFiles(r.Context(), id)
	runs, _ := s.store.ListSolverRuns(r.Context(), id, 100)
	writeJSON(w, http.StatusOK, map[string]any{"challenge": ch, "files": files, "runs": runs})
}

func (s *Server) handleUpdateChallenge(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	var in solver.ChallengeInput
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ch, err := s.solver.UpdateChallenge(r.Context(), authSubject, id, in)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge": ch})
}

func (s *Server) handleDeleteChallenge(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	if err := s.solver.DeleteChallenge(r.Context(), authSubject, id); err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListChallengeFiles(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	files, err := s.solver.ListChallengeFiles(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleAddChallengeFile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	var att solver.Attachment
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes*4, &att); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ch, err := s.solver.AddChallengeFile(r.Context(), authSubject, id, att)
	if err != nil {
		mapError(w, err)
		return
	}
	files, _ := s.solver.ListChallengeFiles(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"challenge": ch, "files": files})
}

func (s *Server) serveWorkspaceFile(w http.ResponseWriter, r *http.Request, data []byte, rel string) {
	ct := mime.TypeByExtension(filepath.Ext(rel))
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", `inline; filename="`+filepath.Base(rel)+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleGetChallengeFile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	data, err := s.solver.ReadChallengeFile(r.Context(), id, rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "file not found")
			return
		}
		mapError(w, err)
		return
	}
	s.serveWorkspaceFile(w, r, data, rel)
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	var req struct {
		MaxSteps     int    `json:"max_steps"`
		Instructions string `json:"instructions"`
	}
	if err := decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.solver.StartRun(r.Context(), authSubject, id, req.MaxSteps, req.Instructions)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	var challengeID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("challenge_id")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid challenge_id")
			return
		}
		challengeID = n
	}
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			writeErr(w, http.StatusBadRequest, "limit must be 1-500")
			return
		}
		limit = n
	}
	runs, err := s.store.ListSolverRuns(r.Context(), challengeID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list runs failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	run, err := s.store.GetSolverRun(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	steps, _ := s.store.ListSolverSteps(r.Context(), id)
	files, _ := s.solver.ListRunFiles(r.Context(), id)
	ch, _ := s.store.GetChallenge(r.Context(), run.ChallengeID)
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "steps": steps, "files": files, "challenge": ch})
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	run, err := s.solver.CancelRun(r.Context(), authSubject, id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

func (s *Server) handleResumeRun(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	run, err := s.solver.ResumeRun(r.Context(), authSubject, id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run})
}

func (s *Server) handleListRunFiles(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	files, err := s.solver.ListRunFiles(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleGetRunFile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	data, err := s.solver.ReadRunFile(r.Context(), id, rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "file not found")
			return
		}
		mapError(w, err)
		return
	}
	s.serveWorkspaceFile(w, r, data, rel)
}

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "pending" && status != "approved" && status != "rejected" && status != "cancelled" {
		writeErr(w, http.StatusBadRequest, "invalid status")
		return
	}
	list, err := s.store.ListRunApprovals(r.Context(), status, 200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list approvals failed")
		return
	}
	pending, _ := s.store.PendingApprovalCount(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"approvals": list, "pending_count": pending})
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	var req struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	approval, err := s.solver.DecideApproval(r.Context(), authSubject, id, req.Approve, req.Note)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": approval})
}

func (s *Server) handleAuditLog(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			writeErr(w, http.StatusBadRequest, "limit must be 1-500")
			return
		}
		limit = n
	}
	entries, err := s.store.ListAudit(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load audit log failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	challenges, err := s.store.ListChallenges(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load dashboard failed")
		return
	}
	runs, _ := s.store.ListSolverRuns(r.Context(), 0, 100)
	pending, _ := s.store.PendingApprovalCount(r.Context())
	usage, _ := s.store.ProviderUsageSummary(r.Context())
	audit, _ := s.store.ListAudit(r.Context(), 12)
	solved := 0
	for _, c := range challenges {
		if c.Status == "solved" {
			solved++
		}
	}
	active := 0
	for _, run := range runs {
		if run.Status == "queued" || run.Status == "running" || run.Status == "awaiting_approval" {
			active++
		}
		_ = run
	}
	logbuf.Infof("dashboard", "dashboard requested")
	writeJSON(w, http.StatusOK, map[string]any{
		"challenges": challenges, "runs": runs, "pending_approvals": pending, "usage": usage, "audit": audit,
		"stats": map[string]any{
			"challenges": len(challenges), "solved": solved, "runs": len(runs), "active_runs": active,
		},
		"provider": s.provider.Status(),
	})
}
