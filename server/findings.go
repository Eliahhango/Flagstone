package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
)

var (
	findingSeverities = map[string]bool{"critical": true, "high": true, "medium": true, "low": true, "info": true}
	findingStatuses   = map[string]bool{
		"draft": true, "in_review": true, "confirmed": true, "reported": true,
		"accepted": true, "resolved": true, "rejected": true,
	}
)

type findingCreateRequest struct {
	Title         string `json:"title"`
	ChallengeID   *int64 `json:"challenge_id"`
	RunID         *int64 `json:"run_id"`
	PlatformID    *int64 `json:"platform_id"`
	Category      string `json:"category"`
	Severity      string `json:"severity"`
	Status        string `json:"status"`
	Summary       string `json:"summary"`
	Vulnerability string `json:"vulnerability"`
	Impact        string `json:"impact"`
	Reproduction  string `json:"reproduction"`
	Remediation   string `json:"remediation"`
	Evidence      string `json:"evidence"`
	PocPath       string `json:"poc_path"`
	PocContent    string `json:"poc_content"`
	FlagCandidate string `json:"flag_candidate"`
	WriteupPath   string `json:"writeup_path"`
}

type findingUpdateRequest struct {
	Title         *string `json:"title"`
	Category      *string `json:"category"`
	Severity      *string `json:"severity"`
	Status        *string `json:"status"`
	Summary       *string `json:"summary"`
	Vulnerability *string `json:"vulnerability"`
	Impact        *string `json:"impact"`
	Reproduction  *string `json:"reproduction"`
	Remediation   *string `json:"remediation"`
	Evidence      *string `json:"evidence"`
	PocPath       *string `json:"poc_path"`
	PocContent    *string `json:"poc_content"`
	FlagCandidate *string `json:"flag_candidate"`
	WriteupPath   *string `json:"writeup_path"`
}

func normalizeFindingEnums(severity, status string) (string, string, error) {
	severity = strings.ToLower(strings.TrimSpace(severity))
	if severity == "" {
		severity = "medium"
	}
	if !findingSeverities[severity] {
		return "", "", fmt.Errorf("severity must be one of critical, high, medium, low, info")
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "draft"
	}
	if findingStatuses[status] {
		return severity, status, nil
	}
	// Accept common aliases from other report workflows without storing them.
	if status == "open" || status == "new" {
		return severity, "draft", nil
	}
	if status == "verified" || status == "ready" {
		return severity, "confirmed", nil
	}
	if status == "fixed" || status == "closed" {
		return severity, "resolved", nil
	}
	return "", "", fmt.Errorf("status must be one of draft, in_review, confirmed, reported, accepted, resolved, rejected")
}

func validateFinding(f *db.Finding) error {
	title, err := cleanRequired(f.Title, "title", 200)
	if err != nil {
		return err
	}
	f.Title = title
	category, err := cleanOptional(f.Category, "category", 80)
	if err != nil {
		return err
	}
	if category == "" {
		category = "misc"
	}
	f.Category = category
	severity, status, err := normalizeFindingEnums(f.Severity, f.Status)
	if err != nil {
		return err
	}
	f.Severity = severity
	f.Status = status
	fields := []struct {
		name  string
		value *string
		max   int
	}{
		{"summary", &f.Summary, 4000},
		{"vulnerability", &f.Vulnerability, 60000},
		{"impact", &f.Impact, 60000},
		{"reproduction", &f.Reproduction, 60000},
		{"remediation", &f.Remediation, 60000},
		{"evidence", &f.Evidence, 120000},
		{"poc_path", &f.PocPath, 200},
		{"poc_content", &f.PocContent, 300000},
		{"flag_candidate", &f.FlagCandidate, 400},
		{"writeup_path", &f.WriteupPath, 200},
	}
	for _, field := range fields {
		clean, cerr := cleanOptional(*field.value, field.name, field.max)
		if cerr != nil {
			return cerr
		}
		*field.value = clean
	}
	if strings.ContainsRune(f.PocPath, 0) || strings.Contains(f.PocPath, "..") {
		return fmt.Errorf("poc_path is invalid")
	}
	return nil
}

