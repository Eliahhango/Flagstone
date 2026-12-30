package platform

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
)

// Service owns platform connections, encrypted sessions, and remote calls.
// It never exposes stored credentials or session cookies to callers.
type Service struct {
	store *db.DB
	key   []byte
}

func NewService(store *db.DB, key []byte) *Service {
	return &Service{store: store, key: key}
}

func normalizeKind(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", KindCTFd, "ctf-d", "ctfd-3":
		return KindCTFd, nil
	case KindRCTF:
		return KindRCTF, nil
	case KindCustom, "generic", "universal", "other":
		return KindCustom, nil
	default:
		return "", errors.New("kind must be ctfd, rctf, or custom")
	}
}

func normalizeAuthMode(kind, mode string) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if kind == KindRCTF {
		return AuthToken, nil
	}
	switch mode {
	case "", AuthPassword:
		return AuthPassword, nil
	case AuthToken, "api_token", "apikey":
		return AuthToken, nil
	default:
		return "", errors.New("auth_mode must be password or token")
	}
}

// Connect validates the platform URL, logs in once, and returns the platform
// row with encrypted credential and session cookies ready to save.
func (s *Service) Connect(ctx context.Context, p db.Platform, cred Credentials) (db.Platform, error) {
	kind, err := normalizeKind(p.Kind)
	if err != nil {
		return p, err
	}
	mode, err := normalizeAuthMode(kind, cred.AuthMode)
	if err != nil {
		return p, err
	}
	baseRaw, err := NormalizeBaseURL(p.BaseURL)
	if err != nil {
		return p, err
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
		return p, err
	}
	hc, jar, err := newHTTPClient(base)
	if err != nil {
		return p, err
	}
	var customCfg *AdapterConfig
	if kind == KindCustom {
		cfg, normalized, cerr := ParseAdapterConfig(p.Config)
		if cerr != nil {
			return p, cerr
		}
		customCfg = &cfg
		p.Config = normalized
	}
	c := &client{base: base, kind: kind, hc: hc, jar: jar, custom: customCfg}
	cred.AuthMode = mode
	cred.Username = strings.TrimSpace(cred.Username)
	cred.Secret = strings.TrimSpace(cred.Secret)
	switch kind {
	case KindCustom:
		if mode == AuthPassword && cred.Username == "" {
			return p, errors.New("username is required for custom platform password login")
		}
		if cred.Secret == "" {
			return p, errors.New("password or API token is required")
		}
		if err := c.customLogin(ctx, cred); err != nil {
			return p, err
		}
	case KindCTFd:
		if mode == AuthPassword && cred.Username == "" {
			return p, errors.New("username is required for CTFd password login")
		}
		if cred.Secret == "" {
			return p, errors.New("password or API token is required")
		}
		if err := c.login(ctx, cred); err != nil {
			return p, err
		}
	case KindRCTF:
		if cred.Secret == "" {
			return p, errors.New("rCTF team token is required")
		}
		if err := c.rctfLogin(ctx, cred); err != nil {
			return p, err
		}
	}
	sessionRaw, err := marshalCookies(c.jar, c.base)
	if err != nil {
		return p, fmt.Errorf("could not store platform session: %w", err)
	}
	encSession, err := EncryptSecret(s.key, sessionRaw)
	if err != nil {
		return p, err
	}
	encCred, err := EncryptSecret(s.key, cred.Secret)
	if err != nil {
		return p, err
	}
	p.Kind = kind
	p.BaseURL = baseRaw
	p.AuthMode = mode
	p.Username = cred.Username
	p.Credential = encCred
	p.Session = encSession
	p.Status = "connected"
	p.StatusError = ""
	return p, nil
}

