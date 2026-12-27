package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/provider"
	"github.com/Eliahhango/Flagstone/solver"
	"golang.org/x/crypto/bcrypt"
)

const settingDefaultMaxSteps = "solver.max_steps"

type settingsResponse struct {
	DefaultMaxSteps int    `json:"default_max_steps"`
	MaxStepsLimit   int    `json:"max_steps_limit"`
	WorkspaceRoot   string `json:"workspace_root"`
	ListenAddr      string `json:"listen_addr"`
	MaxBodyBytes    int64  `json:"max_body_bytes"`
	LLMConfigured   bool   `json:"llm_configured"`
	LLMModel        string `json:"llm_model"`
	LLMSource       string `json:"llm_source"`
	ProfileName     string `json:"profile_name"`
	AuthInitialized bool   `json:"auth_initialized"`
}

func (s *Server) buildSettings(r *http.Request) (settingsResponse, error) {
	st := s.provider.Status()
	resp := settingsResponse{
		DefaultMaxSteps: s.solver.DefaultMaxSteps(),
		MaxStepsLimit:   solver.MaxStepsLimit,
		WorkspaceRoot:   s.cfg.WorkspaceRoot,
		ListenAddr:      s.cfg.ListenAddr,
		MaxBodyBytes:    s.cfg.MaxBodyBytes,
		LLMConfigured:   st.Configured,
		LLMModel:        st.Model,
		LLMSource:       st.Source,
		ProfileName:     st.ProfileName,
	}
	if raw, ok, err := s.store.GetSetting(r.Context(), settingDefaultMaxSteps); err == nil && ok {
		if n, perr := strconv.Atoi(strings.TrimSpace(raw)); perr == nil && n >= 1 && n <= solver.MaxStepsLimit {
			resp.DefaultMaxSteps = n
		}
	} else if err != nil {
		return resp, err
	}
	if hash, ok, err := s.store.GetSetting(r.Context(), authPassKey); err == nil && ok && hash != "" {
		resp.AuthInitialized = true
	} else if err != nil {
		return resp, err
	}
	return resp, nil
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	resp, err := s.buildSettings(r)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load settings failed")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DefaultMaxSteps *int `json:"default_max_steps"`
	}
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DefaultMaxSteps == nil {
		writeErr(w, http.StatusBadRequest, "no fields to update")
		return
	}
	if *req.DefaultMaxSteps < 1 || *req.DefaultMaxSteps > solver.MaxStepsLimit {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("default_max_steps must be 1-%d", solver.MaxStepsLimit))
		return
	}
	if err := s.store.SetSetting(r.Context(), settingDefaultMaxSteps, strconv.Itoa(*req.DefaultMaxSteps)); err != nil {
		writeErr(w, http.StatusInternalServerError, "save settings failed")
		return
	}
	s.solver.SetDefaultMaxSteps(*req.DefaultMaxSteps)
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "settings.update", nil, "settings", map[string]any{
		"default_max_steps": *req.DefaultMaxSteps,
	})
	logbuf.Infof("settings", "updated default_max_steps=%d", *req.DefaultMaxSteps)
	resp, err := s.buildSettings(r)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load settings failed")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, ok, err := s.store.GetSetting(r.Context(), authPassKey)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "data source unavailable")
		return
	}
	if !ok || hash == "" {
		writeErr(w, http.StatusBadRequest, "password is not initialized")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.CurrentPassword)) != nil {
		writeErr(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}
	if err := validatePassword(req.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.NewPassword == req.CurrentPassword {
		writeErr(w, http.StatusBadRequest, "new password must differ from current password")
		return
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "password hashing failed")
		return
	}
	if err := s.store.SetSetting(r.Context(), authPassKey, string(hashed)); err != nil {
		writeErr(w, http.StatusInternalServerError, "store password failed")
		return
	}
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "auth.password_change", nil, authSubject, map[string]any{})
	logbuf.Infof("auth", "admin password changed")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleProviderStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.provider.Status())
}

func (s *Server) handleProviderUsage(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			writeErr(w, http.StatusBadRequest, "limit must be 1-500")
			return
		}
		limit = n
	}
	usage, err := s.store.ListProviderUsage(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load provider usage failed")
		return
	}
	summary, _ := s.store.ProviderUsageSummary(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"usage": usage, "summary": summary})
}

func (s *Server) handleProviderTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prompt string `json:"prompt"`
	}
	_ = decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req)
	client, ok := s.provider.CloneForRun(1, 2048)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, provider.ErrNotConfigured.Error())
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		prompt = "Reply with the single word OK."
	}
	if len([]rune(prompt)) > 500 {
		writeErr(w, http.StatusBadRequest, "prompt exceeds 500 characters")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	res, err := client.Complete(ctx, prompt, 128)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrNotConfigured):
			writeErr(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, provider.ErrBudgetExceeded):
			writeErr(w, http.StatusTooManyRequests, err.Error())
		default:
			writeErr(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}
