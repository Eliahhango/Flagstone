package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/platform"
	"github.com/Eliahhango/Flagstone/provider"
	"github.com/Eliahhango/Flagstone/solver"
)

var campaignPollInterval = 200 * time.Millisecond

type campaignStartRequest struct {
	MaxSteps           int `json:"max_steps"`
	MaxAttempts        int `json:"max_attempts"`
	MaxTokens          int `json:"max_tokens"`
	MaxDurationMinutes int `json:"max_duration_minutes"`
}

func (s *Server) handleListCampaigns(w http.ResponseWriter, r *http.Request) {
	platformID, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	if _, err := s.store.GetPlatform(r.Context(), platformID); err != nil {
		mapError(w, err)
		return
	}
	list, err := s.store.ListPlatformCampaigns(r.Context(), platformID, 50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list campaigns failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": list})
}

func (s *Server) handleStartCampaign(w http.ResponseWriter, r *http.Request) {
	platformID, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	var req campaignStartRequest
	if err := decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 12
	}
	if maxSteps > s.solver.StepsLimit() {
		maxSteps = s.solver.StepsLimit()
	}
	if maxSteps < 1 {
		writeErr(w, http.StatusBadRequest, "max_steps must be at least 1")
		return
	}
	maxAttempts := req.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 2
	}
	if maxAttempts < 1 || maxAttempts > 5 {
		writeErr(w, http.StatusBadRequest, "max_attempts must be 1-5")
		return
	}
	if req.MaxTokens < 0 || req.MaxDurationMinutes < 0 {
		writeErr(w, http.StatusBadRequest, "max_tokens and max_duration_minutes must not be negative")
		return
	}
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = s.cfg.CampaignMaxTokens
	}
	if maxTokens > 100000000 {
		maxTokens = 100000000
	}
	maxDuration := req.MaxDurationMinutes
	if maxDuration == 0 {
		maxDuration = s.cfg.CampaignMaxDurationMinutes
	}
	if maxDuration > 43200 {
		maxDuration = 43200
	}
	if !s.provider.Configured() {
		writeErr(w, http.StatusServiceUnavailable, "LLM provider is not configured; add a model connection before starting a campaign")
		return
	}
	p, err := s.store.GetPlatform(r.Context(), platformID)
	if err != nil {
		mapError(w, err)
		return
	}
	if active, err := s.store.ActivePlatformCampaign(r.Context(), platformID); err == nil {
		writeErr(w, http.StatusConflict, fmt.Sprintf("campaign #%d is still %s for this platform", active.ID, active.Status))
		return
	} else if !errors.Is(err, db.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "check active campaign failed")
		return
	}
	campaign, err := s.store.CreatePlatformCampaign(r.Context(), db.PlatformCampaign{
		PlatformID: platformID, Status: "queued", MaxSteps: maxSteps, MaxAttempts: maxAttempts,
		MaxTokens: maxTokens, MaxDurationMinutes: maxDuration,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "create campaign failed")
		return
	}
	s.auditPlatform(r.Context(), "platform.campaign.start", p, map[string]any{
		"campaign_id": campaign.ID, "max_steps": maxSteps, "max_attempts": maxAttempts,
		"max_tokens": maxTokens, "max_duration_minutes": maxDuration,
	})
	s.launchCampaign(campaign.ID, p)
	writeJSON(w, http.StatusCreated, map[string]any{"campaign": campaign})
}

type campaignConflictError struct{ msg string }

func (e campaignConflictError) Error() string { return e.msg }

