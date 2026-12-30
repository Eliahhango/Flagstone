package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
)

type ctfdEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Errors  []string        `json:"errors"`
}

type ctfdChallengeSummary struct {
	ID          json.RawMessage `json:"id"`
	Name        string          `json:"name"`
	Category    string          `json:"category"`
	Description string          `json:"description"`
	Value       int             `json:"value"`
	Type        string          `json:"type"`
	SolvedByMe  bool            `json:"solved_by_me"`
	Solves      json.RawMessage `json:"solves"`
}

type ctfdChallengeDetail struct {
	ID             json.RawMessage `json:"id"`
	Name           string          `json:"name"`
	Category       string          `json:"category"`
	Description    string          `json:"description"`
	Value          int             `json:"value"`
	Type           string          `json:"type"`
	ConnectionInfo string          `json:"connection_info"`
	Files          json.RawMessage `json:"files"`
	SolvedByMe     bool            `json:"solved_by_me"`
}

func rawToID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return strings.TrimSpace(str)
		}
	}
	return strings.Trim(s, `"`)
}

func (c *client) ctfdNonce(ctx context.Context) string {
	for _, p := range []string{"/challenges", "/login"} {
		status, _, raw, err := c.request(ctx, "GET", p, nil, nil, "", 1<<20)
		if err != nil {
			continue
		}
		if status >= 200 && status < 300 {
			if n := extractNonce(string(raw)); n != "" {
				return n
			}
		}
	}
	return ""
}

// login performs a CTFd token check or form login with nonce scraping.
func (c *client) login(ctx context.Context, cred Credentials) error {
	if cred.AuthMode == AuthToken {
		c.token = strings.TrimSpace(cred.Secret)
		if c.token == "" {
			return errors.New("API token is required")
		}
		status, raw, err := c.jsonRequest(ctx, "GET", "/api/v1/challenges", nil, 4<<20)
		if err != nil {
			return err
		}
		if status == 401 || status == 403 {
			return fmt.Errorf("%w: CTFd rejected the API token (HTTP %d)", ErrAuth, status)
		}
		if status < 200 || status >= 300 {
			return fmt.Errorf("CTFd returned HTTP %d during token check", status)
		}
		var env ctfdEnvelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.Success {
			return errors.New("CTFd token was rejected or the API is not CTFd-compatible")
		}
		return nil
	}

	// Password login: GET /login for a fresh nonce, then POST the form.
	status, _, raw, err := c.request(ctx, "GET", "/login", nil, nil, "", 1<<20)
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("CTFd login page returned HTTP %d", status)
	}
	nonce := extractNonce(string(raw))
	if nonce == "" {
		return errors.New("could not find the CTFd login nonce; the site may not be CTFd")
	}
	form := url.Values{}
	form.Set("name", strings.TrimSpace(cred.Username))
	form.Set("password", cred.Secret)
	form.Set("nonce", nonce)
	form.Set("_submit", "Submit")
	loginClient := *c.hc
	loginClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := c.resolve("/login")
	if err != nil {
		return err
	}
	postReq, err := newFormRequest(ctx, req.String(), form)
	if err != nil {
		return err
	}
	resp, err := loginClient.Do(postReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 302 || resp.StatusCode == 303 {
		loc := strings.ToLower(resp.Header.Get("Location"))
		if strings.Contains(loc, "/login") {
			return fmt.Errorf("%w: invalid CTFd username or password", ErrAuth)
		}
	} else if resp.StatusCode >= 400 {
		return fmt.Errorf("%w: CTFd login returned HTTP %d", ErrAuth, resp.StatusCode)
	}
	c.nonce = c.ctfdNonce(ctx)
	return nil
}

func (c *client) ctfdChallenges(ctx context.Context) ([]Challenge, error) {
	status, raw, err := c.jsonRequest(ctx, "GET", "/api/v1/challenges", nil, 4<<20)
	if err != nil {
		return nil, err
	}
	if err := authStatusError(status, "challenge list"); err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("CTFd challenge list returned HTTP %d", status)
	}
	var env ctfdEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, errors.New("CTFd challenge list is not valid JSON")
	}
	if !env.Success {
		return nil, fmt.Errorf("CTFd rejected the challenge list request: %s", strings.Join(env.Errors, "; "))
	}
	var rows []ctfdChallengeSummary
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		var wrapped struct {
			Challenges []ctfdChallengeSummary `json:"challenges"`
		}
		if err2 := json.Unmarshal(env.Data, &wrapped); err2 != nil {
			return nil, errors.New("CTFd challenge list has an unexpected shape")
		}
		rows = wrapped.Challenges
	}
	out := make([]Challenge, 0, len(rows))
	for _, row := range rows {
		id := rawToID(row.ID)
		if id == "" {
			continue
		}
		ch := Challenge{
			RemoteID:    id,
			Title:       strings.TrimSpace(row.Name),
			Category:    defaultCategory(row.Category),
			Difficulty:  "easy",
			Description: htmlToText(row.Description),
			Value:       row.Value,
			RemoteURL:   c.base.String() + "/challenges#" + id,
			Solved:      row.SolvedByMe,
			Files:       []db.PlatformFile{},
		}
		ch.normalize(c.base)
		out = append(out, ch)
	}
	return out, nil
}

