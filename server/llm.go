package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/provider"
)

func llmProviderConfig(p db.LLMProfile) provider.Config {
	return provider.Config{
		Format:          provider.NormalizeFormat(p.Format),
		BaseURL:         p.BaseURL,
		Model:           p.Model,
		APIKey:          p.APIKey,
		MaxOutputTokens: p.MaxTokens,
	}
}

// refreshLLMFallbacks makes every inactive saved connection an automatic
// fallback, in saved order. The active connection is always tried first. This
// gives solver runs resilience against rate limits, outages and bad keys
// without an extra UI step.
func (s *Server) refreshLLMFallbacks(ctx context.Context) {
	profiles, err := s.store.ListLLMProfiles(ctx)
	if err != nil {
		logbuf.Warnf("llm", "load fallback model connections failed: %v", err)
		return
	}
	fallbacks := make([]provider.Config, 0, len(profiles))
	for _, p := range profiles {
		if p.IsActive {
			continue
		}
		full, gerr := s.store.GetLLMProfile(ctx, p.ID)
		if gerr != nil {
			continue
		}
		fallbacks = append(fallbacks, llmProviderConfig(full))
	}
	s.provider.SetFallbacks(fallbacks)
	if len(fallbacks) > 0 {
		logbuf.Infof("llm", "configured %d automatic fallback model connection(s)", len(fallbacks))
	}
}

type llmProfileRequest struct {
	Name        string `json:"name"`
	Format      string `json:"format"`
	BaseURL     string `json:"base_url"`
	Model       string `json:"model"`
	APIKey      string `json:"api_key"`
	ClearAPIKey bool   `json:"clear_api_key"`
	MaxTokens   int    `json:"max_tokens"`
	Activate    bool   `json:"activate"`
}

func validateLLMProfile(req llmProfileRequest, existing *db.LLMProfile) (db.LLMProfile, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return db.LLMProfile{}, errString("name is required")
	}
	if len([]rune(name)) > 80 {
		return db.LLMProfile{}, errString("name exceeds 80 characters")
	}
	format := provider.NormalizeFormat(req.Format)
	if !provider.ValidFormat(format) {
		return db.LLMProfile{}, errString("format must be openai, anthropic, openai-responses, or ollama")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL != "" {
		if len(baseURL) > 500 {
			return db.LLMProfile{}, errString("base_url exceeds 500 characters")
		}
		u, err := url.Parse(baseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return db.LLMProfile{}, errString("base_url must be a valid http(s) URL")
		}
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return db.LLMProfile{}, errString("model is required")
	}
	if len([]rune(model)) > 200 {
		return db.LLMProfile{}, errString("model exceeds 200 characters")
	}
	key := strings.TrimSpace(req.APIKey)
	if existing != nil {
		if req.ClearAPIKey {
			key = ""
		} else if key == "" {
			key = existing.APIKey
		}
	}
	if len(key) > 2000 {
		return db.LLMProfile{}, errString("api_key exceeds 2000 characters")
	}
	if strings.ContainsAny(key, "\r\n") {
		return db.LLMProfile{}, errString("api_key must not contain line breaks")
	}
	if req.MaxTokens < 0 || (req.MaxTokens > 0 && (req.MaxTokens < 64 || req.MaxTokens > 32768)) {
		return db.LLMProfile{}, errString("max_tokens must be 0 (provider default) or 64-32768")
	}
	cfg := provider.Config{
		Format:          format,
		BaseURL:         baseURL,
		Model:           model,
		APIKey:          key,
		MaxOutputTokens: req.MaxTokens,
	}.Normalized()
	if key == "" && !provider.KeyOptional(cfg.Format, cfg.BaseURL) {
		return db.LLMProfile{}, errString("API key is required for this provider; use a local endpoint or enter a key")
	}
	p := db.LLMProfile{
		Name:      name,
		Format:    cfg.Format,
		BaseURL:   cfg.BaseURL,
		Model:     cfg.Model,
		APIKey:    key,
		MaxTokens: req.MaxTokens,
	}
	if existing != nil {
		p.ID = existing.ID
	}
	return p, nil
}

func (s *Server) handleListLLMProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.store.ListLLMProfiles(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list model connections failed")
		return
	}
	var activeID int64
	for _, p := range profiles {
		if p.IsActive {
			activeID = p.ID
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles":  profiles,
		"active_id": activeID,
		"provider":  s.provider.Status(),
	})
}

func (s *Server) handleCreateLLMProfile(w http.ResponseWriter, r *http.Request) {
	var req llmProfileRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := validateLLMProfile(req, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	count, err := s.store.CountLLMProfiles(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "count model connections failed")
		return
	}
	saved, err := s.store.SaveLLMProfile(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "save model connection failed: "+err.Error())
		return
	}
	activate := req.Activate || count == 0
	if activate {
		if err := s.store.SetActiveLLMProfile(r.Context(), saved.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, "activate model connection failed: "+err.Error())
			return
		}
		saved, err = s.store.GetLLMProfile(r.Context(), saved.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "load model connection failed")
			return
		}
		s.provider.UseProfile(saved.Name, llmProviderConfig(saved))
	}
	s.refreshLLMFallbacks(r.Context())
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "llm.profile.create", nil, "llm_profile:"+saved.Name, map[string]any{
		"profile_id": saved.ID, "format": saved.Format, "model": saved.Model, "base_url": saved.BaseURL,
		"active": saved.IsActive, "has_api_key": saved.APIKey != "",
	})
	logbuf.Infof("llm", "saved model connection %q (%s / %s)", saved.Name, saved.Format, saved.Model)
	writeJSON(w, http.StatusCreated, map[string]any{"profile": saved, "provider": s.provider.Status()})
}

