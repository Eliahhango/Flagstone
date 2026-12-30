package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
)

// KindCustom is a configurable adapter for CTF platforms that expose an HTTP
// form login and a JSON challenge API. The adapter config describes endpoints
// and field names so new platforms do not need a code change.
const KindCustom = "custom"

// AdapterConfig is stored as JSON in platforms.config for custom platforms.
type AdapterConfig struct {
	LoginPath            string            `json:"login_path,omitempty"`
	LoginMethod          string            `json:"login_method,omitempty"`
	LoginFailureContains string            `json:"login_failure_contains,omitempty"`
	LoginTokenField      string            `json:"login_token_field,omitempty"`
	LoginExtra           map[string]string `json:"login_extra,omitempty"`
	UsernameField        string            `json:"username_field,omitempty"`
	PasswordField        string            `json:"password_field,omitempty"`
	CSRFField            string            `json:"csrf_field,omitempty"`
	CSRFHeader           string            `json:"csrf_header,omitempty"`
	TokenHeader          string            `json:"token_header,omitempty"`
	TokenPrefix          string            `json:"token_prefix"`
	ChallengesPath       string            `json:"challenges_path,omitempty"`
	ChallengesMeth       string            `json:"challenges_method,omitempty"`
	ItemsPath            string            `json:"items_path,omitempty"`

	ChallengeDetailPath string `json:"challenge_detail_path,omitempty"`
	IDField             string `json:"id_field,omitempty"`
	TitleField          string `json:"title_field,omitempty"`
	CategoryField       string `json:"category_field,omitempty"`
	DifficultyField     string `json:"difficulty_field,omitempty"`
	DescriptionField    string `json:"description_field,omitempty"`
	ValueField          string `json:"value_field,omitempty"`
	ConnectionField     string `json:"connection_info_field,omitempty"`
	FilesField          string `json:"files_field,omitempty"`
	SolvedField         string `json:"solved_field,omitempty"`
	RemoteURLField      string `json:"remote_url_field,omitempty"`

	SubmitPath          string `json:"submit_path,omitempty"`
	SubmitMethod        string `json:"submit_method,omitempty"`
	SubmitFormat        string `json:"submit_format,omitempty"`
	SubmitIDField       string `json:"submit_id_field,omitempty"`
	SubmitIDNumeric     bool   `json:"submit_id_numeric,omitempty"`
	SubmitFlagField     string `json:"submit_flag_field,omitempty"`
	SubmitSuccessField  string `json:"submit_success_field,omitempty"`
	SubmitSuccessValue  string `json:"submit_success_value,omitempty"`
	SubmitSuccessSubstr string `json:"submit_success_contains,omitempty"`
	SubmitFailureSubstr string `json:"submit_failure_contains,omitempty"`
}

var (
	configFieldRe = regexp.MustCompile(`^[A-Za-z0-9_.\[\]-]{1,160}$`)
	configPathRe  = regexp.MustCompile(`^/[A-Za-z0-9_./{}?=&:%+\-]{0,499}$`)
)

func validateAdapterPath(name, value string, allowID bool) error {
	if value == "" {
		return nil
	}
	if !configPathRe.MatchString(value) || strings.Contains(value, "..") || strings.Contains(value, "//") {
		return fmt.Errorf("%s must be a relative path beginning with / (no host, .., or double slash)", name)
	}
	cleaned := strings.ReplaceAll(value, "{id}", "")
	if strings.ContainsAny(cleaned, "{}") {
		return fmt.Errorf("%s has an unsupported template placeholder", name)
	}
	if strings.Contains(value, "{id}") && !allowID {
		return fmt.Errorf("%s does not support {id}", name)
	}
	return nil
}

func validateAdapterField(name, value string) error {
	if value != "" && !configFieldRe.MatchString(value) {
		return fmt.Errorf("%s must be a JSON field name or dotted path", name)
	}
	return nil
}