func (s *Server) validateFindingLinks(ctx context.Context, f db.Finding) error {
	if f.ChallengeID != nil {
		if _, err := s.store.GetChallenge(ctx, *f.ChallengeID); err != nil {
			return fmt.Errorf("challenge_id does not reference an existing challenge")
		}
	}
	if f.RunID != nil {
		if _, err := s.store.GetSolverRun(ctx, *f.RunID); err != nil {
			return fmt.Errorf("run_id does not reference an existing solver run")
		}
	}
	if f.PlatformID != nil {
		if _, err := s.store.GetPlatform(ctx, *f.PlatformID); err != nil {
			return fmt.Errorf("platform_id does not reference an existing platform")
		}
	}
	return nil
}

func (s *Server) handleListFindings(w http.ResponseWriter, r *http.Request) {
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	severity := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("severity")))
	if status != "" && !findingStatuses[status] {
		writeErr(w, http.StatusBadRequest, "invalid status filter")
		return
	}
	if severity != "" && !findingSeverities[severity] {
		writeErr(w, http.StatusBadRequest, "invalid severity filter")
		return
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
	list, err := s.store.ListFindings(r.Context(), status, severity, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list findings failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": list})
}

func (s *Server) handleCreateFinding(w http.ResponseWriter, r *http.Request) {
	var req findingCreateRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	f := db.Finding{
		Title: req.Title, ChallengeID: req.ChallengeID, RunID: req.RunID, PlatformID: req.PlatformID,
		Category: req.Category, Severity: req.Severity, Status: req.Status, Summary: req.Summary,
		Vulnerability: req.Vulnerability, Impact: req.Impact, Reproduction: req.Reproduction,
		Remediation: req.Remediation, Evidence: req.Evidence, PocPath: req.PocPath, PocContent: req.PocContent,
		FlagCandidate: req.FlagCandidate, WriteupPath: req.WriteupPath, AutoGenerated: false,
	}
	if err := validateFinding(&f); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.validateFindingLinks(r.Context(), f); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if f.RunID != nil {
		// One finding per solver run keeps automatic reports de-duplicated.
		if existing, err := s.store.GetFindingByRun(r.Context(), *f.RunID); err == nil {
			writeErr(w, http.StatusConflict, fmt.Sprintf("a finding (#%d) is already linked to run #%d", existing.ID, *f.RunID))
			return
		}
	}
	saved, err := s.store.CreateFinding(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "save finding failed")
		return
	}
	var challengeID *int64 = saved.ChallengeID
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "finding.create", challengeID, saved.Title, map[string]any{
		"finding_id": saved.ID, "severity": saved.Severity, "status": saved.Status, "category": saved.Category,
		"auto_generated": saved.AutoGenerated,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"finding": saved})
}

func (s *Server) handleGetFinding(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	f, err := s.store.GetFinding(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"finding": f})
}

func (s *Server) handleUpdateFinding(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	existing, err := s.store.GetFinding(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	var req findingUpdateRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	apply := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	apply(&existing.Title, req.Title)
	apply(&existing.Category, req.Category)
	apply(&existing.Severity, req.Severity)
	apply(&existing.Status, req.Status)
	apply(&existing.Summary, req.Summary)
	apply(&existing.Vulnerability, req.Vulnerability)
	apply(&existing.Impact, req.Impact)
	apply(&existing.Reproduction, req.Reproduction)
	apply(&existing.Remediation, req.Remediation)
	apply(&existing.Evidence, req.Evidence)
	apply(&existing.PocPath, req.PocPath)
	apply(&existing.PocContent, req.PocContent)
	apply(&existing.FlagCandidate, req.FlagCandidate)
	apply(&existing.WriteupPath, req.WriteupPath)
	if err := validateFinding(&existing); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.store.UpdateFinding(r.Context(), existing)
	if err != nil {
		mapError(w, err)
		return
	}
	var challengeID *int64 = saved.ChallengeID
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "finding.update", challengeID, saved.Title, map[string]any{
		"finding_id": saved.ID, "severity": saved.Severity, "status": saved.Status, "category": saved.Category,
	})
	writeJSON(w, http.StatusOK, map[string]any{"finding": saved})
}

func (s *Server) handleDeleteFinding(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	f, err := s.store.GetFinding(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	if err := s.store.DeleteFinding(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "finding.delete", f.ChallengeID, f.Title, map[string]any{
		"finding_id": f.ID, "severity": f.Severity, "status": f.Status,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