// clientFor builds an authenticated client from the stored session. When an
// rCTF session has expired or is missing but a team token is stored, it logs
// in again and persists the refreshed session.
func (s *Service) clientFor(ctx context.Context, p db.Platform) (*client, error) {
	kind, err := normalizeKind(p.Kind)
	if err != nil {
		return nil, err
	}
	baseRaw, err := NormalizeBaseURL(p.BaseURL)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
		return nil, err
	}
	hc, jar, err := newHTTPClient(base)
	if err != nil {
		return nil, err
	}
	if p.Session != "" {
		raw, derr := DecryptSecret(s.key, p.Session)
		if derr != nil {
			return nil, derr
		}
		if rerr := restoreCookies(jar, base, raw); rerr != nil {
			return nil, rerr
		}
	}
	secret := ""
	if p.Credential != "" {
		dec, derr := DecryptSecret(s.key, p.Credential)
		if derr != nil {
			return nil, derr
		}
		secret = dec
	}
	var customCfg *AdapterConfig
	if kind == KindCustom {
		cfg, _, cerr := ParseAdapterConfig(p.Config)
		if cerr != nil {
			return nil, cerr
		}
		customCfg = &cfg
	}
	c := &client{base: base, kind: kind, hc: hc, jar: jar, custom: customCfg}
	switch kind {
	case KindCustom:
		if p.AuthMode == AuthToken {
			c.token = secret
		} else if len(jar.Cookies(base)) == 0 {
			// The stored session cookies are gone (new platform, restart without
			// persisted cookies, or expired jar). Re-authenticate once with the
			// stored encrypted credential instead of making the operator reconnect.
			if secret == "" || strings.TrimSpace(p.Username) == "" {
				return nil, fmt.Errorf("%w: platform has no usable session; reconnect it", ErrAuth)
			}
			if lerr := c.customLogin(ctx, Credentials{AuthMode: AuthPassword, Username: p.Username, Secret: secret}); lerr != nil {
				return nil, lerr
			}
			if raw, merr := marshalCookies(jar, base); merr == nil {
				if enc, eerr := EncryptSecret(s.key, raw); eerr == nil {
					p.Session = enc
					if s.store == nil {
						return c, nil
					}
					if uerr := s.store.UpdatePlatform(ctx, p); uerr != nil {
						logbuf.Warnf("platform", "save refreshed custom session for platform #%d failed: %v", p.ID, uerr)
					}
				}
			}
		}
		if c.token == "" && len(jar.Cookies(base)) == 0 {
			return nil, fmt.Errorf("%w: platform has no usable session; reconnect it", ErrAuth)
		}
		if customCfg != nil && customCfg.CSRFHeader != "" {
			c.nonce = c.customNonce(ctx)
		}
	case KindCTFd:
		if p.AuthMode == AuthToken {
			c.token = secret
		} else if len(jar.Cookies(base)) == 0 {
			if secret == "" || strings.TrimSpace(p.Username) == "" {
				return nil, fmt.Errorf("%w: platform has no usable session; reconnect it", ErrAuth)
			}
			if lerr := c.login(ctx, Credentials{AuthMode: AuthPassword, Username: p.Username, Secret: secret}); lerr != nil {
				return nil, lerr
			}
			if raw, merr := marshalCookies(jar, base); merr == nil {
				if enc, eerr := EncryptSecret(s.key, raw); eerr == nil {
					p.Session = enc
					if s.store == nil {
						return c, nil
					}
					if uerr := s.store.UpdatePlatform(ctx, p); uerr != nil {
						logbuf.Warnf("platform", "save refreshed CTFd session for platform #%d failed: %v", p.ID, uerr)
					}
				}
			}
		}
		if c.token == "" && len(jar.Cookies(base)) == 0 {
			return nil, fmt.Errorf("%w: platform has no usable session; reconnect it", ErrAuth)
		}
		if c.token == "" {
			// CTFd session API calls need the CSRF nonce from the logged-in page.
			c.nonce = c.ctfdNonce(ctx)
		}
	case KindRCTF:
		c.token = secret
		if len(jar.Cookies(base)) == 0 {
			if c.token == "" {
				return nil, fmt.Errorf("%w: platform has no usable session; reconnect it", ErrAuth)
			}
			if lerr := c.rctfLogin(ctx, Credentials{AuthMode: AuthToken, Username: p.Username, Secret: c.token}); lerr != nil {
				return nil, lerr
			}
			if raw, merr := marshalCookies(jar, base); merr == nil {
				if enc, eerr := EncryptSecret(s.key, raw); eerr == nil {
					p.Session = enc
					if s.store == nil {
						return c, nil
					}
					if uerr := s.store.UpdatePlatform(ctx, p); uerr != nil {
						logbuf.Warnf("platform", "save refreshed rCTF session for platform #%d failed: %v", p.ID, uerr)
					}
				}
			}
		}
	}
	return c, nil
}

