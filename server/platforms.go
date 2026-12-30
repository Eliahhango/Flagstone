package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/platform"
	"github.com/Eliahhango/Flagstone/solver"
)

type platformRequest struct {
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	BaseURL    string          `json:"base_url"`
	Username   string          `json:"username"`
	AuthMode   string          `json:"auth_mode"`
	Password   string          `json:"password"`
	APIToken   string          `json:"api_token"`
	AutoSolve  bool            `json:"auto_solve"`
	AutoSubmit bool            `json:"auto_submit"`
	FlagRegex  string          `json:"flag_regex"`
	Config     json.RawMessage `json:"config"`
	Reconnect  bool            `json:"reconnect"`
}

type platformImportRequest struct {
	StartRun     bool   `json:"start_run"`
	MaxSteps     int    `json:"max_steps"`
	Instructions string `json:"instructions"`
}

func normalizePlatformRequest(req platformRequest) (kind, mode string, err error) {
	kind = strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = platform.KindCTFd
	}
	switch kind {
	case platform.KindCTFd, platform.KindRCTF, platform.KindCustom:
	case "generic", "universal", "other":
		kind = platform.KindCustom
	default:
		return "", "", errors.New("kind must be ctfd, rctf, or custom")
	}
	mode = strings.ToLower(strings.TrimSpace(req.AuthMode))
	if kind == platform.KindRCTF {
		mode = platform.AuthToken
	} else if mode == "" {
		mode = platform.AuthPassword
	}
	if mode != platform.AuthPassword && mode != platform.AuthToken {
		return "", "", errors.New("auth_mode must be password or token")
	}
	if kind == platform.KindRCTF && mode != platform.AuthToken {
		return "", "", errors.New("rCTF connections use a team token")
	}
	return kind, mode, nil
}

func normalizePlatformConfig(kind string, raw json.RawMessage) (json.RawMessage, error) {
	if kind != platform.KindCustom {
		return nil, nil
	}
	_, normalized, err := platform.ParseAdapterConfig(raw)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}

func secretFromRequest(req platformRequest, mode string) string {
	if mode == platform.AuthToken {
		return strings.TrimSpace(req.APIToken)
	}
	return req.Password
}

func validatePlatformMeta(req platformRequest) (name, baseURL, flagRegex string, err error) {
	name = strings.TrimSpace(req.Name)
	if name == "" {
		return "", "", "", errors.New("name is required")
	}
	if len([]rune(name)) > 80 {
		return "", "", "", errors.New("name exceeds 80 characters")
	}
	baseURL, err = platform.NormalizeBaseURL(req.BaseURL)
	if err != nil {
		return "", "", "", err
	}
	flagRegex = strings.TrimSpace(req.FlagRegex)
	if len(flagRegex) > 300 {
		return "", "", "", errors.New("flag_regex exceeds 300 characters")
	}
	if flagRegex != "" {
		if _, rerr := regexp.Compile(flagRegex); rerr != nil {
			return "", "", "", fmt.Errorf("flag_regex is invalid: %w", rerr)
		}
	}
	return name, baseURL, flagRegex, nil
}

func (s *Server) platformSecret(p db.Platform) (string, error) {
	if p.Credential == "" {
		return "", nil
	}
	return platform.DecryptSecret(s.platformKey, p.Credential)
}

func writePlatformErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, platform.ErrRemoteNotFnd):
		writeErr(w, http.StatusNotFound, "remote challenge not found")
	case errors.Is(err, platform.ErrAuth):
		writeErr(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, "platform request timed out")
	default:
		writeErr(w, http.StatusBadGateway, err.Error())
	}
}

func (s *Server) handleListPlatforms(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListPlatforms(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list platforms failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"platforms": list})
}