// prepareCampaignResume validates and queues a paused campaign, then launches
// its runner. It audits the resume action under the given action name.
func (s *Server) prepareCampaignResume(ctx context.Context, campaign db.PlatformCampaign, action string) (db.PlatformCampaign, db.Platform, error) {
	if campaign.Status != "paused" {
		return campaign, db.Platform{}, campaignConflictError{fmt.Sprintf("campaign #%d is %s; only paused campaigns can be resumed", campaign.ID, campaign.Status)}
	}
	if !s.provider.Configured() {
		return campaign, db.Platform{}, provider.ErrNotConfigured
	}
	if active, err := s.store.ActivePlatformCampaign(ctx, campaign.PlatformID); err == nil {
		return campaign, db.Platform{}, campaignConflictError{fmt.Sprintf("campaign #%d is still %s for this platform", active.ID, active.Status)}
	} else if !errors.Is(err, db.ErrNotFound) {
		return campaign, db.Platform{}, err
	}
	p, err := s.store.GetPlatform(ctx, campaign.PlatformID)
	if err != nil {
		return campaign, db.Platform{}, err
	}
	campaign.Status = "queued"
	campaign.Error = ""
	campaign.FinishedAt = nil
	campaign.Total, campaign.Solved, campaign.Failed, campaign.Skipped = 0, 0, 0, 0
	campaign.CurrentRemoteID, campaign.CurrentTitle = "", ""
	campaign.CurrentChallengeID, campaign.CurrentRunID = nil, nil
	if strings.TrimSpace(campaign.Summary) != "" {
		campaign.Summary = truncateRunes(campaign.Summary+"\n", 16000)
	}
	if err := s.store.UpdatePlatformCampaign(ctx, campaign); err != nil {
		return campaign, db.Platform{}, err
	}
	s.campaignMu.Lock()
	delete(s.campaignPauses, campaign.ID)
	s.campaignMu.Unlock()
	s.auditPlatform(ctx, action, p, map[string]any{
		"campaign_id": campaign.ID, "max_steps": campaign.MaxSteps, "max_attempts": campaign.MaxAttempts,
		"max_tokens": campaign.MaxTokens, "max_duration_minutes": campaign.MaxDurationMinutes,
	})
	s.notifier.Notify(ctx, "campaign.resumed", map[string]any{
		"campaign_id": campaign.ID, "platform_id": p.ID, "max_steps": campaign.MaxSteps, "max_attempts": campaign.MaxAttempts,
	})
	s.launchCampaign(campaign.ID, p)
	return campaign, p, nil
}

func (s *Server) handleResumeCampaign(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	campaign, err := s.store.GetPlatformCampaign(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	campaign, _, err = s.prepareCampaignResume(r.Context(), campaign, "platform.campaign.resume")
	if err != nil {
		var conflict campaignConflictError
		if errors.As(err, &conflict) {
			writeErr(w, http.StatusConflict, conflict.Error())
			return
		}
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"campaign": campaign})
}

