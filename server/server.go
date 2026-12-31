package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Eliahhango/Flagstone/config"
	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/notify"
	"github.com/Eliahhango/Flagstone/platform"
	"github.com/Eliahhango/Flagstone/provider"
	"github.com/Eliahhango/Flagstone/solver"
	"github.com/Eliahhango/Flagstone/webui"
)

type simpleError string

func (e simpleError) Error() string { return string(e) }
func errString(s string) error      { return simpleError(s) }

type Server struct {
	cfg         config.Config
	store       *db.DB
	solver      *solver.Service
	provider    *provider.Manager
	platforms   *platform.Service
	platformKey []byte
	jwtKey      []byte
	handler     http.Handler
	loginLimit  *rateLimiter

	campaignMu      sync.Mutex
	campaignCancels map[int64]context.CancelFunc
	campaignPauses  map[int64]bool
	shuttingDown    bool

	notifier        *notify.Notifier
	approvalTimeout time.Duration
	sweepCancel     context.CancelFunc
}

var approvalSweepInterval = 30 * time.Second

func New(cfg config.Config, store *db.DB) (*Server, error) {
	key, err := loadOrCreateJWTKey(cfg.JWTKeyPath)
	if err != nil {
		return nil, err
	}
	mgr := provider.NewManager(provider.Config{
		Format:  provider.FormatOpenAI,
		BaseURL: cfg.LLMBaseURL,
		Model:   cfg.LLMModel,
		APIKey:  os.Getenv("FLAGSTONE_LLM_API_KEY"),
	}, cfg.MaxCalls, cfg.MaxTokens, store)
	stepsLimit := cfg.MaxStepsLimit
	if stepsLimit <= 0 {
		stepsLimit = solver.MaxStepsLimit
	}
	if stepsLimit > 256 {
		stepsLimit = 256
	}
	defaultSteps := 6
	startupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if raw, ok, err := store.GetSetting(startupCtx, settingDefaultMaxSteps); err == nil && ok {
		if n, perr := strconv.Atoi(strings.TrimSpace(raw)); perr == nil && n >= 1 && n <= stepsLimit {
			defaultSteps = n
		}
	} else if err != nil {
		logbuf.Warnf("settings", "load default max steps failed: %v", err)
	}
	skillsDir := strings.TrimSpace(cfg.SkillsDir)
	if skillsDir == "" {
		base := strings.TrimSpace(cfg.BaseDir)
		if base == "" {
			base = "."
		}
		if absBase, aerr := filepath.Abs(base); aerr == nil {
			base = absBase
		}
		skillsDir = filepath.Join(base, "skills")
	}
	if absSkills, aerr := filepath.Abs(skillsDir); aerr == nil {
		skillsDir = absSkills
	}
	cfg.SkillsDir = skillsDir
	if cfg.SolveBatchLimit <= 0 {
		cfg.SolveBatchLimit = 3
	}
	if cfg.SolveBatchLimit > 10 {
		cfg.SolveBatchLimit = 10
	}
	svc := solver.New(store, mgr, cfg.WorkspaceRoot, defaultSteps, cfg.MaxTokens)
	svc.SetMaxStepsLimit(stepsLimit)
	svc.SetCompletionTokens(cfg.CompletionTokens)
	svc.SetResumeStepDelta(cfg.ResumeStepDelta)
	svc.SetSkillsDir(skillsDir)
	svc.SetEgressMode(cfg.EgressProxy)
	svc.SetPromptBudget(cfg.PromptBudget)
	svc.SetSandboxPaths(cfg.BaseDir, cfg.JWTKeyPath, config.Path(cfg.BaseDir), cfg.DatabaseDSN)
	platformKey := platform.DeriveKey(key)
	platformSvc := platform.NewService(store, platformKey)
	svc.SetFlagVerifier(platformSvc)
	notifier := notify.New(cfg.NotifyWebhookURL)
	svc.SetNotifier(notifier)
	approvalTimeout := 30 * time.Minute
	if strings.TrimSpace(cfg.ApprovalTimeout) != "" {
		if d, perr := time.ParseDuration(cfg.ApprovalTimeout); perr == nil && d >= 0 {
			approvalTimeout = d
		}
	}
	s := &Server{
		cfg:             cfg,
		store:           store,
		solver:          svc,
		provider:        mgr,
		platforms:       platformSvc,
		platformKey:     platformKey,
		jwtKey:          key,
		loginLimit:      newRateLimiter(10, 5*time.Minute),
		campaignCancels: map[int64]context.CancelFunc{},
		campaignPauses:  map[int64]bool{},
		notifier:        notifier,
		approvalTimeout: approvalTimeout,
	}
	if profile, err := store.ActiveLLMProfile(startupCtx); err == nil {
		mgr.UseProfile(profile.Name, llmProviderConfig(profile))
	} else if !errors.Is(err, db.ErrNotFound) {
		logbuf.Warnf("llm", "load active model connection failed: %v", err)
	}
	s.refreshLLMFallbacks(startupCtx)
	if n, err := store.RecoverInterruptedSolverRuns(startupCtx); err != nil {
		logbuf.Warnf("solver", "recover interrupted solver runs failed: %v", err)
	} else if n > 0 {
		logbuf.Warnf("solver", "marked %d interrupted solver run(s) as paused after restart (resume via API)", n)
	}
	if n, err := store.RecoverInterruptedPlatformCampaigns(startupCtx); err != nil {
		logbuf.Warnf("campaign", "recover interrupted platform campaigns failed: %v", err)
	} else if n > 0 {
		logbuf.Warnf("campaign", "marked %d interrupted platform campaign(s) as paused after restart", n)
	}
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
	svc.CleanupOrphanedServices(cleanupCtx)
	cleanupCancel()
	s.handler = s.routes()
	if cfg.AutoResumeCampaigns && mgr.Configured() {
		resumeCtx, rcancel := context.WithTimeout(context.Background(), 15*time.Second)
		paused, perr := store.ListPausedPlatformCampaigns(resumeCtx, 20)
		rcancel()
		if perr != nil {
			logbuf.Warnf("campaign", "list paused campaigns for auto-resume failed: %v", perr)
		} else {
			for _, c := range paused {
				actx, acancel := context.WithTimeout(context.Background(), 10*time.Second)
				updated, _, rerr := s.prepareCampaignResume(actx, c, "platform.campaign.auto_resume")
				acancel()
				if rerr != nil {
					logbuf.Warnf("campaign", "auto-resume campaign #%d failed: %v", c.ID, rerr)
					continue
				}
				logbuf.Infof("campaign", "auto-resumed campaign #%d after restart", updated.ID)
			}
		}
	}
	if s.approvalTimeout > 0 {
		sweepCtx, sweepCancel := context.WithCancel(context.Background())
		s.sweepCancel = sweepCancel
		go s.approvalSweepLoop(sweepCtx)
	}
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.handler }

