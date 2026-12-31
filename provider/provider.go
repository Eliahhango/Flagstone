package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotConfigured   = errors.New("LLM provider is not configured (add a model connection in LLM settings)")
	ErrBudgetExceeded  = errors.New("provider budget exceeded for this run")
	ErrEmptyCompletion = errors.New("provider returned an empty completion")
)

var (
	// providerRetryBackoff is the first retry delay; each round doubles it.
	providerRetryBackoff = 800 * time.Millisecond
)

const providerRetryRounds = 2

type httpStatusError struct {
	status        int
	msg           string
	retryAfter    time.Duration
	retryAfterSet bool
}

func (e *httpStatusError) Error() string { return e.msg }

const (
	FormatOpenAI          = "openai"
	FormatAnthropic       = "anthropic"
	FormatOpenAIResponses = "openai-responses"
	FormatOllama          = "ollama"
)

// SupportedFormats lists the wire protocols understood by this package.
var SupportedFormats = []string{FormatOpenAI, FormatAnthropic, FormatOpenAIResponses, FormatOllama}

// NormalizeFormat maps UI/legacy aliases to a supported format.
func NormalizeFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "openai", "openai-compatible", "compatible":
		return FormatOpenAI
	case "anthropic":
		return FormatAnthropic
	case "openai-responses", "responses":
		return FormatOpenAIResponses
	case "ollama":
		return FormatOllama
	default:
		return strings.ToLower(strings.TrimSpace(format))
	}
}

func ValidFormat(format string) bool {
	f := NormalizeFormat(format)
	for _, x := range SupportedFormats {
		if f == x {
			return true
		}
	}
	return false
}

// DefaultBaseURL returns the conventional endpoint root for a format.
func DefaultBaseURL(format string) string {
	switch NormalizeFormat(format) {
	case FormatAnthropic:
		return "https://api.anthropic.com"
	case FormatOllama:
		return "http://127.0.0.1:11434"
	default:
		return "https://api.openai.com/v1"
	}
}

