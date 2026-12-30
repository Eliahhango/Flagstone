package solver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Eliahhango/Flagstone/db"
)

const (
	sessionStateRel     = ".flagstone/session.json"
	sessionStateMaxSize = 256 << 10
)

type sessionCookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Path     string    `json:"path,omitempty"`
	Domain   string    `json:"domain,omitempty"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure,omitempty"`
	HttpOnly bool      `json:"http_only,omitempty"`
}

// sessionState stores cookies per origin host so the viewer can show them and
// the next http_session can reload the jar.
type sessionState struct {
	Hosts     map[string][]sessionCookie `json:"hosts"`
	UpdatedAt time.Time                  `json:"updated_at"`
}

func emptySessionState() sessionState {
	return sessionState{Hosts: map[string][]sessionCookie{}}
}

func originOf(raw string) (string, *url.URL) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", nil
	}
	u.Path = ""
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.Scheme + "://" + u.Host, u
}

func loadSessionState(dir string) (sessionState, error) {
	st := emptySessionState()
	if strings.TrimSpace(dir) == "" {
		return st, nil
	}
	data, err := readRawWithin(dir, sessionStateRel, sessionStateMaxSize)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return emptySessionState(), errors.New("session state file " + sessionStateRel + " is invalid JSON: " + err.Error())
	}
	if st.Hosts == nil {
		st.Hosts = map[string][]sessionCookie{}
	}
	return st, nil
}

func seedJarFromState(jar http.CookieJar, st sessionState) []string {
	origins := make([]string, 0, len(st.Hosts))
	for origin, cookies := range st.Hosts {
		_, u := originOf(origin)
		if u == nil {
			continue
		}
		origins = append(origins, origin)
		list := make([]*http.Cookie, 0, len(cookies))
		for _, c := range cookies {
			if strings.TrimSpace(c.Name) == "" {
				continue
			}
			if !c.Expires.IsZero() && time.Now().After(c.Expires) {
				continue
			}
			hc := &http.Cookie{
				Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure, HttpOnly: c.HttpOnly,
			}
			if c.Domain != "" && !strings.EqualFold(c.Domain, u.Hostname()) {
				hc.Domain = c.Domain
			}
			if !c.Expires.IsZero() {
				hc.Expires = c.Expires
			}
			list = append(list, hc)
		}
		if len(list) > 0 {
			jar.SetCookies(u, list)
		}
	}
	return origins
}

func saveSessionState(dir string, jar http.CookieJar, origins []string) (int, error) {
	st := emptySessionState()
	st.UpdatedAt = time.Now().UTC()
	seen := map[string]bool{}
	total := 0
	for _, origin := range origins {
		if seen[origin] {
			continue
		}
		seen[origin] = true
		key, u := originOf(origin)
		if u == nil {
			continue
		}
		cookies := jar.Cookies(u)
		if len(cookies) == 0 {
			continue
		}
		list := make([]sessionCookie, 0, len(cookies))
		for _, c := range cookies {
			sc := sessionCookie{
				Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure, HttpOnly: c.HttpOnly,
			}
			if c.Domain != "" && !strings.EqualFold(c.Domain, u.Hostname()) {
				sc.Domain = c.Domain
			}
			if !c.Expires.IsZero() {
				sc.Expires = c.Expires
			}
			list = append(list, sc)
		}
		if len(list) > 0 {
			st.Hosts[key] = list
			total += len(list)
		}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return 0, err
	}
	if len(data) > sessionStateMaxSize {
		return 0, errors.New("session state exceeds size limit")
	}
	if _, err := writeTextFile(dir, sessionStateRel, data); err != nil {
		return 0, err
	}
	return total, nil
}

func (s *Service) auditSessionPersist(ctx context.Context, run db.SolverRun, dir string) {
	if strings.TrimSpace(dir) == "" || s.store == nil {
		return
	}
	count := 0
	if st, err := loadSessionState(dir); err == nil {
		for _, list := range st.Hosts {
			count += len(list)
		}
	}
	s.audit(ctx, "solver", "solver.session.persist", run.ChallengeID, "run:"+strconv.FormatInt(run.ID, 10), map[string]any{
		"run_id": run.ID, "file": sessionStateRel, "cookies": count,
	})
}