func (s *Server) handleCreatePlatform(w http.ResponseWriter, r *http.Request) {
	var req platformRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, baseURL, flagRegex, err := validatePlatformMeta(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	kind, mode, err := normalizePlatformRequest(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	config, err := normalizePlatformConfig(kind, req.Config)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	secret := secretFromRequest(req, mode)
	if secret == "" {
		if mode == platform.AuthToken {
			writeErr(w, http.StatusBadRequest, "API token / team token is required")
		} else {
			writeErr(w, http.StatusBadRequest, "password is required")
		}
		return
	}
	if len(secret) > 2000 || strings.ContainsAny(secret, "\r\n") {
		writeErr(w, http.StatusBadRequest, "secret is too long or contains line breaks")
		return
	}
	candidate := db.Platform{
		Name: name, Kind: kind, BaseURL: baseURL, Username: strings.TrimSpace(req.Username),
		AuthMode: mode, AutoSolve: req.AutoSolve, AutoSubmit: req.AutoSubmit, FlagRegex: flagRegex, Config: config,
	}
	connected, err := s.platforms.Connect(r.Context(), candidate, platform.Credentials{
		AuthMode: mode, Username: candidate.Username, Secret: secret,
	})
	if err != nil {
		writePlatformErr(w, err)
		return
	}
	saved, err := s.store.CreatePlatform(r.Context(), connected)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "save platform failed")
		return
	}
	s.auditPlatform(r.Context(), "platform.create", saved, map[string]any{
		"kind": saved.Kind, "base_url": saved.BaseURL, "username": saved.Username,
		"auth_mode": saved.AuthMode, "auto_solve": saved.AutoSolve, "auto_submit": saved.AutoSubmit,
	})
	logbuf.Infof("platform", "connected platform #%d %q (%s %s)", saved.ID, saved.Name, saved.Kind, saved.BaseURL)
	writeJSON(w, http.StatusCreated, map[string]any{"platform": saved})
}

func (s *Server) handleGetPlatform(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	challenges, err := s.store.ListPlatformChallenges(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list platform challenges failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"platform": p, "challenges": challenges})
}