// IsLocalEndpoint reports whether the URL points at the local machine or a
// container-local host, where an API key is normally unnecessary.
func IsLocalEndpoint(baseURL string) bool {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "host.docker.internal" || host == "ollama" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// KeyOptional reports whether a connection for this format/base URL works
// without an API key (native Ollama and local compatible endpoints).
func KeyOptional(format, baseURL string) bool {
	return NormalizeFormat(format) == FormatOllama || IsLocalEndpoint(baseURL)
}

// UsageRecorder is implemented by *db.DB. The key is never stored in this package.
type UsageRecorder interface {
	RecordProviderUsage(ctx context.Context, provider, model string, tokens int, ok bool, errMsg string) error
}

// Config describes one model connection.
type Config struct {
	Format          string `json:"format"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	APIKey          string `json:"-"`
	MaxOutputTokens int    `json:"max_output_tokens,omitempty"`
}

// Normalized fills format and default base URL, trimming whitespace.
func (c Config) Normalized() Config {
	c.Format = NormalizeFormat(c.Format)
	if !ValidFormat(c.Format) {
		c.Format = FormatOpenAI
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.BaseURL == "" {
		c.BaseURL = DefaultBaseURL(c.Format)
	}
	c.Model = strings.TrimSpace(c.Model)
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.MaxOutputTokens < 0 {
		c.MaxOutputTokens = 0
	}
	return c
}

// Client is a real multi-format chat boundary. It is optional: when
// unconfigured, core generation/audit/publish workflows still function without
// pretending an LLM ran.
type Client struct {
	cfg       Config
	fallbacks []Config
	maxCalls  int
	maxTokens int
	recorder  UsageRecorder
	http      *http.Client

	mu     sync.Mutex
	calls  int
	tokens int
}

type Status struct {
	Configured  bool   `json:"configured"`
	Provider    string `json:"provider"`
	Format      string `json:"format"`
	Model       string `json:"model"`
	BaseURL     string `json:"base_url"`
	MaxCalls    int    `json:"max_calls"`
	MaxTokens   int    `json:"max_tokens"`
	CallsUsed   int    `json:"calls_used"`
	TokensUsed  int    `json:"tokens_used"`
	HasAPIKey   bool   `json:"has_api_key"`
	KeyOptional bool   `json:"key_optional"`
	Source      string `json:"source"`
	ProfileName string `json:"profile_name"`
	Fallbacks   int    `json:"fallbacks"`
}

type Result struct {
	Content     string `json:"content"`
	TotalTokens int    `json:"total_tokens"`
	Model       string `json:"model"`
	CallsUsed   int    `json:"calls_used"`
	TokensUsed  int    `json:"tokens_used"`
}

// New builds an OpenAI-compatible client (kept for the environment-variable path).
func New(baseURL, model, apiKey string, maxCalls, maxTokens int, recorder UsageRecorder) *Client {
	return NewFromConfig(Config{Format: FormatOpenAI, BaseURL: baseURL, Model: model, APIKey: apiKey}, maxCalls, maxTokens, recorder)
}

// NewFromConfig builds a client for any supported format.
func NewFromConfig(cfg Config, maxCalls, maxTokens int, recorder UsageRecorder) *Client {
	if maxCalls <= 0 {
		maxCalls = 4
	}
	if maxTokens <= 0 {
		maxTokens = 8000
	}
	return &Client{
		cfg:       cfg.Normalized(),
		maxCalls:  maxCalls,
		maxTokens: maxTokens,
		recorder:  recorder,
		http:      &http.Client{Timeout: 60 * time.Second},
	}
}

// Clone returns an independent client with the same connection settings and a
// fresh call/token budget. Used so one coding run cannot drain the shared
// process budget for other operators.
func (c *Client) Clone(maxCalls, maxTokens int) *Client {
	clone := NewFromConfig(c.Config(), maxCalls, maxTokens, c.recorder)
	clone.SetFallbacks(c.fallbacks)
	return clone
}

// SetFallbacks installs ordered fallback connections tried when the primary
// connection fails. The same run call/token budget covers fallback attempts.
func (c *Client) SetFallbacks(cfgs []Config) {
	clean := make([]Config, 0, len(cfgs))
	seen := map[string]bool{c.cfg.BaseURL + "|" + c.cfg.Model + "|" + c.cfg.Format: true}
	for _, cfg := range cfgs {
		cfg = cfg.Normalized()
		key := cfg.BaseURL + "|" + cfg.Model + "|" + cfg.Format
		if !configConfigured(cfg) || seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, cfg)
	}
	c.fallbacks = clean
}

func configConfigured(cfg Config) bool {
	return cfg.BaseURL != "" && cfg.Model != "" && (cfg.APIKey != "" || KeyOptional(cfg.Format, cfg.BaseURL))
}

// Config returns a copy of the connection settings including the API key.
func (c *Client) Config() Config {
	return c.cfg
}

func (c *Client) Configured() bool {
	return c.cfg.BaseURL != "" && c.cfg.Model != "" && (c.cfg.APIKey != "" || KeyOptional(c.cfg.Format, c.cfg.BaseURL))
}

func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Status{
		Configured:  c.Configured(),
		Provider:    c.cfg.Format,
		Format:      c.cfg.Format,
		Model:       c.cfg.Model,
		MaxCalls:    c.maxCalls,
		MaxTokens:   c.maxTokens,
		CallsUsed:   c.calls,
		TokensUsed:  c.tokens,
		HasAPIKey:   c.cfg.APIKey != "",
		KeyOptional: KeyOptional(c.cfg.Format, c.cfg.BaseURL),
		Fallbacks:   len(c.fallbacks),
	}
	if c.Configured() {
		s.BaseURL = c.cfg.BaseURL
	}
	return s
}

type chatRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type anthropicResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type responsesResponse struct {
	Model      string `json:"model"`
	OutputText string `json:"output_text"`
	Output     []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type ollamaResponse struct {
	Model   string `json:"model"`
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	Response        string `json:"response"`
	PromptEvalCount int    `json:"prompt_eval_count"`
	EvalCount       int    `json:"eval_count"`
	Error           string `json:"error"`
}

func endpoint(base, suffix, fullSuffix string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, fullSuffix) {
		return base
	}
	return base + suffix
}

// Complete performs one bounded provider call. Every attempt counts against
// the call budget and records a provider_usage row when a recorder is attached.
// If the active connection fails, Flagstone tries each configured fallback in
// order without exceeding the run's shared call/token budget.
func (c *Client) Complete(ctx context.Context, prompt string, maxTokens int) (Result, error) {
	if !c.Configured() {
		return Result{}, ErrNotConfigured
	}
	if maxTokens <= 0 {
		maxTokens = 256
	}
	if c.cfg.MaxOutputTokens > 0 && maxTokens > c.cfg.MaxOutputTokens {
		maxTokens = c.cfg.MaxOutputTokens
	}
	candidates := append([]Config{c.cfg}, c.fallbacks...)
	var lastErr error
	attempts := 0
retryLoop:
	for round := 0; round <= providerRetryRounds; round++ {
		for i, cfg := range candidates {
			if i > 0 && !fallbackEligible(ctx, lastErr) {
				break
			}
			if i > 0 && !configConfigured(cfg) {
				continue
			}
			c.mu.Lock()
			if c.calls >= c.maxCalls || c.tokens >= c.maxTokens {
				c.mu.Unlock()
				if lastErr != nil {
					return Result{}, lastErr
				}
				return Result{}, ErrBudgetExceeded
			}
			c.calls++
			c.mu.Unlock()
			attempts++
			// Each candidate uses its own format and headers. The outer client
			// keeps the real run budget and aggregates tokens across fallbacks.
			res, err := c.completeAttempt(ctx, cfg, prompt, maxTokens)
			if err != nil {
				lastErr = err
				if ctx.Err() != nil {
					break
				}
				continue
			}
			if res.TotalTokens < 0 {
				res.TotalTokens = 0
			}
			c.mu.Lock()
			c.tokens += res.TotalTokens
			callsUsed, tokensUsed := c.calls, c.tokens
			c.mu.Unlock()
			if res.Model == "" {
				res.Model = cfg.Model
			}
			res.CallsUsed = callsUsed
			res.TokensUsed = tokensUsed
			return res, nil
		}
		if ctx.Err() != nil || round == providerRetryRounds || !retryableProviderError(lastErr) {
			break
		}
		c.mu.Lock()
		canRetry := c.calls < c.maxCalls && c.tokens < c.maxTokens
		c.mu.Unlock()
		if !canRetry {
			break
		}
		backoff := providerRetryBackoff << round
		var he *httpStatusError
		if errors.As(lastErr, &he) && he.retryAfterSet {
			backoff = he.retryAfter
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
		if backoff <= 0 {
			backoff = time.Millisecond
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			break retryLoop
		case <-timer.C:
		}
	}
	if lastErr != nil {
		if attempts > 1 {
			return Result{}, fmt.Errorf("all %d model call attempt(s) failed; last error: %w", attempts, lastErr)
		}
		return Result{}, lastErr
	}
	return Result{}, ErrBudgetExceeded
}

// retryableProviderError reports whether another call after a short backoff
// can succeed: rate limits, server errors, empty replies, and transport errors
// are retried within the call budget. Auth and other client errors are not.
func retryableProviderError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrEmptyCompletion) {
		return true
	}
	var he *httpStatusError
	if errors.As(err, &he) {
		return he.status == http.StatusTooManyRequests || he.status >= 500
	}
	var ue *url.Error
	return errors.As(err, &ue)
}

func (c *Client) completeAttempt(ctx context.Context, cfg Config, prompt string, maxTokens int) (Result, error) {
	sub := NewFromConfig(cfg, 1, 1<<30, c.recorder)
	sub.http = c.http
	record := func(tokens int, ok bool, errMsg string) {
		if c.recorder != nil {
			_ = c.recorder.RecordProviderUsage(ctx, cfg.Format, cfg.Model, tokens, ok, errMsg)
		}
	}
	content, model, tokens, err := sub.completeOnce(ctx, prompt, maxTokens)
	if err != nil {
		record(0, false, err.Error())
		return Result{}, err
	}
	if strings.TrimSpace(content) == "" {
		record(tokens, false, ErrEmptyCompletion.Error())
		return Result{}, ErrEmptyCompletion
	}
	if tokens < 0 {
		tokens = 0
	}
	record(tokens, true, "")
	if model == "" {
		model = cfg.Model
	}
	return Result{Content: content, TotalTokens: tokens, Model: model}, nil
}

func fallbackEligible(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, ErrNotConfigured) {
		return false
	}
	return true
}

func (c *Client) completeOnce(ctx context.Context, prompt string, maxTokens int) (string, string, int, error) {
	switch c.cfg.Format {
	case FormatAnthropic:
		return c.completeAnthropic(ctx, prompt, maxTokens)
	case FormatOpenAIResponses:
		return c.completeResponses(ctx, prompt, maxTokens)
	case FormatOllama:
		return c.completeOllama(ctx, prompt, maxTokens)
	default:
		return c.completeOpenAI(ctx, prompt, maxTokens)
	}
}

func (c *Client) doJSON(ctx context.Context, method, target string, headers map[string]string, payload any, limit int64) ([]byte, int, time.Duration, bool, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, 0, false, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, 0, 0, false, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, 0, false, fmt.Errorf("provider request failed: %w", err)
	}
	defer resp.Body.Close()
	retryAfter, retryAfterSet := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, resp.StatusCode, retryAfter, retryAfterSet, fmt.Errorf("read provider response: %w", err)
	}
	return raw, resp.StatusCode, retryAfter, retryAfterSet, nil
}

// parseRetryAfter reads the Retry-After header as seconds or an HTTP date.
func parseRetryAfter(raw string, now time.Time) (time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs < 0 {
			secs = 0
		}
		return time.Duration(secs) * time.Second, true
	}
	if when, err := http.ParseTime(raw); err == nil {
		d := when.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func httpError(status int, raw []byte, retryAfter time.Duration, retryAfterSet bool) error {
	msg := fmt.Sprintf("provider returned HTTP %d", status)
	var generic struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &generic) == nil {
		var obj struct {
			Message string `json:"message"`
		}
		var str string
		switch {
		case len(generic.Error) > 0 && json.Unmarshal(generic.Error, &obj) == nil && obj.Message != "":
			msg += ": " + obj.Message
		case len(generic.Error) > 0 && json.Unmarshal(generic.Error, &str) == nil && str != "":
			msg += ": " + str
		case generic.Message != "":
			msg += ": " + generic.Message
		}
	}
	return &httpStatusError{status: status, msg: msg, retryAfter: retryAfter, retryAfterSet: retryAfterSet}
}

func (c *Client) completeOpenAI(ctx context.Context, prompt string, maxTokens int) (string, string, int, error) {
	url := endpoint(c.cfg.BaseURL, "/chat/completions", "/chat/completions")
	body := chatRequest{
		Model:     c.cfg.Model,
		Messages:  []chatMessage{{Role: "user", Content: prompt}},
		MaxTokens: maxTokens,
	}
	headers := map[string]string{}
	if c.cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + c.cfg.APIKey
	}
	raw, status, retryAfter, retrySet, err := c.doJSON(ctx, http.MethodPost, url, headers, body, 2<<20)
	if err != nil {
		return "", "", 0, err
	}
	if status < 200 || status >= 300 {
		return "", "", 0, httpError(status, raw, retryAfter, retrySet)
	}
	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", 0, fmt.Errorf("decode provider response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", "", parsed.Usage.TotalTokens, errors.New("provider error: " + parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return "", parsed.Model, parsed.Usage.TotalTokens, nil
	}
	return parsed.Choices[0].Message.Content, parsed.Model, parsed.Usage.TotalTokens, nil
}

func (c *Client) completeAnthropic(ctx context.Context, prompt string, maxTokens int) (string, string, int, error) {
	base := strings.TrimRight(c.cfg.BaseURL, "/")
	url := base + "/v1/messages"
	if strings.HasSuffix(base, "/v1") {
		url = base + "/messages"
	} else if strings.HasSuffix(base, "/v1/messages") || strings.HasSuffix(base, "/messages") {
		url = base
	}
	if maxTokens < 1 {
		maxTokens = 1024
	}
	body := map[string]any{
		"model":      c.cfg.Model,
		"max_tokens": maxTokens,
		"messages":   []chatMessage{{Role: "user", Content: prompt}},
	}
	headers := map[string]string{
		"anthropic-version": "2023-06-01",
	}
	if c.cfg.APIKey != "" {
		headers["x-api-key"] = c.cfg.APIKey
	}
	raw, status, retryAfter, retrySet, err := c.doJSON(ctx, http.MethodPost, url, headers, body, 2<<20)
	if err != nil {
		return "", "", 0, err
	}
	if status < 200 || status >= 300 {
		return "", "", 0, httpError(status, raw, retryAfter, retrySet)
	}
	var parsed anthropicResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", 0, fmt.Errorf("decode provider response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", "", parsed.Usage.InputTokens + parsed.Usage.OutputTokens, errors.New("provider error: " + parsed.Error.Message)
	}
	var b strings.Builder
	for _, block := range parsed.Content {
		if block.Type == "" || block.Type == "text" {
			b.WriteString(block.Text)
		}
	}
	return b.String(), parsed.Model, parsed.Usage.InputTokens + parsed.Usage.OutputTokens, nil
}

func (c *Client) completeResponses(ctx context.Context, prompt string, maxTokens int) (string, string, int, error) {
	url := endpoint(c.cfg.BaseURL, "/responses", "/responses")
	body := map[string]any{
		"model":             c.cfg.Model,
		"input":             prompt,
		"max_output_tokens": maxTokens,
	}
	headers := map[string]string{}
	if c.cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + c.cfg.APIKey
	}
	raw, status, retryAfter, retrySet, err := c.doJSON(ctx, http.MethodPost, url, headers, body, 2<<20)
	if err != nil {
		return "", "", 0, err
	}
	if status < 200 || status >= 300 {
		return "", "", 0, httpError(status, raw, retryAfter, retrySet)
	}
	var parsed responsesResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", 0, fmt.Errorf("decode provider response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", "", parsed.Usage.TotalTokens, errors.New("provider error: " + parsed.Error.Message)
	}
	tokens := parsed.Usage.TotalTokens
	if tokens == 0 {
		tokens = parsed.Usage.InputTokens + parsed.Usage.OutputTokens
	}
	text := parsed.OutputText
	if strings.TrimSpace(text) == "" {
		var b strings.Builder
		for _, item := range parsed.Output {
			for _, block := range item.Content {
				if block.Type == "" || block.Type == "output_text" || block.Type == "text" {
					b.WriteString(block.Text)
				}
			}
		}
		text = b.String()
	}
	return text, parsed.Model, tokens, nil
}

func (c *Client) completeOllama(ctx context.Context, prompt string, maxTokens int) (string, string, int, error) {
	base := strings.TrimRight(c.cfg.BaseURL, "/")
	base = strings.TrimSuffix(base, "/v1")
	url := base + "/api/chat"
	if strings.HasSuffix(c.cfg.BaseURL, "/api/chat") {
		url = c.cfg.BaseURL
	}
	body := map[string]any{
		"model":    c.cfg.Model,
		"messages": []chatMessage{{Role: "user", Content: prompt}},
		"stream":   false,
		"options":  map[string]any{"num_predict": maxTokens},
	}
	headers := map[string]string{}
	if c.cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + c.cfg.APIKey
	}
	raw, status, retryAfter, retrySet, err := c.doJSON(ctx, http.MethodPost, url, headers, body, 2<<20)
	if err != nil {
		return "", "", 0, err
	}
	if status < 200 || status >= 300 {
		return "", "", 0, httpError(status, raw, retryAfter, retrySet)
	}
	var parsed ollamaResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", 0, fmt.Errorf("decode provider response: %w", err)
	}
	if parsed.Error != "" {
		return "", "", parsed.PromptEvalCount + parsed.EvalCount, errors.New("provider error: " + parsed.Error)
	}
	text := parsed.Message.Content
	if text == "" {
		text = parsed.Response
	}
	return text, parsed.Model, parsed.PromptEvalCount + parsed.EvalCount, nil
}

type modelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ListModels queries the real model catalogue endpoint for a connection. It is
// bounded and deduplicated; failures are returned as-is rather than masked.
func ListModels(ctx context.Context, cfg Config) ([]string, error) {
	c := NewFromConfig(cfg, 1, 1024, nil)
	if c.cfg.BaseURL == "" || (c.cfg.APIKey == "" && !KeyOptional(c.cfg.Format, c.cfg.BaseURL)) {
		return nil, ErrNotConfigured
	}
	var target string
	headers := map[string]string{}
	switch c.cfg.Format {
	case FormatAnthropic:
		base := strings.TrimRight(c.cfg.BaseURL, "/")
		if strings.HasSuffix(base, "/v1") {
			target = base + "/models?limit=1000"
		} else if strings.Contains(base, "/v1/models") {
			target = base
		} else {
			target = base + "/v1/models?limit=1000"
		}
		headers["anthropic-version"] = "2023-06-01"
		if c.cfg.APIKey != "" {
			headers["x-api-key"] = c.cfg.APIKey
		}
	case FormatOllama:
		base := strings.TrimRight(c.cfg.BaseURL, "/")
		base = strings.TrimSuffix(base, "/v1")
		target = base + "/api/tags"
		if strings.HasSuffix(c.cfg.BaseURL, "/api/tags") {
			target = c.cfg.BaseURL
		}
		if c.cfg.APIKey != "" {
			headers["Authorization"] = "Bearer " + c.cfg.APIKey
		}
	default:
		target = endpoint(c.cfg.BaseURL, "/models", "/models")
		if c.cfg.APIKey != "" {
			headers["Authorization"] = "Bearer " + c.cfg.APIKey
		}
	}
	raw, status, retryAfter, retrySet, err := c.doJSON(ctx, http.MethodGet, target, headers, nil, 4<<20)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, httpError(status, raw, retryAfter, retrySet)
	}
	var parsed modelsResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode model list: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, errors.New("provider error: " + parsed.Error.Message)
	}
	seen := map[string]struct{}{}
	out := []string{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	for _, m := range parsed.Data {
		add(m.ID)
	}
	for _, m := range parsed.Models {
		if m.Name != "" {
			add(m.Name)
		} else {
			add(m.Model)
		}
	}
	sort.Strings(out)
	if len(out) > 500 {
		out = out[:500]
	}
	return out, nil
}