func (s *Server) handleUpdateLLMProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	existing, err := s.store.GetLLMProfile(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	var req llmProfileRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := validateLLMProfile(req, &existing)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.store.SaveLLMProfile(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "update model connection failed: "+err.Error())
		return
	}
	activate := req.Activate || existing.IsActive
	if activate {
		if err := s.store.SetActiveLLMProfile(r.Context(), saved.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, "activate model connection failed: "+err.Error())
			return
		}
		saved, err = s.store.GetLLMProfile(r.Context(), saved.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "load model connection failed")
			return
		}
		s.provider.UseProfile(saved.Name, llmProviderConfig(saved))
	}
	s.refreshLLMFallbacks(r.Context())
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "llm.profile.update", nil, "llm_profile:"+saved.Name, map[string]any{
		"profile_id": saved.ID, "format": saved.Format, "model": saved.Model, "base_url": saved.BaseURL,
		"active": saved.IsActive, "has_api_key": saved.APIKey != "",
	})
	logbuf.Infof("llm", "updated model connection %q (%s / %s)", saved.Name, saved.Format, saved.Model)
	writeJSON(w, http.StatusOK, map[string]any{"profile": saved, "provider": s.provider.Status()})
}

func (s *Server) handleActivateLLMProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	if err := s.store.SetActiveLLMProfile(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "model connection not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "activate model connection failed")
		return
	}
	p, err := s.store.GetLLMProfile(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	s.provider.UseProfile(p.Name, llmProviderConfig(p))
	s.refreshLLMFallbacks(r.Context())
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "llm.profile.activate", nil, "llm_profile:"+p.Name, map[string]any{
		"profile_id": p.ID, "format": p.Format, "model": p.Model,
	})
	logbuf.Infof("llm", "activated model connection %q (%s / %s)", p.Name, p.Format, p.Model)
	writeJSON(w, http.StatusOK, map[string]any{"profile": p, "provider": s.provider.Status()})
}

func (s *Server) handleDeleteLLMProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	p, err := s.store.GetLLMProfile(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	if err := s.store.DeleteLLMProfile(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrActiveProfileDelete) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, db.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "model connection not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "delete model connection failed")
		return
	}
	s.refreshLLMFallbacks(r.Context())
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "llm.profile.delete", nil, "llm_profile:"+p.Name, map[string]any{
		"profile_id": p.ID, "format": p.Format, "model": p.Model,
	})
	logbuf.Infof("llm", "deleted model connection %q", p.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type llmConnectionRequest struct {
	ProfileID int64  `json:"profile_id"`
	Format    string `json:"format"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	APIKey    string `json:"api_key"`
	Prompt    string `json:"prompt"`
	MaxTokens int    `json:"max_tokens"`
}

func (s *Server) resolveLLMConnection(ctx context.Context, req llmConnectionRequest, requireModel bool) (provider.Config, error) {
	explicit := req.ProfileID > 0 || strings.TrimSpace(req.Format) != "" || strings.TrimSpace(req.BaseURL) != "" || strings.TrimSpace(req.Model) != "" || strings.TrimSpace(req.APIKey) != ""
	if !explicit {
		if cfg, ok := s.provider.Config(); ok {
			return cfg, nil
		}
		return provider.Config{}, provider.ErrNotConfigured
	}
	var cfg provider.Config
	if req.ProfileID > 0 {
		p, err := s.store.GetLLMProfile(ctx, req.ProfileID)
		if err != nil {
			return provider.Config{}, err
		}
		cfg = llmProviderConfig(p)
	}
	if strings.TrimSpace(req.Format) != "" {
		cfg.Format = provider.NormalizeFormat(req.Format)
	}
	if strings.TrimSpace(req.BaseURL) != "" {
		cfg.BaseURL = strings.TrimSpace(req.BaseURL)
	}
	if strings.TrimSpace(req.Model) != "" {
		cfg.Model = strings.TrimSpace(req.Model)
	}
	if strings.TrimSpace(req.APIKey) != "" {
		cfg.APIKey = strings.TrimSpace(req.APIKey)
	}
	if req.MaxTokens > 0 {
		cfg.MaxOutputTokens = req.MaxTokens
	}
	cfg = cfg.Normalized()
	if !provider.ValidFormat(cfg.Format) {
		return provider.Config{}, errString("format must be openai, anthropic, openai-responses, or ollama")
	}
	if requireModel && cfg.Model == "" {
		return provider.Config{}, errString("model is required")
	}
	if cfg.APIKey == "" && !provider.KeyOptional(cfg.Format, cfg.BaseURL) {
		return provider.Config{}, errString("API key is required for this provider; use a local endpoint or enter a key")
	}
	return cfg, nil
}

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	err := decodeJSON(w, r, maxBytes, dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (s *Server) handleLLMTest(w http.ResponseWriter, r *http.Request) {
	var req llmConnectionRequest
	if err := decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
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
	cfg, err := s.resolveLLMConnection(r.Context(), req, true)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrNotConfigured):
			writeErr(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, db.ErrNotFound):
			writeErr(w, http.StatusNotFound, "model connection not found")
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	budget := 8192
	client := provider.NewFromConfig(cfg, 1, budget, s.store)
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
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

func (s *Server) handleLLMModels(w http.ResponseWriter, r *http.Request) {
	var req llmConnectionRequest
	if err := decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.resolveLLMConnection(r.Context(), req, false)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrNotConfigured):
			writeErr(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, db.ErrNotFound):
			writeErr(w, http.StatusNotFound, "model connection not found")
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := provider.ListModels(ctx, cfg)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrNotConfigured):
			writeErr(w, http.StatusServiceUnavailable, err.Error())
		default:
			writeErr(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}
