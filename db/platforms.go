package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Platform struct {
	ID            int64           `json:"id"`
	Name          string          `json:"name"`
	Kind          string          `json:"kind"`
	BaseURL       string          `json:"base_url"`
	Username      string          `json:"username"`
	AuthMode      string          `json:"auth_mode"`
	Credential    string          `json:"-"`
	Session       string          `json:"-"`
	HasCredential bool            `json:"has_credential"`
	HasSession    bool            `json:"has_session"`
	Status        string          `json:"status"`
	StatusError   string          `json:"status_error"`
	AutoSolve     bool            `json:"auto_solve"`
	AutoSubmit    bool            `json:"auto_submit"`
	FlagRegex     string          `json:"flag_regex"`
	Config        json.RawMessage `json:"config,omitempty"`
	LastSyncAt    *time.Time      `json:"last_sync_at,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

type PlatformChallenge struct {
	ID                int64           `json:"id"`
	PlatformID        int64           `json:"platform_id"`
	RemoteID          string          `json:"remote_id"`
	Title             string          `json:"title"`
	Category          string          `json:"category"`
	Difficulty        string          `json:"difficulty"`
	Description       string          `json:"description"`
	Value             int             `json:"value"`
	RemoteURL         string          `json:"remote_url"`
	ConnectionInfo    string          `json:"connection_info"`
	Files             []PlatformFile  `json:"files"`
	Solved            bool            `json:"solved"`
	ImportedChallenge *int64          `json:"imported_challenge_id,omitempty"`
	Raw               json.RawMessage `json:"-"`
	FetchedAt         time.Time       `json:"fetched_at"`
}

type PlatformFile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

const platformColumns = `id,name,kind,base_url,username,auth_mode,(credential<>'') AS has_credential,(session<>'') AS has_session,status,status_error,auto_solve,auto_submit,flag_regex,config,last_sync_at,created_at,updated_at`
const platformColumnsSecret = `id,name,kind,base_url,username,auth_mode,credential,session,status,status_error,auto_solve,auto_submit,flag_regex,config,last_sync_at,created_at,updated_at`

func scanPlatform(row pgx.Row, withSecrets bool) (Platform, error) {
	var p Platform
	var configRaw []byte
	var err error
	if withSecrets {
		err = row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.Username, &p.AuthMode, &p.Credential, &p.Session,
			&p.Status, &p.StatusError, &p.AutoSolve, &p.AutoSubmit, &p.FlagRegex, &configRaw, &p.LastSyncAt, &p.CreatedAt, &p.UpdatedAt)
		p.HasCredential = p.Credential != ""
		p.HasSession = p.Session != ""
	} else {
		err = row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.Username, &p.AuthMode, &p.HasCredential, &p.HasSession,
			&p.Status, &p.StatusError, &p.AutoSolve, &p.AutoSubmit, &p.FlagRegex, &configRaw, &p.LastSyncAt, &p.CreatedAt, &p.UpdatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Platform{}, ErrNotFound
	}
	if len(configRaw) > 0 && string(configRaw) != "{}" {
		p.Config = json.RawMessage(configRaw)
	}
	return p, err
}

func (d *DB) ListPlatforms(ctx context.Context) ([]Platform, error) {
	rows, err := d.Pool.Query(ctx, `SELECT `+platformColumns+` FROM platforms ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Platform{}
	for rows.Next() {
		p, err := scanPlatform(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlatform returns a platform including encrypted credential and session.
func (d *DB) GetPlatform(ctx context.Context, id int64) (Platform, error) {
	return scanPlatform(d.Pool.QueryRow(ctx, `SELECT `+platformColumnsSecret+` FROM platforms WHERE id=$1`, id), true)
}

func (d *DB) CreatePlatform(ctx context.Context, p Platform) (Platform, error) {
	if p.Kind == "" {
		p.Kind = "ctfd"
	}
	if p.AuthMode == "" {
		p.AuthMode = "password"
	}
	if p.Status == "" {
		p.Status = "disconnected"
	}
	config := string(p.Config)
	if strings.TrimSpace(config) == "" {
		config = "{}"
	}
	var id int64
	err := d.Pool.QueryRow(ctx, `INSERT INTO platforms(name,kind,base_url,username,auth_mode,credential,session,status,status_error,auto_solve,auto_submit,flag_regex,config)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb) RETURNING id`,
		p.Name, p.Kind, p.BaseURL, p.Username, p.AuthMode, p.Credential, p.Session, p.Status, p.StatusError,
		p.AutoSolve, p.AutoSubmit, p.FlagRegex, config).Scan(&id)
	if err != nil {
		return Platform{}, err
	}
	return d.GetPlatform(ctx, id)
}

func (d *DB) UpdatePlatform(ctx context.Context, p Platform) error {
	config := string(p.Config)
	if strings.TrimSpace(config) == "" {
		config = "{}"
	}
	ct, err := d.Pool.Exec(ctx, `UPDATE platforms SET name=$2,kind=$3,base_url=$4,username=$5,auth_mode=$6,
		credential=$7,session=$8,status=$9,status_error=$10,auto_solve=$11,auto_submit=$12,flag_regex=$13,
		config=$14::jsonb,last_sync_at=$15,updated_at=now() WHERE id=$1`,
		p.ID, p.Name, p.Kind, p.BaseURL, p.Username, p.AuthMode, p.Credential, p.Session, p.Status, p.StatusError,
		p.AutoSolve, p.AutoSubmit, p.FlagRegex, config, p.LastSyncAt)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) SetPlatformStatus(ctx context.Context, id int64, status, statusErr string) error {
	ct, err := d.Pool.Exec(ctx, `UPDATE platforms SET status=$2,status_error=$3,updated_at=now() WHERE id=$1`, id, status, statusErr)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeletePlatform(ctx context.Context, id int64) error {
	ct, err := d.Pool.Exec(ctx, `DELETE FROM platforms WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

const platformChallengeColumns = `id,platform_id,remote_id,title,category,difficulty,description,value,remote_url,connection_info,files,solved,imported_challenge_id,raw,fetched_at`

func scanPlatformChallenge(row pgx.Row) (PlatformChallenge, error) {
	var c PlatformChallenge
	var filesRaw, raw []byte
	err := row.Scan(&c.ID, &c.PlatformID, &c.RemoteID, &c.Title, &c.Category, &c.Difficulty, &c.Description,
		&c.Value, &c.RemoteURL, &c.ConnectionInfo, &filesRaw, &c.Solved, &c.ImportedChallenge, &raw, &c.FetchedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlatformChallenge{}, ErrNotFound
	}
	if err != nil {
		return PlatformChallenge{}, err
	}
	c.Files = []PlatformFile{}
	if len(filesRaw) > 0 {
		_ = json.Unmarshal(filesRaw, &c.Files)
	}
	if c.Files == nil {
		c.Files = []PlatformFile{}
	}
	c.Raw = json.RawMessage(raw)
	return c, nil
}

func (d *DB) ListPlatformChallenges(ctx context.Context, platformID int64) ([]PlatformChallenge, error) {
	rows, err := d.Pool.Query(ctx, `SELECT `+platformChallengeColumns+` FROM platform_challenges
		WHERE platform_id=$1 ORDER BY solved, category, value DESC, title`, platformID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatformChallenge{}
	for rows.Next() {
		c, err := scanPlatformChallenge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) GetPlatformChallenge(ctx context.Context, platformID int64, remoteID string) (PlatformChallenge, error) {
	return scanPlatformChallenge(d.Pool.QueryRow(ctx, `SELECT `+platformChallengeColumns+`
		FROM platform_challenges WHERE platform_id=$1 AND remote_id=$2`, platformID, remoteID))
}

func (d *DB) UpsertPlatformChallenge(ctx context.Context, c PlatformChallenge) (PlatformChallenge, error) {
	files := c.Files
	if files == nil {
		files = []PlatformFile{}
	}
	raw := string(c.Raw)
	if raw == "" {
		raw = "{}"
	}
	return scanPlatformChallenge(d.Pool.QueryRow(ctx, `INSERT INTO platform_challenges
		(platform_id,remote_id,title,category,difficulty,description,value,remote_url,connection_info,files,solved,raw,fetched_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11,$12::jsonb,now())
		ON CONFLICT (platform_id, remote_id) DO UPDATE SET
			title=EXCLUDED.title,category=EXCLUDED.category,difficulty=EXCLUDED.difficulty,description=EXCLUDED.description,
			value=EXCLUDED.value,remote_url=EXCLUDED.remote_url,connection_info=EXCLUDED.connection_info,files=EXCLUDED.files,
			solved=EXCLUDED.solved,raw=EXCLUDED.raw,fetched_at=now()
		RETURNING `+platformChallengeColumns,
		c.PlatformID, c.RemoteID, c.Title, c.Category, c.Difficulty, c.Description, c.Value, c.RemoteURL,
		c.ConnectionInfo, marshalJSONOr(files, "[]"), c.Solved, raw))
}

func (d *DB) LinkPlatformChallenge(ctx context.Context, platformID int64, remoteID string, challengeID int64) error {
	_, err := d.Pool.Exec(ctx, `UPDATE platform_challenges SET imported_challenge_id=$3
		WHERE platform_id=$1 AND remote_id=$2`, platformID, remoteID, challengeID)
	return err
}

func (d *DB) SetPlatformChallengeSolved(ctx context.Context, platformID int64, remoteID string, solved bool) error {
	_, err := d.Pool.Exec(ctx, `UPDATE platform_challenges SET solved=$3 WHERE platform_id=$1 AND remote_id=$2`,
		platformID, remoteID, solved)
	return err
}
