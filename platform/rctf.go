package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type rctfEnvelope struct {
	Kind    string          `json:"kind"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	Success bool            `json:"success"`
}

type rctfChallenge struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Category    string          `json:"category"`
	Description string          `json:"description"`
	Author      string          `json:"author"`
	Points      int             `json:"points"`
	Value       int             `json:"value"`
	Solved      bool            `json:"solved"`
	Files       json.RawMessage `json:"files"`
	URL         string          `json:"url"`
}

func (c *client) rctfLogin(ctx context.Context, cred Credentials) error {
	if cred.AuthMode != AuthToken {
		return errors.New("rCTF connections use a team token (auth mode token)")
	}
	token := strings.TrimSpace(cred.Secret)
	if token == "" {
		return errors.New("rCTF team token is required")
	}
	status, raw, err := c.jsonRequest(ctx, http.MethodPost, "/api/v1/auth/login", map[string]any{"teamToken": token}, 1<<20)
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: rCTF rejected the team token (HTTP %d)", ErrAuth, status)
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("rCTF login returned HTTP %d", status)
	}
	var env rctfEnvelope
	_ = json.Unmarshal(raw, &env)
	if strings.HasPrefix(strings.ToLower(env.Kind), "bad") || env.Kind == "error" {
		msg := env.Message
		if msg == "" {
			msg = "team token rejected"
		}
		return fmt.Errorf("%w: rCTF: %s", ErrAuth, msg)
	}
	c.token = token
	return nil
}

func (c *client) rctfParseChallenges(raw json.RawMessage) ([]rctfChallenge, error) {
	var rows []rctfChallenge
	if err := json.Unmarshal(raw, &rows); err == nil {
		return rows, nil
	}
	var env rctfEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, errors.New("rCTF response is not valid JSON")
	}
	if env.Kind != "" && !strings.HasPrefix(strings.ToLower(env.Kind), "good") {
		msg := env.Message
		if msg == "" {
			msg = env.Kind
		}
		return nil, fmt.Errorf("rCTF returned: %s", msg)
	}
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		var wrapped struct {
			Challs []rctfChallenge `json:"challs"`
		}
		if err2 := json.Unmarshal(env.Data, &wrapped); err2 != nil {
			return nil, errors.New("rCTF challenge list has an unexpected shape")
		}
		rows = wrapped.Challs
	}
	return rows, nil
}

func (c *client) rctfToChallenge(row rctfChallenge) Challenge {
	desc := strings.TrimSpace(row.Description)
	if strings.Contains(desc, "<") {
		desc = htmlToText(desc)
	}
	points := row.Points
	if points == 0 {
		points = row.Value
	}
	ch := Challenge{
		RemoteID:    strings.TrimSpace(row.ID),
		Title:       strings.TrimSpace(row.Name),
		Category:    defaultCategory(row.Category),
		Difficulty:  "easy",
		Description: desc,
		Value:       points,
		RemoteURL:   c.base.String() + "/challs#" + strings.TrimSpace(row.ID),
		Solved:      row.Solved,
		Files:       parseFileList(row.Files, c.base),
	}
	ch.normalize(c.base)
	return ch
}

func (c *client) rctfChallenges(ctx context.Context) ([]Challenge, error) {
	status, raw, err := c.jsonRequest(ctx, http.MethodGet, "/api/v1/challs", nil, 4<<20)
	if err != nil {
		return nil, err
	}
	if err := authStatusError(status, "challenge list"); err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("rCTF challenge list returned HTTP %d", status)
	}
	rows, err := c.rctfParseChallenges(raw)
	if err != nil {
		return nil, err
	}
	out := make([]Challenge, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.ID) == "" {
			continue
		}
		out = append(out, c.rctfToChallenge(row))
	}
	return out, nil
}

func (c *client) rctfChallenge(ctx context.Context, remoteID string) (Challenge, error) {
	status, raw, err := c.jsonRequest(ctx, http.MethodGet, "/api/v1/challs/"+url.PathEscape(remoteID), nil, 4<<20)
	if err == nil && status >= 200 && status < 300 {
		var direct rctfChallenge
		if json.Unmarshal(raw, &direct) == nil && strings.TrimSpace(direct.ID) != "" {
			return c.rctfToChallenge(direct), nil
		}
		var env rctfEnvelope
		if json.Unmarshal(raw, &env) == nil && len(env.Data) > 0 {
			if json.Unmarshal(env.Data, &direct) == nil && strings.TrimSpace(direct.ID) != "" {
				return c.rctfToChallenge(direct), nil
			}
		}
	}
	if err == nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
		return Challenge{}, fmt.Errorf("%w: rCTF challenge detail returned HTTP %d", ErrAuth, status)
	}
	if err == nil && status == http.StatusNotFound {
		return Challenge{}, ErrRemoteNotFnd
	}
	// Fall back to the full list, which already includes descriptions/files.
	list, lerr := c.rctfChallenges(ctx)
	if lerr != nil {
		if err != nil {
			return Challenge{}, err
		}
		return Challenge{}, lerr
	}
	for _, ch := range list {
		if ch.RemoteID == remoteID {
			return ch, nil
		}
	}
	return Challenge{}, ErrRemoteNotFnd
}

func (c *client) rctfAttempt(ctx context.Context, remoteID, flag string) (bool, error) {
	status, raw, err := c.jsonRequest(ctx, http.MethodPost, "/api/v1/challs/"+url.PathEscape(remoteID)+"/submit", map[string]any{"flag": flag}, 1<<20)
	if err != nil {
		return false, err
	}
	if err := authStatusError(status, "flag submission"); err != nil {
		return false, err
	}
	if status == http.StatusTooManyRequests {
		return false, errors.New("rCTF rate-limited the flag submission; wait before retrying")
	}
	if status < 200 || status >= 300 {
		return false, fmt.Errorf("rCTF flag submission returned HTTP %d", status)
	}
	var env rctfEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return false, errors.New("rCTF flag submission response is not valid JSON")
	}
	kind := strings.ToLower(strings.TrimSpace(env.Kind))
	switch {
	case strings.HasPrefix(kind, "good"):
		return true, nil
	case strings.HasPrefix(kind, "bad"), kind == "error", strings.Contains(kind, "ratelimit"):
		return false, nil
	case env.Success:
		return true, nil
	default:
		return false, fmt.Errorf("rCTF flag submission returned an unknown status: %s", env.Kind)
	}
}
