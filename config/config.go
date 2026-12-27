package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config mirrors the Klen environment/config approach: a JSON file with
// FLAGSTONE_* environment overrides. Secrets are never stored in this file.
type Config struct {
	ListenAddr    string `json:"listen_addr"`
	DatabaseDSN   string `json:"database_dsn"`
	BaseDir       string `json:"base_dir"`
	WorkspaceRoot string `json:"workspace_root"`
	JWTKeyPath    string `json:"jwt_key_path"`
	MaxSteps      int    `json:"max_steps"`
	MaxBodyBytes  int64  `json:"max_body_bytes"`
	LLMBaseURL    string `json:"llm_base_url"`
	LLMModel      string `json:"llm_model"`
	MaxCalls      int    `json:"max_calls_per_run"`
	MaxTokens     int    `json:"max_tokens_per_run"`
}

// Path returns the config file path: FLAGSTONE_CONFIG > base_dir/config.json.
func Path(baseDir string) string {
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_CONFIG")); v != "" {
		return v
	}
	return filepath.Join(baseDir, "config.json")
}

// Load reads config file (if present) then applies env overrides and defaults.
// Environment always wins over file values.
func Load() (Config, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Config{}, fmt.Errorf("resolve cwd: %w", err)
	}
	base := strings.TrimSpace(os.Getenv("FLAGSTONE_BASE_DIR"))
	if base == "" {
		base = cwd
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return Config{}, fmt.Errorf("resolve base dir: %w", err)
	}
	cfg := Config{BaseDir: base}
	if data, err := os.ReadFile(Path(base)); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", Path(base), err)
		}
	} else if !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_LISTEN_ADDR")); v != "" {
		cfg.ListenAddr = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_PG_DSN")); v != "" {
		cfg.DatabaseDSN = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_WORKSPACE_ROOT")); v != "" {
		cfg.WorkspaceRoot = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_JWT_KEY_PATH")); v != "" {
		cfg.JWTKeyPath = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_LLM_BASE_URL")); v != "" {
		cfg.LLMBaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_LLM_MODEL")); v != "" {
		cfg.LLMModel = v
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8791"
	}
	if cfg.WorkspaceRoot == "" {
		cfg.WorkspaceRoot = filepath.Join(cfg.BaseDir, "workspaces")
	}
	if cfg.JWTKeyPath == "" {
		cfg.JWTKeyPath = filepath.Join(cfg.BaseDir, "jwt.key")
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 20
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 4 << 20
	}
	if cfg.MaxCalls <= 0 {
		cfg.MaxCalls = 40
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 120000
	}
	var absErr error
	if cfg.WorkspaceRoot, absErr = filepath.Abs(cfg.WorkspaceRoot); absErr != nil {
		return Config{}, fmt.Errorf("resolve workspace root: %w", absErr)
	}
	if absErr := os.MkdirAll(cfg.WorkspaceRoot, 0o750); absErr != nil {
		return Config{}, fmt.Errorf("create workspace root: %w", absErr)
	}
	return cfg, nil
}

// DSN returns the configured PostgreSQL DSN or an error. There is no hidden
// fallback to another project's database.
func (c Config) DSN() (string, error) {
	if strings.TrimSpace(c.DatabaseDSN) == "" {
		return "", fmt.Errorf("FLAGSTONE_PG_DSN or database_dsn is required")
	}
	return c.DatabaseDSN, nil
}