// ParseAdapterConfig validates and normalizes a custom adapter config.
func ParseAdapterConfig(raw json.RawMessage) (AdapterConfig, json.RawMessage, error) {
	var cfg AdapterConfig
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" || string(bytes.TrimSpace(raw)) == "{}" {
		return cfg, nil, errors.New("custom platforms require a config JSON object with challenges_path and submit_path")
	}
	if len(raw) > 32<<10 {
		return cfg, nil, errors.New("platform config exceeds 32768 bytes")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, nil, fmt.Errorf("invalid platform config: %w", err)
	}
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &rawFields)
	_, tokenPrefixSpecified := rawFields["token_prefix"]
	if cfg.LoginPath == "" {
		cfg.LoginPath = "/login"
	}
	cfg.LoginMethod = strings.ToLower(strings.TrimSpace(cfg.LoginMethod))
	if cfg.LoginMethod == "" {
		cfg.LoginMethod = "form"
	}
	if cfg.LoginMethod != "form" && cfg.LoginMethod != "json" {
		return cfg, nil, errors.New("login_method must be form or json")
	}
	if cfg.UsernameField == "" {
		cfg.UsernameField = "username"
	}
	if cfg.PasswordField == "" {
		cfg.PasswordField = "password"
	}
	if cfg.TokenHeader == "" {
		cfg.TokenHeader = "Authorization"
	}
	if cfg.TokenPrefix == "" && !tokenPrefixSpecified {
		cfg.TokenPrefix = "Bearer "
	}
	if cfg.ChallengesMeth == "" {
		cfg.ChallengesMeth = http.MethodGet
	}
	cfg.ChallengesMeth = strings.ToUpper(strings.TrimSpace(cfg.ChallengesMeth))
	if cfg.ChallengesMeth != http.MethodGet && cfg.ChallengesMeth != http.MethodPost {
		return cfg, nil, errors.New("challenges_method must be GET or POST")
	}
	if cfg.SubmitFlagField == "" {
		cfg.SubmitFlagField = "flag"
	}
	if cfg.SubmitMethod == "" {
		cfg.SubmitMethod = http.MethodPost
	}
	cfg.SubmitMethod = strings.ToUpper(strings.TrimSpace(cfg.SubmitMethod))
	if cfg.SubmitMethod != http.MethodPost && cfg.SubmitMethod != http.MethodPut && cfg.SubmitMethod != http.MethodPatch {
		return cfg, nil, errors.New("submit_method must be POST, PUT, or PATCH")
	}
	cfg.SubmitFormat = strings.ToLower(strings.TrimSpace(cfg.SubmitFormat))
	if cfg.SubmitFormat == "" {
		cfg.SubmitFormat = "json"
	}
	if cfg.SubmitFormat != "json" && cfg.SubmitFormat != "form" {
		return cfg, nil, errors.New("submit_format must be json or form")
	}
	if cfg.SubmitFormat == "form" && cfg.SubmitMethod != http.MethodPost {
		return cfg, nil, errors.New("submit_format=form requires submit_method=POST")
	}
	paths := []struct {
		name, value string
		allowID     bool
	}{
		{"login_path", cfg.LoginPath, false},
		{"challenges_path", cfg.ChallengesPath, false},
		{"challenge_detail_path", cfg.ChallengeDetailPath, true},
		{"submit_path", cfg.SubmitPath, true},
	}
	for _, p := range paths {
		if err := validateAdapterPath(p.name, p.value, p.allowID); err != nil {
			return cfg, nil, err
		}
	}
	if cfg.ChallengesPath == "" {
		return cfg, nil, errors.New("config.challenges_path is required")
	}
	if cfg.SubmitPath == "" {
		return cfg, nil, errors.New("config.submit_path is required")
	}
	fields := []struct{ name, value string }{
		{"username_field", cfg.UsernameField}, {"password_field", cfg.PasswordField},
		{"csrf_field", cfg.CSRFField}, {"items_path", cfg.ItemsPath},
		{"id_field", cfg.IDField}, {"title_field", cfg.TitleField}, {"category_field", cfg.CategoryField},
		{"difficulty_field", cfg.DifficultyField}, {"description_field", cfg.DescriptionField},
		{"value_field", cfg.ValueField}, {"connection_info_field", cfg.ConnectionField},
		{"files_field", cfg.FilesField}, {"solved_field", cfg.SolvedField},
		{"remote_url_field", cfg.RemoteURLField}, {"login_token_field", cfg.LoginTokenField},
		{"submit_id_field", cfg.SubmitIDField},
		{"submit_flag_field", cfg.SubmitFlagField}, {"submit_success_field", cfg.SubmitSuccessField},
	}
	for _, f := range fields {
		if err := validateAdapterField(f.name, f.value); err != nil {
			return cfg, nil, err
		}
	}
	for name, val := range map[string]string{
		"csrf_header": cfg.CSRFHeader, "token_header": cfg.TokenHeader,
	} {
		if strings.ContainsAny(val, "\r\n") || len(val) > 80 {
			return cfg, nil, fmt.Errorf("%s is invalid", name)
		}
	}
	if strings.ContainsAny(cfg.TokenPrefix, "\r\n") || len(cfg.TokenPrefix) > 40 {
		return cfg, nil, errors.New("token_prefix is invalid")
	}
	if len(cfg.SubmitSuccessValue) > 120 || len(cfg.SubmitSuccessSubstr) > 300 || len(cfg.SubmitFailureSubstr) > 300 || len(cfg.LoginFailureContains) > 300 {
		return cfg, nil, errors.New("match strings are too long")
	}
	if len(cfg.LoginExtra) > 20 {
		return cfg, nil, errors.New("login_extra allows at most 20 fields")
	}
	for k, v := range cfg.LoginExtra {
		if !configFieldRe.MatchString(k) || len(k) > 80 {
			return cfg, nil, fmt.Errorf("login_extra field %q is invalid", k)
		}
		if len(v) > 500 || strings.ContainsAny(v, "\r\n\x00") {
			return cfg, nil, fmt.Errorf("login_extra field %q has an invalid value", k)
		}
	}
	normalized, err := json.Marshal(cfg)
	if err != nil {
		return cfg, nil, err
	}
	return cfg, normalized, nil
}