func (s *Service) noteFailure(ctx context.Context, p db.Platform, err error) {
	if errors.Is(err, ErrAuth) {
		if serr := s.store.SetPlatformStatus(ctx, p.ID, "error", err.Error()); serr != nil {
			logbuf.Warnf("platform", "mark platform #%d error failed: %v", p.ID, serr)
		}
	}
}

func (s *Service) FetchChallenges(ctx context.Context, p db.Platform) ([]Challenge, error) {
	c, err := s.clientFor(ctx, p)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return nil, err
	}
	var list []Challenge
	switch c.kind {
	case KindRCTF:
		list, err = c.rctfChallenges(ctx)
	case KindCustom:
		list, err = c.customChallenges(ctx)
	default:
		list, err = c.ctfdChallenges(ctx)
	}
	if err != nil {
		s.noteFailure(ctx, p, err)
		return nil, err
	}
	return list, nil
}

func (s *Service) FetchChallenge(ctx context.Context, p db.Platform, remoteID string) (Challenge, error) {
	c, err := s.clientFor(ctx, p)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return Challenge{}, err
	}
	var ch Challenge
	switch c.kind {
	case KindRCTF:
		ch, err = c.rctfChallenge(ctx, remoteID)
	case KindCustom:
		ch, err = c.customChallenge(ctx, remoteID)
	default:
		ch, err = c.ctfdChallenge(ctx, remoteID)
	}
	if err != nil {
		s.noteFailure(ctx, p, err)
		return Challenge{}, err
	}
	return ch, nil
}

func (s *Service) DownloadFile(ctx context.Context, p db.Platform, fileURL string) ([]byte, string, error) {
	c, err := s.clientFor(ctx, p)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return nil, "", err
	}
	data, name, err := c.download(ctx, fileURL)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return nil, "", err
	}
	return data, name, nil
}

// AttemptFlag submits a candidate flag to the remote platform and returns
// whether the platform accepted it. It implements solver.FlagVerifier.
func (s *Service) AttemptFlag(ctx context.Context, platformID int64, remoteID, flag string) (bool, error) {
	p, err := s.store.GetPlatform(ctx, platformID)
	if err != nil {
		return false, err
	}
	c, err := s.clientFor(ctx, p)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return false, err
	}
	var ok bool
	switch c.kind {
	case KindRCTF:
		ok, err = c.rctfAttempt(ctx, remoteID, flag)
	case KindCustom:
		ok, err = c.customAttempt(ctx, remoteID, flag)
	default:
		ok, err = c.ctfdAttempt(ctx, remoteID, flag)
	}
	if err != nil {
		s.noteFailure(ctx, p, err)
		return false, err
	}
	if ok {
		if serr := s.store.SetPlatformChallengeSolved(ctx, platformID, remoteID, true); serr != nil {
			logbuf.Warnf("platform", "mark remote challenge %s solved failed: %v", remoteID, serr)
		}
	}
	return ok, nil
}

// Browse fetches one same-origin platform page through the stored session.
func (s *Service) Browse(ctx context.Context, platformID int64, path string) (Page, error) {
	p, err := s.store.GetPlatform(ctx, platformID)
	if err != nil {
		return Page{}, err
	}
	c, err := s.clientFor(ctx, p)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return Page{}, err
	}
	page, err := c.fetchPage(ctx, path)
	if err != nil {
		s.noteFailure(ctx, p, err)
		return Page{}, err
	}
	return page, nil
}