// expiryCutoff is when a pending approval becomes stale.
func (s *Server) expiryCutoff(now time.Time) time.Time {
	if s.approvalTimeout <= 0 {
		return now.Add(-100 * 365 * 24 * time.Hour)
	}
	return now.Add(-s.approvalTimeout)
}

// expireStaleApprovals rejects pending approvals requested before cutoff. It
// leaves the run failed visibly so a campaign retry stays honest.
func (s *Server) expireStaleApprovals(ctx context.Context, cutoff time.Time) int {
	pending, err := s.store.ListRunApprovals(ctx, "pending", 500)
	if err != nil {
		logbuf.Warnf("approval", "list pending approvals for timeout failed: %v", err)
		return 0
	}
	expired := 0
	for _, a := range pending {
		if !a.RequestedAt.Before(cutoff) {
			continue
		}
		note := "approval timed out"
		if s.approvalTimeout > 0 {
			note = "approval timed out after " + s.approvalTimeout.String()
		}
		if _, derr := s.solver.DecideApproval(ctx, authSubject, a.ID, false, note); derr != nil {
			continue
		}
		_, _ = s.store.AppendAudit(ctx, authSubject, "approval.timeout", nil, fmt.Sprintf("approval:%d", a.ID), map[string]any{
			"approval_id": a.ID, "run_id": a.RunID, "action": a.Action, "note": note,
		})
		s.notifier.Notify(ctx, "approval.timed_out", map[string]any{
			"approval_id": a.ID, "run_id": a.RunID, "challenge_id": a.ChallengeID, "action": a.Action, "note": note,
		})
		logbuf.Warnf("approval", "approval #%d timed out; run #%d marked failed", a.ID, a.RunID)
		expired++
	}
	return expired
}

func (s *Server) approvalSweepLoop(ctx context.Context) {
	ticker := time.NewTicker(approvalSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.expireStaleApprovals(ctx, s.expiryCutoff(now))
		}
	}
}

func (s *Server) isShuttingDown() bool {
	s.campaignMu.Lock()
	defer s.campaignMu.Unlock()
	return s.shuttingDown
}