func (c *client) ctfdChallenge(ctx context.Context, remoteID string) (Challenge, error) {
	status, raw, err := c.jsonRequest(ctx, "GET", "/api/v1/challenges/"+url.PathEscape(remoteID), nil, 8<<20)
	if err != nil {
		return Challenge{}, err
	}
	if err := authStatusError(status, "challenge detail"); err != nil {
		return Challenge{}, err
	}
	if status == 404 {
		return Challenge{}, ErrRemoteNotFnd
	}
	if status < 200 || status >= 300 {
		return Challenge{}, fmt.Errorf("CTFd challenge detail returned HTTP %d", status)
	}
	var env ctfdEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Challenge{}, errors.New("CTFd challenge detail is not valid JSON")
	}
	if !env.Success {
		return Challenge{}, fmt.Errorf("CTFd rejected the challenge detail request: %s", strings.Join(env.Errors, "; "))
	}
	var d ctfdChallengeDetail
	if err := json.Unmarshal(env.Data, &d); err != nil {
		return Challenge{}, errors.New("CTFd challenge detail has an unexpected shape")
	}
	id := rawToID(d.ID)
	if id == "" {
		id = remoteID
	}
	files := parseFileList(d.Files, c.base)
	ch := Challenge{
		RemoteID:       id,
		Title:          strings.TrimSpace(d.Name),
		Category:       defaultCategory(d.Category),
		Difficulty:     "easy",
		Description:    htmlToText(d.Description),
		Value:          d.Value,
		ConnectionInfo: strings.TrimSpace(d.ConnectionInfo),
		RemoteURL:      c.base.String() + "/challenges#" + id,
		Solved:         d.SolvedByMe,
		Files:          files,
	}
	ch.normalize(c.base)
	ch.Raw = raw
	return ch, nil
}

func (c *client) ctfdAttempt(ctx context.Context, remoteID, flag string) (bool, error) {
	challengeID, err := strconv.Atoi(strings.TrimSpace(remoteID))
	if err != nil {
		return false, errors.New("CTFd challenge id must be numeric")
	}
	status, raw, err := c.jsonRequest(ctx, "POST", "/api/v1/challenges/attempt", map[string]any{
		"challenge_id": challengeID,
		"submission":   flag,
	}, 1<<20)
	if err != nil {
		return false, err
	}
	if err := authStatusError(status, "flag submission"); err != nil {
		return false, err
	}
	var env ctfdEnvelope
	_ = json.Unmarshal(raw, &env)
	if status < 200 || status >= 300 || !env.Success {
		msg := strings.Join(env.Errors, "; ")
		if msg == "" {
			msg = fmt.Sprintf("CTFd flag submission returned HTTP %d", status)
		}
		return false, errors.New(msg)
	}
	var data struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return false, errors.New("CTFd flag submission response has an unexpected shape")
	}
	switch strings.ToLower(strings.TrimSpace(data.Status)) {
	case "correct", "already_solved":
		return true, nil
	case "incorrect":
		return false, nil
	case "ratelimited":
		return false, errors.New("CTFd rate-limited the flag submission; wait before retrying")
	default:
		return false, fmt.Errorf("CTFd flag submission status: %s %s", data.Status, data.Message)
	}
}

func defaultCategory(cat string) string {
	cat = strings.ToLower(strings.TrimSpace(cat))
	if cat == "" {
		return "misc"
	}
	if len([]rune(cat)) > 40 {
		cat = string([]rune(cat)[:40])
	}
	return strings.ReplaceAll(cat, "\n", " ")
}

// parseFileList accepts the file shapes used by CTFd and rCTF: a list of URL
// strings, a list of objects with url/name, or a name->url map.
func parseFileList(raw json.RawMessage, base *url.URL) []db.PlatformFile {
	out := []db.PlatformFile{}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return out
	}
	add := func(name, ref string) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return
		}
		if resolved := resolveAgainst(base, ref); resolved != "" {
			ref = resolved
		}
		if strings.TrimSpace(name) == "" {
			name = fileNameFromURL(ref, fmt.Sprintf("file-%d", len(out)+1))
		} else {
			name = sanitizeFileName(name)
		}
		out = append(out, db.PlatformFile{Name: name, URL: ref})
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			var s string
			if json.Unmarshal(item, &s) == nil {
				add("", s)
				continue
			}
			var obj struct {
				URL  string `json:"url"`
				Name string `json:"name"`
			}
			if json.Unmarshal(item, &obj) == nil {
				add(obj.Name, obj.URL)
			}
		}
		return out
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) == nil {
		for name, val := range m {
			var s string
			if json.Unmarshal(val, &s) == nil {
				add(name, s)
				continue
			}
			var obj struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(val, &obj) == nil && obj.URL != "" {
				add(name, obj.URL)
			}
		}
	}
	return out
}
