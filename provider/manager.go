package provider

import (
	"context"
	"sync"
)

// Manager owns the currently active provider client. Profiles are persisted in
// PostgreSQL and hot-applied without restarting the server; environment
// variables remain a silent fallback when no profile is active.
type Manager struct {
	mu        sync.RWMutex
	client    *Client
	envCfg    Config
	envConfig bool
	maxCalls  int
	maxTokens int
	recorder  UsageRecorder
	source    string
	profile   string
	fallbacks []Config
}

func NewManager(envCfg Config, maxCalls, maxTokens int, recorder UsageRecorder) *Manager {
	if maxCalls <= 0 {
		maxCalls = 4
	}
	if maxTokens <= 0 {
		maxTokens = 8000
	}
	cfg := envCfg.Normalized()
	// The environment path historically only activates with a key, except for
	// local Ollama/local compatible endpoints.
	envReady := cfg.Model != "" && (cfg.APIKey != "" || KeyOptional(cfg.Format, cfg.BaseURL))
	m := &Manager{
		envCfg:    cfg,
		envConfig: envReady,
		maxCalls:  maxCalls,
		maxTokens: maxTokens,
		recorder:  recorder,
		source:    "none",
	}
	if envReady {
		m.client = NewFromConfig(cfg, maxCalls, maxTokens, recorder)
		m.source = "environment"
	} else {
		m.client = NewFromConfig(Config{}, maxCalls, maxTokens, recorder)
	}
	return m
}

// UseProfile switches the active client to a saved profile.
func (m *Manager) UseProfile(name string, cfg Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.client = NewFromConfig(cfg, m.maxCalls, m.maxTokens, m.recorder)
	m.source = "profile"
	m.profile = name
}

// UseEnvironment falls back to environment configuration (or unconfigured).
func (m *Manager) UseEnvironment() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profile = ""
	if m.envConfig {
		m.client = NewFromConfig(m.envCfg, m.maxCalls, m.maxTokens, m.recorder)
		m.source = "environment"
	} else {
		m.client = NewFromConfig(Config{}, m.maxCalls, m.maxTokens, m.recorder)
		m.source = "none"
	}
}

func (m *Manager) current() (*Client, string, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.client, m.source, m.profile
}

func (m *Manager) Configured() bool {
	c, _, _ := m.current()
	return c.Configured()
}

func (m *Manager) Status() Status {
	c, source, profile := m.current()
	s := c.Status()
	s.Source = source
	s.ProfileName = profile
	m.mu.RLock()
	s.Fallbacks = len(m.fallbacks)
	m.mu.RUnlock()
	return s
}

// SetFallbacks sets ordered fallback connections for future calls. The
// active connection is always tried first.
func (m *Manager) SetFallbacks(cfgs []Config) {
	m.mu.Lock()
	m.fallbacks = append([]Config{}, cfgs...)
	m.mu.Unlock()
}

// FallbackCount returns how many fallback connections are configured.
func (m *Manager) FallbackCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.fallbacks)
}

func (m *Manager) Complete(ctx context.Context, prompt string, maxTokens int) (Result, error) {
	c, _, _ := m.current()
	m.mu.RLock()
	fb := append([]Config{}, m.fallbacks...)
	m.mu.RUnlock()
	clone := c.Clone(1, 1<<30)
	clone.SetFallbacks(fb)
	return clone.Complete(ctx, prompt, maxTokens)
}

// Config returns a copy of the active connection settings when configured.
func (m *Manager) Config() (Config, bool) {
	c, _, _ := m.current()
	if !c.Configured() {
		return Config{}, false
	}
	return c.Config(), true
}

// MaxOutputTokens returns the active profile's configured max output tokens (0
// when the profile uses the provider default).
func (m *Manager) MaxOutputTokens() int {
	c, _, _ := m.current()
	return c.Config().MaxOutputTokens
}

// CloneForRun returns an independent copy of the active configured client with
// its own fresh call/token budget. The boolean is false when no model is set.
func (m *Manager) CloneForRun(maxCalls, maxTokens int) (*Client, bool) {
	c, _, _ := m.current()
	if !c.Configured() {
		return nil, false
	}
	m.mu.RLock()
	fb := append([]Config{}, m.fallbacks...)
	m.mu.RUnlock()
	clone := c.Clone(maxCalls, maxTokens)
	clone.SetFallbacks(fb)
	return clone, true
}