func (s *Server) handleUpdatePlatform(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	existing, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	var req platformRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, baseURL, flagRegex, err := validatePlatformMeta(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	kind, mode, err := normalizePlatformRequest(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	config, err := normalizePlatformConfig(kind, req.Config)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	updated := existing
	updated.Name = name
	updated.Kind = kind
	updated.BaseURL = baseURL
	updated.Username = strings.TrimSpace(req.Username)
	updated.AuthMode = mode
	updated.AutoSolve = req.AutoSolve
	updated.AutoSubmit = req.AutoSubmit
	updated.FlagRegex = flagRegex
	configChanged := kind == platform.KindCustom && string(config) != string(existing.Config)
	if kind != platform.KindCustom {
		updated.Config = nil
	} else {
		updated.Config = config
	}

	secret := secretFromRequest(req, mode)
	needsConnect := secret != "" || req.Reconnect || configChanged ||
		existing.BaseURL != updated.BaseURL || existing.Kind != updated.Kind ||
		existing.Username != updated.Username || existing.AuthMode != updated.AuthMode
	if needsConnect {
		if secret == "" {
			stored, serr := s.platformSecret(existing)
			if serr != nil {
				writeErr(w, http.StatusBadRequest, serr.Error())
				return
			}
			secret = stored
		}
		if secret == "" {
			writeErr(w, http.StatusBadRequest, "password or token is required to connect")
			return
		}
		connected, cerr := s.platforms.Connect(r.Context(), updated, platform.Credentials{
			AuthMode: mode, Username: updated.Username, Secret: secret,
		})
		if cerr != nil {
			// Record the failure so the UI can show it without losing settings.
			_ = s.store.SetPlatformStatus(r.Context(), id, "error", cerr.Error())
			writePlatformErr(w, cerr)
			return
		}
		updated = connected
	} else {
		updated.Credential = existing.Credential
		updated.Session = existing.Session
		updated.Status = existing.Status
		updated.StatusError = existing.StatusError
	}
	if err := s.store.UpdatePlatform(r.Context(), updated); err != nil {
		writeErr(w, http.StatusInternalServerError, "update platform failed")
		return
	}
	saved, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load platform failed")
		return
	}
	s.auditPlatform(r.Context(), "platform.update", saved, map[string]any{
		"kind": saved.Kind, "base_url": saved.BaseURL, "username": saved.Username,
		"auth_mode": saved.AuthMode, "auto_solve": saved.AutoSolve, "auto_submit": saved.AutoSubmit,
		"reconnected": needsConnect,
	})
	logbuf.Infof("platform", "updated platform #%d %q", saved.ID, saved.Name)
	writeJSON(w, http.StatusOK, map[string]any{"platform": saved})
}

func (s *Server) handleDeletePlatform(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	if err := s.store.DeletePlatform(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	_, _ = s.store.AppendAudit(r.Context(), authSubject, "platform.delete", nil, "platform:"+p.Name, map[string]any{
		"platform_id": id, "kind": p.Kind, "base_url": p.BaseURL,
	})
	logbuf.Infof("platform", "deleted platform #%d %q", id, p.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleConnectPlatform(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	secret, err := s.platformSecret(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if secret == "" {
		writeErr(w, http.StatusBadRequest, "platform has no stored credential; edit it and enter the password or token again")
		return
	}
	connected, err := s.platforms.Connect(r.Context(), p, platform.Credentials{
		AuthMode: p.AuthMode, Username: p.Username, Secret: secret,
	})
	if err != nil {
		_ = s.store.SetPlatformStatus(r.Context(), id, "error", err.Error())
		writePlatformErr(w, err)
		return
	}
	if err := s.store.UpdatePlatform(r.Context(), connected); err != nil {
		writeErr(w, http.StatusInternalServerError, "save platform session failed")
		return
	}
	saved, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load platform failed")
		return
	}
	s.auditPlatform(r.Context(), "platform.connect", saved, map[string]any{"kind": saved.Kind, "base_url": saved.BaseURL})
	logbuf.Infof("platform", "reconnected platform #%d %q", saved.ID, saved.Name)
	writeJSON(w, http.StatusOK, map[string]any{"platform": saved})
}

func (s *Server) handleSyncPlatform(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	remote, err := s.platforms.FetchChallenges(r.Context(), p)
	if err != nil {
		writePlatformErr(w, err)
		return
	}
	saved := make([]db.PlatformChallenge, 0, len(remote))
	for _, ch := range remote {
		row, uerr := s.store.UpsertPlatformChallenge(r.Context(), db.PlatformChallenge{
			PlatformID: p.ID, RemoteID: ch.RemoteID, Title: ch.Title, Category: ch.Category,
			Difficulty: ch.Difficulty, Description: ch.Description, Value: ch.Value,
			RemoteURL: ch.RemoteURL, ConnectionInfo: ch.ConnectionInfo, Files: ch.Files,
			Solved: ch.Solved, Raw: ch.Raw,
		})
		if uerr != nil {
			writeErr(w, http.StatusInternalServerError, "save synced challenges failed")
			return
		}
		saved = append(saved, row)
	}
	now := time.Now()
	p.LastSyncAt = &now
	p.Status = "connected"
	p.StatusError = ""
	if err := s.store.UpdatePlatform(r.Context(), p); err != nil {
		writeErr(w, http.StatusInternalServerError, "save sync state failed")
		return
	}
	s.auditPlatform(r.Context(), "platform.sync", p, map[string]any{"challenges": len(saved)})
	logbuf.Infof("platform", "synced platform #%d %q: %d challenge(s)", p.ID, p.Name, len(saved))
	writeJSON(w, http.StatusOK, map[string]any{"challenges": saved, "synced": len(saved), "last_sync_at": now})
}

func (s *Server) handlePlatformChallenges(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	if _, err := s.store.GetPlatform(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	list, err := s.store.ListPlatformChallenges(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list platform challenges failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenges": list})
}

func (s *Server) handlePlatformChallengeDetail(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	remoteID := strings.TrimSpace(r.PathValue("remoteId"))
	if remoteID == "" {
		writeErr(w, http.StatusBadRequest, "remote challenge id is required")
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	ch, err := s.platforms.FetchChallenge(r.Context(), p, remoteID)
	if err != nil {
		writePlatformErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge": ch})
}

func (s *Server) handlePlatformBrowse(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		path = "/"
	}
	page, err := s.platforms.Browse(r.Context(), id, path)
	if err != nil {
		writePlatformErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleImportPlatformChallenge(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	remoteID := strings.TrimSpace(r.PathValue("remoteId"))
	if remoteID == "" {
		writeErr(w, http.StatusBadRequest, "remote challenge id is required")
		return
	}
	var req platformImportRequest
	if err := decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	if !req.StartRun && p.AutoSolve {
		req.StartRun = true
	}
	if req.StartRun && !s.provider.Configured() {
		writeErr(w, http.StatusServiceUnavailable, "LLM provider is not configured; import without auto-solve or add a model connection")
		return
	}
	out, err := s.importPlatformChallenge(r.Context(), p, remoteID, req)
	if err != nil {
		writePlatformErr(w, err)
		return
	}
	status := http.StatusCreated
	if already, _ := out["already_imported"].(bool); already {
		status = http.StatusOK
	}
	writeJSON(w, status, out)
}

// importPlatformChallenge downloads the remote challenge detail and files,
// creates a local challenge once, and optionally starts the solver.
func (s *Server) importPlatformChallenge(ctx context.Context, p db.Platform, remoteID string, req platformImportRequest) (map[string]any, error) {
	if pc, err := s.store.GetPlatformChallenge(ctx, p.ID, remoteID); err == nil && pc.ImportedChallenge != nil {
		ch, cerr := s.store.GetChallenge(ctx, *pc.ImportedChallenge)
		if cerr == nil {
			out := map[string]any{"challenge": ch, "already_imported": true}
			if req.StartRun {
				run, rerr := s.solver.StartRun(ctx, authSubject, ch.ID, req.MaxSteps, req.Instructions)
				if rerr != nil {
					out["run_error"] = rerr.Error()
				} else {
					out["run"] = run
				}
			}
			return out, nil
		}
	}

	remote, err := s.platforms.FetchChallenge(ctx, p, remoteID)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(remote.Title)
	if title == "" {
		title = "Challenge " + remoteID
	}
	if len([]rune(title)) > 120 {
		title = string([]rune(title)[:120])
	}
	atts := make([]solver.Attachment, 0, len(remote.Files))
	usedNames := map[string]bool{}
	skipped := []string{}
	for _, f := range remote.Files {
		if len(atts) >= solver.MaxAttachments {
			skipped = append(skipped, "attachment limit reached")
			break
		}
		data, name, derr := s.platforms.DownloadFile(ctx, p, f.URL)
		if derr != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", f.Name, derr))
			continue
		}
		if len(data) > solver.MaxAttachmentSz {
			skipped = append(skipped, fmt.Sprintf("%s: exceeds %d bytes", f.Name, solver.MaxAttachmentSz))
			continue
		}
		name = sanitizeImportName(name, len(atts)+1)
		for usedNames[name] {
			name = "dup-" + name
		}
		usedNames[name] = true
		atts = append(atts, solver.Attachment{
			Path: name, Encoding: "base64", Content: base64.StdEncoding.EncodeToString(data),
		})
	}
	desc := strings.TrimSpace(remote.Description)
	if strings.TrimSpace(remote.ConnectionInfo) != "" {
		desc = strings.TrimRight(desc, "\n") + "\n\nConnection info: " + strings.TrimSpace(remote.ConnectionInfo)
	}
	if len(remote.Files) > 0 && len(skipped) > 0 {
		desc = strings.TrimRight(desc, "\n") + "\n\nFlagstone note: some attachments could not be downloaded: " + strings.Join(skipped, "; ")
	}
	if len([]rune(desc)) > 8000 {
		desc = string([]rune(desc)[:8000])
	}
	if desc == "" {
		desc = "Imported from " + p.Name + ". No description was published; inspect the attachments."
	}
	in := solver.ChallengeInput{
		Title: title, Category: remote.Category, Difficulty: remote.Difficulty,
		Description: desc, FlagRegex: p.FlagRegex, Files: atts,
		PlatformID: p.ID, PlatformName: p.Name, RemoteID: remoteID,
		SourceURL: remote.RemoteURL, ConnectionInfo: remote.ConnectionInfo,
	}
	ch, err := s.solver.CreateChallenge(ctx, authSubject, in)
	if err != nil {
		return nil, err
	}
	if err := s.store.LinkPlatformChallenge(ctx, p.ID, remoteID, ch.ID); err != nil {
		logbuf.Warnf("platform", "link imported challenge #%d failed: %v", ch.ID, err)
	}
	if _, uerr := s.store.UpsertPlatformChallenge(ctx, db.PlatformChallenge{
		PlatformID: p.ID, RemoteID: remoteID, Title: title, Category: remote.Category,
		Difficulty: remote.Difficulty, Description: desc, Value: remote.Value, RemoteURL: remote.RemoteURL,
		ConnectionInfo: remote.ConnectionInfo, Files: remote.Files, Solved: remote.Solved, Raw: remote.Raw,
	}); uerr != nil {
		logbuf.Warnf("platform", "store remote challenge %s failed: %v", remoteID, uerr)
	}
	_ = s.store.LinkPlatformChallenge(ctx, p.ID, remoteID, ch.ID)
	_, _ = s.store.AppendAudit(ctx, authSubject, "platform.challenge.import", &ch.ID, ch.Title, map[string]any{
		"platform_id": p.ID, "remote_id": remoteID, "files": len(atts), "skipped_files": len(skipped),
	})
	logbuf.Infof("platform", "imported remote challenge %s from platform #%d as challenge #%d (%d files)", remoteID, p.ID, ch.ID, len(atts))
	out := map[string]any{"challenge": ch, "imported": true, "skipped_files": skipped}
	if req.StartRun {
		run, rerr := s.solver.StartRun(ctx, authSubject, ch.ID, req.MaxSteps, req.Instructions)
		if rerr != nil {
			out["run_error"] = rerr.Error()
		} else {
			out["run"] = run
		}
	}
	return out, nil
}

func sanitizeImportName(name string, index int) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Sprintf("file-%d.bin", index)
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-', r == '+', r == '(', r == ')', r == ' ':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ".")
	if out == "" || out == "." || out == ".." {
		return fmt.Sprintf("file-%d.bin", index)
	}
	if len(out) > 150 {
		out = out[:150]
	}
	return out
}

func (s *Server) handlePlatformSolveBatch(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		mapError(w, err)
		return
	}
	var req struct {
		Limit    int  `json:"limit"`
		MaxSteps int  `json:"max_steps"`
		Include  bool `json:"refresh"`
	}
	if err := decodeOptionalJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	maxLimit := s.effectiveSolveBatchLimit(r.Context())
	limit := req.Limit
	if limit == 0 {
		limit = 1
	}
	if limit < 1 || limit > maxLimit {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("limit must be 1-%d", maxLimit))
		return
	}
	if !s.provider.Configured() {
		writeErr(w, http.StatusServiceUnavailable, "LLM provider is not configured; add a model connection before auto-solving")
		return
	}
	p, err := s.store.GetPlatform(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	remote, err := s.platforms.FetchChallenges(r.Context(), p)
	if err != nil {
		writePlatformErr(w, err)
		return
	}
	// Persist the fresh list so the browser stays current.
	for _, ch := range remote {
		_, _ = s.store.UpsertPlatformChallenge(r.Context(), db.PlatformChallenge{
			PlatformID: p.ID, RemoteID: ch.RemoteID, Title: ch.Title, Category: ch.Category,
			Difficulty: ch.Difficulty, Description: ch.Description, Value: ch.Value,
			RemoteURL: ch.RemoteURL, ConnectionInfo: ch.ConnectionInfo, Files: ch.Files,
			Solved: ch.Solved, Raw: ch.Raw,
		})
	}
	now := time.Now()
	p.LastSyncAt = &now
	_ = s.store.UpdatePlatform(r.Context(), p)

	results := []map[string]any{}
	started := 0
	for _, ch := range remote {
		if started >= limit {
			break
		}
		if ch.Solved {
			continue
		}
		if pc, gerr := s.store.GetPlatformChallenge(r.Context(), p.ID, ch.RemoteID); gerr == nil && pc.ImportedChallenge != nil {
			continue
		}
		out, ierr := s.importPlatformChallenge(r.Context(), p, ch.RemoteID, platformImportRequest{
			StartRun: true, MaxSteps: req.MaxSteps,
		})
		if ierr != nil {
			results = append(results, map[string]any{"remote_id": ch.RemoteID, "title": ch.Title, "error": ierr.Error()})
			continue
		}
		results = append(results, map[string]any{
			"remote_id": ch.RemoteID, "title": ch.Title,
			"challenge_id": out["challenge"].(db.Challenge).ID,
			"run":          out["run"],
			"run_error":    out["run_error"],
		})
		started++
	}
	s.auditPlatform(r.Context(), "platform.solve_batch", p, map[string]any{"started": started, "limit": limit, "max_limit": maxLimit})
	writeJSON(w, http.StatusOK, map[string]any{"started": started, "results": results})
}

func (s *Server) auditPlatform(ctx context.Context, action string, p db.Platform, detail map[string]any) {
	detail["platform_id"] = p.ID
	if _, err := s.store.AppendAudit(ctx, authSubject, action, nil, "platform:"+p.Name, detail); err != nil {
		logbuf.Warnf("audit", "append %s failed: %v", action, err)
	}
}

var _ = strconv.Itoa
