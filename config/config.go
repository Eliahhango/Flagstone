package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config mirrors the Klen environment/config approach: a JSON file with
// FLAGSTONE_* environment overrides. Secrets are never stored in this file.
type Config struct {
	ListenAddr                 string `json:"listen_addr"`
	DatabaseDSN                string `json:"database_dsn"`
	BaseDir                    string `json:"base_dir"`
	WorkspaceRoot              string `json:"workspace_root"`
	JWTKeyPath                 string `json:"jwt_key_path"`
	MaxSteps                   int    `json:"max_steps"`
	MaxBodyBytes               int64  `json:"max_body_bytes"`
	LLMBaseURL                 string `json:"llm_base_url"`
	LLMModel                   string `json:"llm_model"`
	MaxCalls                   int    `json:"max_calls_per_run"`
	MaxTokens                  int    `json:"max_tokens_per_run"`
	MaxStepsLimit              int    `json:"max_steps_limit"`
	CompletionTokens           int    `json:"completion_tokens"`
	ResumeStepDelta            int    `json:"resume_step_delta"`
	SkillsDir                  string `json:"skills_dir"`
	EgressProxy                string `json:"egress_proxy"`
	SolveBatchLimit            int    `json:"solve_batch_limit"`
	PromptBudget               int    `json:"prompt_budget"`
	AutoResumeCampaigns        bool   `json:"auto_resume_campaigns"`
	ApprovalTimeout            string `json:"approval_timeout"`
	NotifyWebhookURL           string `json:"notify_webhook_url"`
	CampaignMaxTokens          int    `json:"campaign_max_tokens"`
	CampaignMaxDurationMinutes int    `json:"campaign_max_duration_minutes"`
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
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_MAX_TOKENS")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.MaxTokens = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_MAX_STEPS_LIMIT")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.MaxStepsLimit = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_COMPLETION_TOKENS")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.CompletionTokens = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_RESUME_STEP_DELTA")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.ResumeStepDelta = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_SKILLS_DIR")); v != "" {
		cfg.SkillsDir = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_EGRESS_PROXY")); v != "" {
		cfg.EgressProxy = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_SOLVE_BATCH_LIMIT")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.SolveBatchLimit = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_PROMPT_BUDGET")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.PromptBudget = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_AUTO_RESUME_CAMPAIGNS")); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			cfg.AutoResumeCampaigns = true
		case "0", "false", "no", "off":
			cfg.AutoResumeCampaigns = false
		default:
			return Config{}, fmt.Errorf("FLAGSTONE_AUTO_RESUME_CAMPAIGNS must be true or false")
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_APPROVAL_TIMEOUT")); v != "" {
		cfg.ApprovalTimeout = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_NOTIFY_WEBHOOK_URL")); v != "" {
		cfg.NotifyWebhookURL = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_CAMPAIGN_MAX_TOKENS")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.CampaignMaxTokens = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("FLAGSTONE_CAMPAIGN_MAX_DURATION_MINUTES")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
			cfg.CampaignMaxDurationMinutes = n
		}
	}
	if cfg.ApprovalTimeout == "" {
		cfg.ApprovalTimeout = "30m"
	}
	if d, perr := time.ParseDuration(cfg.ApprovalTimeout); perr != nil || d < 0 {
		return Config{}, fmt.Errorf("FLAGSTONE_APPROVAL_TIMEOUT must be a non-negative duration such as 30m or 0")
	}
	if cfg.CampaignMaxTokens < 0 {
		return Config{}, fmt.Errorf("FLAGSTONE_CAMPAIGN_MAX_TOKENS must be positive")
	}
	if cfg.CampaignMaxTokens == 0 {
		cfg.CampaignMaxTokens = 1000000
	}
	if cfg.CampaignMaxDurationMinutes < 0 {
		return Config{}, fmt.Errorf("FLAGSTONE_CAMPAIGN_MAX_DURATION_MINUTES must be positive")
	}
	if cfg.CampaignMaxDurationMinutes == 0 {
		cfg.CampaignMaxDurationMinutes = 240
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
	if cfg.MaxStepsLimit <= 0 {
		cfg.MaxStepsLimit = 64
	}
	if cfg.MaxStepsLimit > 256 {
		cfg.MaxStepsLimit = 256
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 20
	}
	if cfg.MaxSteps > cfg.MaxStepsLimit {
		cfg.MaxSteps = cfg.MaxStepsLimit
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
	if cfg.CompletionTokens <= 0 {
		cfg.CompletionTokens = 4000
	}
	if cfg.CompletionTokens > 32768 {
		cfg.CompletionTokens = 32768
	}
	if cfg.ResumeStepDelta <= 0 {
		cfg.ResumeStepDelta = cfg.MaxStepsLimit / 2
	}
	if cfg.ResumeStepDelta < 1 {
		cfg.ResumeStepDelta = 1
	}
	cfg.EgressProxy = strings.ToLower(strings.TrimSpace(cfg.EgressProxy))
	if cfg.EgressProxy == "" {
		cfg.EgressProxy = "service-only"
	}
	if cfg.EgressProxy != "always" && cfg.EgressProxy != "service-only" && cfg.EgressProxy != "never" {
		return Config{}, fmt.Errorf("FLAGSTONE_EGRESS_PROXY must be always, service-only, or never")
	}
	if cfg.SolveBatchLimit <= 0 {
		cfg.SolveBatchLimit = 3
	}
	if cfg.SolveBatchLimit > 10 {
		cfg.SolveBatchLimit = 10
	}
	if cfg.PromptBudget < 0 {
		cfg.PromptBudget = 0
	}
	if cfg.SkillsDir == "" {
		cfg.SkillsDir = filepath.Join(cfg.BaseDir, "skills")
	}
	var absErr error
	if cfg.WorkspaceRoot, absErr = filepath.Abs(cfg.WorkspaceRoot); absErr != nil {
		return Config{}, fmt.Errorf("resolve workspace root: %w", absErr)
	}
	if cfg.SkillsDir, absErr = filepath.Abs(cfg.SkillsDir); absErr != nil {
		return Config{}, fmt.Errorf("resolve skills dir: %w", absErr)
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