func (s *Server) handlePauseCampaign(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	campaign, err := s.store.GetPlatformCampaign(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	switch campaign.Status {
	case "paused":
		writeJSON(w, http.StatusOK, map[string]any{"campaign": campaign})
		return
	case "completed", "failed", "cancelled":
		writeErr(w, http.StatusConflict, fmt.Sprintf("campaign #%d is %s and cannot be paused", campaign.ID, campaign.Status))
		return
	}
	s.campaignMu.Lock()
	if s.campaignPauses == nil {
		s.campaignPauses = map[int64]bool{}
	}
	s.campaignPauses[id] = true
	cancel := s.campaignCancels[id]
	s.campaignMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if campaign.CurrentRunID != nil {
		if _, perr := s.solver.PauseRun(r.Context(), authSubject, *campaign.CurrentRunID); perr != nil &&
			!errors.Is(perr, solver.ErrRunNotActive) && !errors.Is(perr, db.ErrNotFound) {
			logbuf.Warnf("campaign", "campaign #%d pause run #%d failed: %v", id, *campaign.CurrentRunID, perr)
		}
	}
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "platform.campaign.pause", nil,
		fmt.Sprintf("campaign:%d", id), map[string]any{"campaign_id": id, "platform_id": campaign.PlatformID})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, gerr := s.store.GetPlatformCampaign(r.Context(), id); gerr == nil {
			campaign = cur
			if cur.Status == "paused" || cur.Status == "cancelled" || cur.Status == "failed" || cur.Status == "completed" {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaign": campaign})
}

func (s *Server) handleGetCampaign(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	campaign, err := s.store.GetPlatformCampaign(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	resp := map[string]any{"campaign": campaign}
	if campaign.CurrentRunID != nil {
		if run, rerr := s.store.GetSolverRun(r.Context(), *campaign.CurrentRunID); rerr == nil {
			resp["current_run"] = run
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCancelCampaign(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	campaign, err := s.store.GetPlatformCampaign(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	switch campaign.Status {
	case "completed", "failed", "cancelled", "paused":
		writeJSON(w, http.StatusOK, map[string]any{"campaign": campaign})
		return
	}
	s.campaignMu.Lock()
	cancel := s.campaignCancels[id]
	s.campaignMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if campaign.CurrentRunID != nil {
		_, _ = s.solver.CancelRun(r.Context(), authSubject, *campaign.CurrentRunID)
	}
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "platform.campaign.cancel", nil,
		fmt.Sprintf("campaign:%d", id), map[string]any{"campaign_id": id, "platform_id": campaign.PlatformID})
	// Give the runner a brief chance to persist the cancelled state.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, gerr := s.store.GetPlatformCampaign(r.Context(), id); gerr == nil {
			campaign = cur
			if cur.Status == "cancelled" || cur.Status == "failed" || cur.Status == "completed" {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaign": campaign})
}

func (s *Server) launchCampaign(campaignID int64, p db.Platform) {
	ctx, cancel := context.WithCancel(context.Background())
	s.campaignMu.Lock()
	s.campaignCancels[campaignID] = cancel
	s.campaignMu.Unlock()
	go func() {
		defer func() {
			s.campaignMu.Lock()
			delete(s.campaignCancels, campaignID)
			delete(s.campaignPauses, campaignID)
			s.campaignMu.Unlock()
			cancel()
		}()
		defer func() {
			if rec := recover(); rec != nil {
				logbuf.Errorf("campaign", "campaign #%d panicked: %v", campaignID, rec)
				s.finishCampaign(campaignID, "failed", fmt.Sprintf("internal campaign error: %v", rec), "")
			}
		}()
		s.runCampaign(ctx, campaignID, p)
	}()
}

func (s *Server) saveCampaign(c db.PlatformCampaign) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.store.UpdatePlatformCampaign(ctx, c); err != nil {
		logbuf.Warnf("campaign", "save campaign #%d failed: %v", c.ID, err)
	}
}

// finishCampaign marks a campaign terminal and writes the final error/summary.
// Paused campaigns stay resumable and keep their current run link.
func (s *Server) finishCampaign(id int64, status, errText, header string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := s.store.GetPlatformCampaign(ctx, id)
	if err != nil {
		logbuf.Warnf("campaign", "load campaign #%d for finish failed: %v", id, err)
		return
	}
	now := time.Now()
	c.Status = status
	c.Error = truncateRunes(errText, 2000)
	if status == "paused" {
		c.FinishedAt = nil
	} else {
		c.CurrentRunID = nil
		c.FinishedAt = &now
	}
	if header != "" {
		if c.Summary != "" {
			c.Summary = header + "\n" + c.Summary
		} else {
			c.Summary = header
		}
	}
	c.Summary = truncateRunes(c.Summary, 16000)
	if err := s.store.UpdatePlatformCampaign(ctx, c); err != nil {
		logbuf.Warnf("campaign", "finish campaign #%d failed: %v", id, err)
	}
	_, _ = s.store.AppendAudit(ctx, authSubject, "platform.campaign."+status, nil, fmt.Sprintf("campaign:%d", id), map[string]any{
		"campaign_id": id, "platform_id": c.PlatformID, "total": c.Total, "solved": c.Solved,
		"failed": c.Failed, "skipped": c.Skipped, "error": truncateRunes(errText, 500),
	})
	logbuf.Infof("campaign", "campaign #%d %s: total=%d solved=%d failed=%d skipped=%d", id, status, c.Total, c.Solved, c.Failed, c.Skipped)
	s.notifier.Notify(ctx, "campaign."+status, map[string]any{
		"campaign_id": id, "platform_id": c.PlatformID, "status": status,
		"total": c.Total, "solved": c.Solved, "failed": c.Failed, "skipped": c.Skipped,
		"tokens": c.TotalTokens, "error": truncateRunes(errText, 500),
	})
}

// campaignLimitReason reports why a campaign must stop, or an empty string.
func (s *Server) campaignLimitReason(c *db.PlatformCampaign) string {
	if c.MaxTokens > 0 && c.TotalTokens >= c.MaxTokens {
		return fmt.Sprintf("campaign token budget exhausted (%d/%d)", c.TotalTokens, c.MaxTokens)
	}
	if c.MaxDurationMinutes > 0 && c.StartedAt != nil {
		deadline := c.StartedAt.Add(time.Duration(c.MaxDurationMinutes) * time.Minute)
		if !time.Now().Before(deadline) {
			return fmt.Sprintf("campaign time limit exceeded (%d minutes)", c.MaxDurationMinutes)
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len([]rune(s)) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

type campaignChallengeResult struct {
	kind   string // solved, failed, skipped
	reason string
}

func (s *Server) runCampaign(ctx context.Context, campaignID int64, p db.Platform) {
	startCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	campaign, err := s.store.GetPlatformCampaign(startCtx, campaignID)
	cancel()
	if err != nil {
		logbuf.Warnf("campaign", "load campaign #%d failed: %v", campaignID, err)
		return
	}
	now := time.Now()
	campaign.Status = "running"
	campaign.StartedAt = &now
	s.saveCampaign(campaign)

	remote, err := s.platforms.FetchChallenges(ctx, p)
	if err != nil {
		if ctx.Err() != nil {
			status := s.campaignInterruptedStatus(campaignID)
			header := s.campaignInterruptedHeader(campaignID)
			if status == "paused" {
				header = "Campaign paused before the platform challenge list was loaded."
			}
			s.finishCampaign(campaignID, status, s.campaignInterruptedError(campaignID), header)
			return
		}
		s.finishCampaign(campaignID, "failed", "load platform challenges failed: "+err.Error(), "")
		return
	}
	unsolved := make([]platform.Challenge, 0, len(remote))
	for _, ch := range remote {
		_, _ = s.store.UpsertPlatformChallenge(ctx, db.PlatformChallenge{
			PlatformID: p.ID, RemoteID: ch.RemoteID, Title: ch.Title, Category: ch.Category,
			Difficulty: ch.Difficulty, Description: ch.Description, Value: ch.Value,
			RemoteURL: ch.RemoteURL, ConnectionInfo: ch.ConnectionInfo, Files: ch.Files,
			Solved: ch.Solved, Raw: ch.Raw,
		})
		if !ch.Solved {
			unsolved = append(unsolved, ch)
		}
	}
	campaign.Total = len(unsolved)
	s.saveCampaign(campaign)
	if len(unsolved) == 0 {
		s.finishCampaign(campaignID, "completed", "", fmt.Sprintf("No unsolved challenges were listed by %s.", p.Name))
		return
	}

	for idx, rem := range unsolved {
		if ctx.Err() != nil {
			s.finishCampaign(campaignID, s.campaignInterruptedStatus(campaignID), s.campaignInterruptedError(campaignID), s.campaignInterruptedHeader(campaignID))
			return
		}
		if reason := s.campaignLimitReason(&campaign); reason != "" {
			s.finishCampaign(campaignID, "failed", reason, "Campaign stopped: "+reason+".")
			return
		}
		campaign.CurrentRemoteID = rem.RemoteID
		campaign.CurrentTitle = rem.Title
		campaign.CurrentChallengeID = nil
		campaign.CurrentRunID = nil
		if campaign.Status == "waiting_approval" {
			campaign.Status = "running"
		}
		s.saveCampaign(campaign)

		res := s.runCampaignChallenge(ctx, &campaign, p, rem)
		if ctx.Err() != nil {
			if campaign.CurrentRunID != nil && !s.isShuttingDown() && !s.campaignPauseRequested(campaignID) {
				_, _ = s.solver.CancelRun(context.Background(), authSubject, *campaign.CurrentRunID)
			}
			s.finishCampaign(campaignID, s.campaignInterruptedStatus(campaignID), s.campaignInterruptedError(campaignID), s.campaignInterruptedHeader(campaignID))
			return
		}
		label := rem.RemoteID
		if strings.TrimSpace(rem.Title) != "" {
			label = rem.Title
		}
		switch res.kind {
		case "solved":
			campaign.Solved++
		case "skipped":
			campaign.Skipped++
		default:
			campaign.Failed++
		}
		line := fmt.Sprintf("- %s [%s]: %s", label, res.kind, truncateRunes(res.reason, 400))
		if campaign.Summary != "" {
			campaign.Summary += "\n"
		}
		campaign.Summary = truncateRunes(campaign.Summary+line, 16000)
		s.saveCampaign(campaign)
		if reason := s.campaignLimitReason(&campaign); reason != "" && (idx < len(unsolved)-1 || res.kind != "solved") {
			s.finishCampaign(campaignID, "failed", reason, "Campaign stopped: "+reason+".")
			return
		}
	}
	header := fmt.Sprintf("Campaign completed: %d solved, %d failed, %d skipped of %d unsolved challenge(s).",
		campaign.Solved, campaign.Failed, campaign.Skipped, campaign.Total)
	s.finishCampaign(campaignID, "completed", "", header)
}

func (s *Server) ensureCampaignChallenge(ctx context.Context, p db.Platform, remote platform.Challenge) (db.Challenge, error) {
	if pc, err := s.store.GetPlatformChallenge(ctx, p.ID, remote.RemoteID); err == nil && pc.ImportedChallenge != nil {
		if ch, cerr := s.store.GetChallenge(ctx, *pc.ImportedChallenge); cerr == nil {
			return ch, nil
		}
	}
	out, err := s.importPlatformChallenge(ctx, p, remote.RemoteID, platformImportRequest{StartRun: false})
	if err != nil {
		return db.Challenge{}, err
	}
	ch, ok := out["challenge"].(db.Challenge)
	if !ok {
		return db.Challenge{}, errors.New("import did not return a challenge")
	}
	return ch, nil
}

func campaignInstructions(p db.Platform, remote platform.Challenge) string {
	title := strings.TrimSpace(remote.Title)
	if title == "" {
		title = remote.RemoteID
	}
	return truncateRunes(fmt.Sprintf(
		"Autonomous platform campaign for %s. Solve %q end-to-end, then call submit with the verified flag. "+
			"Use only the challenge workspace, the platform-provided artifacts, and any listed connection info. "+
			"The campaign submits the recovered flag back to the platform for verification.",
		p.Name, title), 1900)
}

// startOrAdoptCampaignRun returns an already-active run for the challenge, or
// starts a fresh bounded run.
func (s *Server) startOrAdoptCampaignRun(ctx context.Context, p db.Platform, remote platform.Challenge, ch db.Challenge, maxSteps int) (db.SolverRun, error) {
	runs, err := s.store.ListSolverRuns(ctx, ch.ID, 20)
	if err == nil {
		for _, r := range runs {
			switch r.Status {
			case "queued", "running", "awaiting_approval":
				return r, nil
			}
		}
	}
	return s.solver.StartRun(ctx, authSubject, ch.ID, maxSteps, campaignInstructions(p, remote))
}

func (s *Server) runCampaignChallenge(ctx context.Context, campaign *db.PlatformCampaign, p db.Platform, remote platform.Challenge) campaignChallengeResult {
	var lastErr string
	resumeRunID := int64(0)
	for attempt := 1; attempt <= campaign.MaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return campaignChallengeResult{kind: "failed", reason: "cancelled"}
		}
		ch, err := s.ensureCampaignChallenge(ctx, p, remote)
		if err != nil {
			// Import failures are not likely to improve with the same attempt
			// unless it was transient; surface the reason and stop.
			return campaignChallengeResult{kind: "skipped", reason: "import failed: " + err.Error()}
		}
		campaign.CurrentChallengeID = &ch.ID
		s.saveCampaign(*campaign)
		if resumeRunID == 0 {
			// A campaign paused by a restart must continue the paused run for
			// this challenge instead of starting from zero context.
			if runs, lerr := s.store.ListSolverRuns(ctx, ch.ID, 20); lerr == nil {
				for _, r := range runs {
					if r.Status == "paused" {
						resumeRunID = r.ID
						break
					}
				}
			}
		}
		var run db.SolverRun
		if resumeRunID != 0 {
			// Continue the same run so triage, notes, artifacts and the full
			// transcript remain in context for the next attempt.
			run, err = s.solver.ResumeRunWithDelta(ctx, authSubject, resumeRunID, campaign.MaxSteps)
			if err != nil {
				logbuf.Warnf("campaign", "campaign #%d resume run #%d failed: %v; starting a fresh run", campaign.ID, resumeRunID, err)
				run, err = s.startOrAdoptCampaignRun(ctx, p, remote, ch, campaign.MaxSteps)
			}
		} else {
			run, err = s.startOrAdoptCampaignRun(ctx, p, remote, ch, campaign.MaxSteps)
		}
		if err != nil {
			if errors.Is(err, db.ErrRunActive) {
				if runs, lerr := s.store.ListSolverRuns(ctx, ch.ID, 10); lerr == nil {
					for _, r := range runs {
						if r.Status == "queued" || r.Status == "running" || r.Status == "awaiting_approval" {
							run = r
							err = nil
							break
						}
					}
				}
			}
			if err != nil {
				return campaignChallengeResult{kind: "failed", reason: "could not start solver: " + err.Error()}
			}
		}
		runID := run.ID
		campaign.CurrentRunID = &runID
		s.saveCampaign(*campaign)
		trackedTokens := run.TotalTokens
		var nextResumeRunID int64

		// Wait for the run to reach a terminal state. Waiting for human
		// approval is visible on the campaign instead of being skipped.
		for {
			if ctx.Err() != nil {
				if !s.isShuttingDown() && !s.campaignPauseRequested(campaign.ID) {
					_, _ = s.solver.CancelRun(context.Background(), authSubject, runID)
				}
				return campaignChallengeResult{kind: "failed", reason: "cancelled"}
			}
			cur, gerr := s.store.GetSolverRun(ctx, runID)
			if gerr != nil {
				return campaignChallengeResult{kind: "failed", reason: "load solver run failed: " + gerr.Error()}
			}
			switch cur.Status {
			case "queued", "running":
				if campaign.Status == "waiting_approval" {
					campaign.Status = "running"
					s.saveCampaign(*campaign)
				}
			case "awaiting_approval":
				if campaign.Status != "waiting_approval" {
					campaign.Status = "waiting_approval"
					s.saveCampaign(*campaign)
				}
			}
			if cur.TotalTokens > trackedTokens {
				campaign.TotalTokens += cur.TotalTokens - trackedTokens
				trackedTokens = cur.TotalTokens
				s.saveCampaign(*campaign)
			}
			if !campaignTerminalRunStatus(cur.Status) && !s.isShuttingDown() && !s.campaignPauseRequested(campaign.ID) {
				if reason := s.campaignLimitReason(campaign); reason != "" {
					_, _ = s.solver.CancelRun(context.Background(), authSubject, runID)
					return campaignChallengeResult{kind: "failed", reason: reason}
				}
			}
			if campaignTerminalRunStatus(cur.Status) {
				if cur.Status == "solved" && cur.FlagVerified {
					if verr := s.verifyCampaignFlag(ctx, p, remote, cur); verr != nil {
						lastErr = verr.Error()
					} else {
						return campaignChallengeResult{kind: "solved", reason: fmt.Sprintf("run #%d verified flag %s", cur.ID, cur.FlagCandidate)}
					}
				} else if cur.Status == "needs_verification" {
					return campaignChallengeResult{kind: "failed", reason: fmt.Sprintf("run #%d produced an unverified candidate flag", cur.ID)}
				} else {
					reason := cur.Status
					if cur.Error != "" {
						reason += ": " + cur.Error
					}
					lastErr = fmt.Sprintf("run #%d %s", cur.ID, reason)
					if attempt < campaign.MaxAttempts && ctx.Err() == nil && (cur.Status == "exhausted" || cur.Status == "failed" || cur.Status == "paused") {
						nextResumeRunID = cur.ID
					}
				}
				break
			}
			select {
			case <-ctx.Done():
				if !s.isShuttingDown() && !s.campaignPauseRequested(campaign.ID) {
					_, _ = s.solver.CancelRun(context.Background(), authSubject, runID)
				}
				return campaignChallengeResult{kind: "failed", reason: "cancelled"}
			case <-time.After(campaignPollInterval):
			}
		}
		if campaign.Status == "waiting_approval" {
			campaign.Status = "running"
			s.saveCampaign(*campaign)
		}
		if nextResumeRunID != 0 {
			resumeRunID = nextResumeRunID
			continue
		}
	}
	if lastErr == "" {
		lastErr = "attempts exhausted without a verified flag"
	}
	return campaignChallengeResult{kind: "failed", reason: fmt.Sprintf("attempts exhausted (%d): %s", campaign.MaxAttempts, lastErr)}
}

func campaignTerminalRunStatus(status string) bool {
	switch status {
	case "solved", "needs_verification", "failed", "exhausted", "cancelled":
		return true
	}
	return false
}

// verifyCampaignFlag confirms the recovered flag is accepted by the remote
// platform. Runs imported through the normal submit path already verified
// remotely, so this is a no-op then; it also handles challenges that had a
// stored local expected flag.
func (s *Server) verifyCampaignFlag(ctx context.Context, p db.Platform, remote platform.Challenge, run db.SolverRun) error {
	pc, err := s.store.GetPlatformChallenge(ctx, p.ID, remote.RemoteID)
	if err == nil && pc.Solved {
		return nil
	}
	if strings.TrimSpace(run.FlagCandidate) == "" {
		return errors.New("solved run has no flag candidate")
	}
	ok, err := s.platforms.AttemptFlag(ctx, p.ID, remote.RemoteID, run.FlagCandidate)
	if err != nil {
		return fmt.Errorf("remote flag submission failed: %w", err)
	}
	if !ok {
		return errors.New("remote platform rejected the locally verified flag")
	}
	return nil
}