func jsonPathGet(v any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return v, true
	}
	cur := v
	for _, part := range strings.Split(path, ".") {
		if part == "" {
			continue
		}
		switch t := cur.(type) {
		case map[string]any:
			next, ok := t[part]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(t) {
				return nil, false
			}
			cur = t[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func configField(m map[string]any, configured string, defaults ...string) (any, bool) {
	if configured != "" {
		return jsonPathGet(m, configured)
	}
	for _, d := range defaults {
		if v, ok := jsonPathGet(m, d); ok {
			return v, true
		}
	}
	return nil, false
}

func jsonStringValue(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func jsonIntValue(v any) int {
	switch t := v.(type) {
	case json.Number:
		n, _ := strconv.Atoi(t.String())
		return n
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	default:
		return 0
	}
}

func jsonBoolValue(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "1" || s == "yes" || s == "solved"
	case json.Number:
		n, _ := t.Int64()
		return n != 0
	case float64:
		return t != 0
	default:
		return false
	}
}

func decodeJSONValue(raw []byte) (any, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func (c *client) customChallengeRows(raw []byte, cfg AdapterConfig) ([]map[string]any, error) {
	v, err := decodeJSONValue(raw)
	if err != nil {
		return nil, errors.New("custom platform response is not valid JSON")
	}
	if cfg.ItemsPath != "" {
		next, ok := jsonPathGet(v, cfg.ItemsPath)
		if !ok {
			return nil, fmt.Errorf("custom platform response has no items at %q", cfg.ItemsPath)
		}
		v = next
	}
	rowsAny, ok := v.([]any)
	if !ok {
		for _, guess := range []string{"data.challenges", "data.challs", "data.items", "data.results", "data", "challenges", "challs", "items", "results"} {
			if next, found := jsonPathGet(v, guess); found {
				if arr, isArr := next.([]any); isArr {
					rowsAny = arr
					ok = true
					break
				}
			}
		}
	}
	if !ok {
		return nil, errors.New("custom platform challenge list has an unexpected shape")
	}
	out := make([]map[string]any, 0, len(rowsAny))
	for _, item := range rowsAny {
		if m, isMap := item.(map[string]any); isMap {
			out = append(out, m)
		}
	}
	return out, nil
}

func (c *client) customToChallenge(m map[string]any, cfg AdapterConfig) Challenge {
	return c.customToChallengeWithID(m, cfg, "")
}

func (c *client) customToChallengeWithID(m map[string]any, cfg AdapterConfig, fallbackID string) Challenge {
	get := func(configured string, defaults ...string) (any, bool) {
		return configField(m, configured, defaults...)
	}
	val, _ := get(cfg.IDField, "id", "challenge_id")
	id := jsonStringValue(val)
	if id == "" {
		id = fallbackID
	}
	if id == "" {
		return Challenge{}
	}
	titleVal, _ := get(cfg.TitleField, "name", "title", "challenge_name")
	catVal, _ := get(cfg.CategoryField, "category")
	diffVal, _ := get(cfg.DifficultyField, "difficulty")
	descVal, _ := get(cfg.DescriptionField, "description")
	valueVal, _ := get(cfg.ValueField, "value", "points", "score")
	connVal, _ := get(cfg.ConnectionField, "connection_info", "connection", "connection_string")
	solvedVal, _ := get(cfg.SolvedField, "solved", "solved_by_me", "is_solved")
	urlVal, _ := get(cfg.RemoteURLField, "remote_url", "url")
	filesVal, _ := get(cfg.FilesField, "files", "attachments")

	desc := jsonStringValue(descVal)
	if strings.Contains(desc, "<") {
		desc = htmlToText(desc)
	}
	difficulty := strings.ToLower(jsonStringValue(diffVal))
	if difficulty == "" {
		difficulty = "easy"
	}
	switch difficulty {
	case "easy", "medium", "hard", "insane":
	default:
		difficulty = "easy"
	}
	files := []db.PlatformFile{}
	if filesVal != nil {
		if rawFiles, err := json.Marshal(filesVal); err == nil {
			files = parseFileList(rawFiles, c.base)
		}
	}
	remoteURL := jsonStringValue(urlVal)
	if remoteURL == "" {
		remoteURL = c.base.String() + "/challenges#" + id
	}
	ch := Challenge{
		RemoteID: id, Title: jsonStringValue(titleVal), Category: defaultCategory(jsonStringValue(catVal)),
		Difficulty: difficulty, Description: desc, Value: jsonIntValue(valueVal),
		RemoteURL: remoteURL, ConnectionInfo: jsonStringValue(connVal),
		Solved: jsonBoolValue(solvedVal), Files: files,
	}
	ch.normalize(c.base)
	return ch
}

func (c *client) customChallenges(ctx context.Context) ([]Challenge, error) {
	cfg := *c.custom
	var payload any
	if cfg.ChallengesMeth == http.MethodPost {
		payload = map[string]any{}
	}
	status, raw, err := c.jsonRequest(ctx, cfg.ChallengesMeth, cfg.ChallengesPath, payload, 8<<20)
	if err != nil {
		return nil, err
	}
	if err := authStatusError(status, "challenge list"); err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("custom platform challenge list returned HTTP %d", status)
	}
	rows, err := c.customChallengeRows(raw, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]Challenge, 0, len(rows))
	for _, row := range rows {
		ch := c.customToChallenge(row, cfg)
		if ch.RemoteID == "" {
			continue
		}
		out = append(out, ch)
	}
	return out, nil
}

func (c *client) customChallenge(ctx context.Context, remoteID string) (Challenge, error) {
	cfg := *c.custom
	if cfg.ChallengeDetailPath != "" {
		path := strings.ReplaceAll(cfg.ChallengeDetailPath, "{id}", url.PathEscape(remoteID))
		status, raw, err := c.jsonRequest(ctx, http.MethodGet, path, nil, 8<<20)
		if err != nil {
			return Challenge{}, err
		}
		if err := authStatusError(status, "challenge detail"); err != nil {
			return Challenge{}, err
		}
		if status == http.StatusNotFound {
			return Challenge{}, ErrRemoteNotFnd
		}
		if status >= 200 && status < 300 {
			v, derr := decodeJSONValue(raw)
			if derr == nil {
				if m, ok := v.(map[string]any); ok {
					if data, has := jsonPathGet(m, "data"); has {
						if dm, isMap := data.(map[string]any); isMap {
							m = dm
						}
					}
					ch := c.customToChallengeWithID(m, cfg, remoteID)
					ch.Raw = raw
					return ch, nil
				}
			}
		}
	}
	list, err := c.customChallenges(ctx)
	if err != nil {
		return Challenge{}, err
	}
	for _, ch := range list {
		if ch.RemoteID == remoteID {
			return ch, nil
		}
	}
	return Challenge{}, ErrRemoteNotFnd
}

func (c *client) customLogin(ctx context.Context, cred Credentials) error {
	cfg := *c.custom
	if cred.AuthMode == AuthToken {
		c.token = strings.TrimSpace(cred.Secret)
		if c.token == "" {
			return errors.New("API token is required")
		}
		if cfg.CSRFHeader != "" {
			c.nonce = c.customNonce(ctx)
		}
		if _, err := c.customChallenges(ctx); err != nil {
			if errors.Is(err, ErrAuth) {
				return err
			}
			return fmt.Errorf("%w: custom platform rejected the token: %v", ErrAuth, err)
		}
		return nil
	}
	if cfg.LoginMethod == "json" {
		return c.customLoginJSON(ctx, cred, cfg)
	}
	var loginPage string
	status, _, raw, err := c.request(ctx, http.MethodGet, cfg.LoginPath, nil, nil, "", 1<<20)
	if err != nil {
		return err
	}
	switch {
	case status >= 200 && status < 300:
		loginPage = string(raw)
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		// Some endpoints only expose the POST handler; try it without a token.
	default:
		return fmt.Errorf("custom platform login page returned HTTP %d", status)
	}
	csrfField, nonce := extractLoginCSRF(loginPage, cfg.CSRFField)
	form := url.Values{}
	form.Set(cfg.UsernameField, strings.TrimSpace(cred.Username))
	form.Set(cfg.PasswordField, cred.Secret)
	for k, v := range cfg.LoginExtra {
		form.Set(k, v)
	}
	if nonce != "" {
		if csrfField != "" {
			form.Set(csrfField, nonce)
		}
		if cfg.CSRFHeader != "" {
			c.nonce = nonce
		}
	}
	loginClient := *c.hc
	loginClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	reqURL, err := c.resolve(cfg.LoginPath)
	if err != nil {
		return err
	}
	postReq, err := newFormRequest(ctx, reqURL.String(), form)
	if err != nil {
		return err
	}
	if cfg.CSRFHeader != "" && c.nonce != "" {
		postReq.Header.Set(cfg.CSRFHeader, c.nonce)
	}
	if c.token != "" {
		postReq.Header.Set(cfg.TokenHeader, cfg.TokenPrefix+c.token)
	}
	resp, err := loginClient.Do(postReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := limitBytes(resp.Body, 64<<10)
	if cfg.LoginFailureContains != "" && strings.Contains(strings.ToLower(string(body)), strings.ToLower(cfg.LoginFailureContains)) {
		return fmt.Errorf("%w: custom platform rejected the username or password", ErrAuth)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: custom platform login returned HTTP %d", ErrAuth, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther || resp.StatusCode == http.StatusTemporaryRedirect {
		loc := strings.ToLower(resp.Header.Get("Location"))
		if strings.Contains(loc, "login") || strings.Contains(loc, "error") {
			return fmt.Errorf("%w: custom platform rejected the username or password", ErrAuth)
		}
	} else if resp.StatusCode >= 400 {
		return fmt.Errorf("%w: custom platform login returned HTTP %d", ErrAuth, resp.StatusCode)
	}
	if cfg.LoginTokenField != "" {
		if err := c.applyLoginToken(body, cfg); err != nil {
			return err
		}
	}
	if _, err := c.customChallenges(ctx); err != nil {
		if errors.Is(err, ErrAuth) {
			return err
		}
		return fmt.Errorf("%w: login did not produce an authorized challenge list: %v", ErrAuth, err)
	}
	return nil
}

func (c *client) customLoginJSON(ctx context.Context, cred Credentials, cfg AdapterConfig) error {
	payload := map[string]any{
		cfg.UsernameField: strings.TrimSpace(cred.Username),
		cfg.PasswordField: cred.Secret,
	}
	for k, v := range cfg.LoginExtra {
		payload[k] = v
	}
	if cfg.CSRFHeader != "" || cfg.CSRFField != "" {
		if status, _, raw, err := c.request(ctx, http.MethodGet, cfg.LoginPath, nil, nil, "", 1<<20); err == nil && status >= 200 && status < 300 {
			field, nonce := extractLoginCSRF(string(raw), cfg.CSRFField)
			if nonce != "" {
				if cfg.CSRFField != "" {
					field = cfg.CSRFField
				}
				if field != "" {
					payload[field] = nonce
				}
				if cfg.CSRFHeader != "" {
					c.nonce = nonce
				}
			}
		}
	}
	status, raw, err := c.jsonRequest(ctx, http.MethodPost, cfg.LoginPath, payload, 1<<20)
	if err != nil {
		return err
	}
	body := string(raw)
	if cfg.LoginFailureContains != "" && strings.Contains(strings.ToLower(body), strings.ToLower(cfg.LoginFailureContains)) {
		return fmt.Errorf("%w: custom platform rejected the username or password", ErrAuth)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: custom platform login returned HTTP %d", ErrAuth, status)
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("%w: custom platform login returned HTTP %d", ErrAuth, status)
	}
	if cfg.LoginTokenField != "" {
		if err := c.applyLoginToken(raw, cfg); err != nil {
			return err
		}
	}
	if _, err := c.customChallenges(ctx); err != nil {
		if errors.Is(err, ErrAuth) {
			return err
		}
		return fmt.Errorf("%w: login did not produce an authorized challenge list: %v", ErrAuth, err)
	}
	return nil
}

func (c *client) applyLoginToken(raw []byte, cfg AdapterConfig) error {
	v, err := decodeJSONValue(raw)
	if err != nil {
		return fmt.Errorf("%w: login response is not valid JSON and has no %q token field", ErrAuth, cfg.LoginTokenField)
	}
	got, ok := jsonPathGet(v, cfg.LoginTokenField)
	if !ok {
		if data, has := jsonPathGet(v, "data"); has {
			got, ok = jsonPathGet(data, cfg.LoginTokenField)
		}
	}
	token := jsonStringValue(got)
	if !ok || token == "" {
		return fmt.Errorf("%w: login response did not include token field %q", ErrAuth, cfg.LoginTokenField)
	}
	c.token = token
	return nil
}

func (c *client) customNonce(ctx context.Context) string {
	if c.custom == nil || c.custom.CSRFHeader == "" {
		return ""
	}
	status, _, raw, err := c.request(ctx, http.MethodGet, c.custom.LoginPath, nil, nil, "", 1<<20)
	if err == nil && status >= 200 && status < 300 {
		_, nonce := extractLoginCSRF(string(raw), c.custom.CSRFField)
		return nonce
	}
	return ""
}

func (c *client) customAttempt(ctx context.Context, remoteID, flag string) (bool, error) {
	cfg := *c.custom
	path := strings.ReplaceAll(cfg.SubmitPath, "{id}", url.PathEscape(remoteID))
	payload := map[string]any{cfg.SubmitFlagField: flag}
	form := url.Values{cfg.SubmitFlagField: []string{flag}}
	if cfg.SubmitIDField != "" {
		if cfg.SubmitIDNumeric {
			n, err := strconv.Atoi(strings.TrimSpace(remoteID))
			if err != nil {
				return false, errors.New("custom platform submit_id_numeric requires a numeric remote id")
			}
			payload[cfg.SubmitIDField] = n
			form.Set(cfg.SubmitIDField, strconv.Itoa(n))
		} else {
			payload[cfg.SubmitIDField] = remoteID
			form.Set(cfg.SubmitIDField, remoteID)
		}
	}
	var status int
	var raw []byte
	var err error
	if cfg.SubmitFormat == "form" {
		status, _, raw, err = c.request(ctx, cfg.SubmitMethod, path, nil, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", 1<<20)
	} else {
		status, raw, err = c.jsonRequest(ctx, cfg.SubmitMethod, path, payload, 1<<20)
	}
	if err != nil {
		return false, err
	}
	body := string(raw)
	if cfg.SubmitFailureSubstr != "" && strings.Contains(strings.ToLower(body), strings.ToLower(cfg.SubmitFailureSubstr)) {
		return false, nil
	}
	if err := authStatusError(status, "flag submission"); err != nil {
		return false, err
	}
	if status < 200 || status >= 300 {
		return false, fmt.Errorf("custom platform flag submission returned HTTP %d", status)
	}
	if cfg.SubmitSuccessField != "" {
		v, derr := decodeJSONValue(raw)
		if derr != nil {
			return false, errors.New("custom platform flag submission response is not valid JSON")
		}
		got, ok := jsonPathGet(v, cfg.SubmitSuccessField)
		if !ok {
			if data, has := jsonPathGet(v, "data"); has {
				got, ok = jsonPathGet(data, cfg.SubmitSuccessField)
			}
		}
		if !ok {
			return false, fmt.Errorf("custom platform flag submission response has no field %q", cfg.SubmitSuccessField)
		}
		want := strings.ToLower(strings.TrimSpace(cfg.SubmitSuccessValue))
		if want == "" {
			return jsonBoolValue(got), nil
		}
		return strings.EqualFold(jsonStringValue(got), cfg.SubmitSuccessValue), nil
	}
	if cfg.SubmitSuccessSubstr != "" {
		return strings.Contains(strings.ToLower(body), strings.ToLower(cfg.SubmitSuccessSubstr)), nil
	}
	return true, nil
}
