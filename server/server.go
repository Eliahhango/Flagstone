package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/config"
	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/provider"
	"github.com/Eliahhango/Flagstone/solver"
	"github.com/Eliahhango/Flagstone/webui"
)

type simpleError string

func (e simpleError) Error() string { return string(e) }
func errString(s string) error      { return simpleError(s) }

type Server struct {
	cfg      config.Config
	store    *db.DB
	solver   *solver.Service
	provider *provider.Manager
	jwtKey   []byte
	handler  http.Handler
}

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
	defaultSteps := 6
	startupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if raw, ok, err := store.GetSetting(startupCtx, settingDefaultMaxSteps); err == nil && ok {
		if n, perr := strconv.Atoi(strings.TrimSpace(raw)); perr == nil && n >= 1 && n <= solver.MaxStepsLimit {
			defaultSteps = n
		}
	} else if err != nil {
		logbuf.Warnf("settings", "load default max steps failed: %v", err)
	}
	svc := solver.New(store, mgr, cfg.WorkspaceRoot, defaultSteps, cfg.MaxTokens)
	s := &Server{
		cfg:      cfg,
		store:    store,
		solver:   svc,
		provider: mgr,
		jwtKey:   key,
	}
	if profile, err := store.ActiveLLMProfile(startupCtx); err == nil {
		mgr.UseProfile(profile.Name, llmProviderConfig(profile))
	} else if !errors.Is(err, db.ErrNotFound) {
		logbuf.Warnf("llm", "load active model connection failed: %v", err)
	}
	if n, err := store.RecoverInterruptedSolverRuns(startupCtx); err != nil {
		logbuf.Warnf("solver", "recover interrupted solver runs failed: %v", err)
	} else if n > 0 {
		logbuf.Warnf("solver", "marked %d interrupted solver run(s) as failed after restart", n)
	}
	s.handler = s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.handler }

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
	api.HandleFunc("GET /api/runs/{id}/files", s.handleListRunFiles)
	api.HandleFunc("GET /api/runs/{id}/file", s.handleGetRunFile)

	api.HandleFunc("GET /api/approvals", s.handleListApprovals)
	api.HandleFunc("POST /api/approvals/{id}/decide", s.handleDecideApproval)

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
	case errors.Is(err, solver.ErrRunNotActive):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, provider.ErrNotConfigured):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}