// Shutdown pauses active solver runs and campaign runners so local challenge
// services stop and campaigns can resume after restart. It waits for runners
// until ctx expires.
func (s *Server) Shutdown(ctx context.Context) {
	s.campaignMu.Lock()
	s.shuttingDown = true
	cancels := make([]context.CancelFunc, 0, len(s.campaignCancels))
	for _, cancel := range s.campaignCancels {
		cancels = append(cancels, cancel)
	}
	sweepCancel := s.sweepCancel
	s.sweepCancel = nil
	s.campaignMu.Unlock()
	if sweepCancel != nil {
		sweepCancel()
	}
	// Pause solver runs first so campaign runners see paused runs. Then cancel
	// campaign contexts; their runners persist the paused campaign state.
	s.solver.Shutdown(ctx)
	for _, cancel := range cancels {
		cancel()
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
waitLoop:
	for {
		s.campaignMu.Lock()
		active := len(s.campaignCancels)
		s.campaignMu.Unlock()
		if active == 0 {
			break
		}
		select {
		case <-ctx.Done():
			break waitLoop
		case <-ticker.C:
		}
	}
}

func (s *Server) campaignPauseRequested(id int64) bool {
	s.campaignMu.Lock()
	defer s.campaignMu.Unlock()
	return s.campaignPauses[id]
}

func (s *Server) campaignInterruptedStatus(id int64) string {
	if s.isShuttingDown() || s.campaignPauseRequested(id) {
		return "paused"
	}
	return "cancelled"
}

func (s *Server) campaignInterruptedError(id int64) string {
	if s.isShuttingDown() {
		return "interrupted by server shutdown; resume the campaign to continue"
	}
	if s.campaignPauseRequested(id) {
		return "paused by operator; resume the campaign to continue"
	}
	return "cancelled by operator"
}

func (s *Server) campaignInterruptedHeader(id int64) string {
	if s.isShuttingDown() {
		return "Campaign paused by server shutdown."
	}
	if s.campaignPauseRequested(id) {
		return "Campaign paused by the operator."
	}
	return "Campaign cancelled by the operator."
}

func (s *Server) routes() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/health", s.handleHealth)
	api.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	api.HandleFunc("POST /api/auth/init", s.handleAuthInit)
	api.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	api.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	api.HandleFunc("GET /api/challenges", s.handleListChallenges)
	api.HandleFunc("POST /api/challenges", s.handleCreateChallenge)
	api.HandleFunc("GET /api/challenges/{id}", s.handleGetChallenge)
	api.HandleFunc("PUT /api/challenges/{id}", s.handleUpdateChallenge)
	api.HandleFunc("DELETE /api/challenges/{id}", s.handleDeleteChallenge)
	api.HandleFunc("GET /api/challenges/{id}/files", s.handleListChallengeFiles)
	api.HandleFunc("POST /api/challenges/{id}/files", s.handleAddChallengeFile)
	api.HandleFunc("GET /api/challenges/{id}/file", s.handleGetChallengeFile)
	api.HandleFunc("POST /api/challenges/{id}/runs", s.handleStartRun)

	api.HandleFunc("GET /api/runs", s.handleListRuns)
	api.HandleFunc("GET /api/runs/{id}", s.handleGetRun)
	api.HandleFunc("POST /api/runs/{id}/cancel", s.handleCancelRun)
	api.HandleFunc("POST /api/runs/{id}/resume", s.handleResumeRun)
	api.HandleFunc("GET /api/runs/{id}/files", s.handleListRunFiles)
	api.HandleFunc("GET /api/runs/{id}/file", s.handleGetRunFile)

	api.HandleFunc("GET /api/approvals", s.handleListApprovals)
	api.HandleFunc("POST /api/approvals/{id}/decide", s.handleDecideApproval)

	api.HandleFunc("GET /api/skills", s.handleListSkills)
	api.HandleFunc("GET /api/skills/{name}", s.handleGetSkill)
	api.HandleFunc("PUT /api/skills/{name}", s.handlePutSkill)

	api.HandleFunc("GET /api/audit-log", s.handleAuditLog)
	api.HandleFunc("GET /api/dashboard", s.handleDashboard)

	api.HandleFunc("GET /api/logs", s.handleListLogs)
	api.HandleFunc("GET /api/logs/history", s.handleLogsHistory)
	api.HandleFunc("GET /api/logs/stream", s.handleLogsStream)

	api.HandleFunc("GET /api/settings", s.handleGetSettings)
	api.HandleFunc("PUT /api/settings", s.handlePutSettings)
	api.HandleFunc("POST /api/settings/password", s.handleChangePassword)

	api.HandleFunc("GET /api/provider/status", s.handleProviderStatus)
	api.HandleFunc("GET /api/provider/usage", s.handleProviderUsage)
	api.HandleFunc("POST /api/provider/test", s.handleProviderTest)

	api.HandleFunc("GET /api/llm/profiles", s.handleListLLMProfiles)
	api.HandleFunc("POST /api/llm/profiles", s.handleCreateLLMProfile)
	api.HandleFunc("PUT /api/llm/profiles/{id}", s.handleUpdateLLMProfile)
	api.HandleFunc("DELETE /api/llm/profiles/{id}", s.handleDeleteLLMProfile)
	api.HandleFunc("POST /api/llm/profiles/{id}/activate", s.handleActivateLLMProfile)
	api.HandleFunc("POST /api/llm/test", s.handleLLMTest)
	api.HandleFunc("POST /api/llm/models", s.handleLLMModels)

	api.HandleFunc("GET /api/platforms", s.handleListPlatforms)
	api.HandleFunc("POST /api/platforms", s.handleCreatePlatform)
	api.HandleFunc("GET /api/platforms/{id}", s.handleGetPlatform)
	api.HandleFunc("PUT /api/platforms/{id}", s.handleUpdatePlatform)
	api.HandleFunc("DELETE /api/platforms/{id}", s.handleDeletePlatform)
	api.HandleFunc("POST /api/platforms/{id}/connect", s.handleConnectPlatform)
	api.HandleFunc("POST /api/platforms/{id}/sync", s.handleSyncPlatform)
	api.HandleFunc("GET /api/platforms/{id}/challenges", s.handlePlatformChallenges)
	api.HandleFunc("GET /api/platforms/{id}/challenges/{remoteId}", s.handlePlatformChallengeDetail)
	api.HandleFunc("POST /api/platforms/{id}/challenges/{remoteId}/import", s.handleImportPlatformChallenge)
	api.HandleFunc("POST /api/platforms/{id}/solve-batch", s.handlePlatformSolveBatch)
	api.HandleFunc("GET /api/platforms/{id}/browse", s.handlePlatformBrowse)
	api.HandleFunc("GET /api/platforms/{id}/campaigns", s.handleListCampaigns)
	api.HandleFunc("POST /api/platforms/{id}/campaigns", s.handleStartCampaign)
	api.HandleFunc("GET /api/campaigns/{id}", s.handleGetCampaign)
	api.HandleFunc("POST /api/campaigns/{id}/resume", s.handleResumeCampaign)
	api.HandleFunc("POST /api/campaigns/{id}/pause", s.handlePauseCampaign)
	api.HandleFunc("POST /api/campaigns/{id}/cancel", s.handleCancelCampaign)

	api.HandleFunc("GET /api/findings", s.handleListFindings)
	api.HandleFunc("POST /api/findings", s.handleCreateFinding)
	api.HandleFunc("GET /api/findings/{id}", s.handleGetFinding)
	api.HandleFunc("GET /api/findings/{id}/bundle", s.handleFindingBundle)
	api.HandleFunc("POST /api/findings/{id}/report", s.handleGenerateFindingReport)
	api.HandleFunc("PUT /api/findings/{id}", s.handleUpdateFinding)
	api.HandleFunc("DELETE /api/findings/{id}", s.handleDeleteFinding)

	root := http.NewServeMux()
	root.Handle("/api/", s.requireAuth(api))
	root.Handle("/", webui.Handler())

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				logbuf.Errorf("server", "panic handling %s %s: %v", r.Method, r.URL.Path, rec)
				writeErr(sw, http.StatusInternalServerError, "internal server error")
			}
		}()
		sw.Header().Set("X-Content-Type-Options", "nosniff")
		sw.Header().Set("X-Frame-Options", "DENY")
		sw.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			sw.Header().Set("Cache-Control", "no-store")
		}
		root.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/logs") {
			level := "info"
			if sw.status >= 500 {
				level = "error"
			} else if sw.status >= 400 {
				level = "warn"
			}
			logbuf.Logf(level, "api", "%s %s -> %d (%s)", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = jsonEncode(w, v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "service": "flagstone", "db": "error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "flagstone", "db": "ok"})
}

func parseID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

func mapError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, db.ErrRunActive):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrApprovalNotPending):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, solver.ErrRunNotActive), errors.Is(err, solver.ErrRunNotResumable):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, provider.ErrNotConfigured):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}
