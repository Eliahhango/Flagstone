package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ChallengeService describes an optional local challenge service started in
// isolation for a run. Type is compose, image, or command.
type ChallengeService struct {
	Type        string `json:"type"`
	ComposeFile string `json:"compose_file,omitempty"`
	Image       string `json:"image,omitempty"`
	Command     string `json:"command,omitempty"`
	Ports       []int  `json:"ports,omitempty"`
}

type Challenge struct {
	ID              int64             `json:"id"`
	Title           string            `json:"title"`
	Category        string            `json:"category"`
	Difficulty      string            `json:"difficulty"`
	Description     string            `json:"description"`
	ExpectedFlag    string            `json:"-"`
	HasExpectedFlag bool              `json:"has_expected_flag"`
	FlagRegex       string            `json:"flag_regex"`
	Files           []string          `json:"files"`
	Status          string            `json:"status"`
	PlatformID      *int64            `json:"platform_id,omitempty"`
	PlatformName    string            `json:"platform_name,omitempty"`
	RemoteID        string            `json:"remote_id,omitempty"`
	SourceURL       string            `json:"source_url,omitempty"`
	ConnectionInfo  string            `json:"connection_info,omitempty"`
	Service         *ChallengeService `json:"service,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

const challengeColumns = `id,title,category,difficulty,description,expected_flag,flag_regex,files,status,platform_id,platform_name,remote_id,source_url,connection_info,created_at,updated_at,service`

func scanChallenge(row pgx.Row) (Challenge, error) {
	var c Challenge
	var filesRaw, serviceRaw []byte
	err := row.Scan(&c.ID, &c.Title, &c.Category, &c.Difficulty, &c.Description, &c.ExpectedFlag, &c.FlagRegex, &filesRaw, &c.Status, &c.PlatformID, &c.PlatformName, &c.RemoteID, &c.SourceURL, &c.ConnectionInfo, &c.CreatedAt, &c.UpdatedAt, &serviceRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Challenge{}, ErrNotFound
	}
	if err != nil {
		return Challenge{}, err
	}
	c.HasExpectedFlag = c.ExpectedFlag != ""
	c.Files = []string{}
	if len(filesRaw) > 0 {
		_ = json.Unmarshal(filesRaw, &c.Files)
	}
	if c.Files == nil {
		c.Files = []string{}
	}
	if len(serviceRaw) > 0 {
		var svc ChallengeService
		if err := json.Unmarshal(serviceRaw, &svc); err == nil && svc.Type != "" {
			c.Service = &svc
		}
	}
	return c, nil
}

func (d *DB) CreateChallenge(ctx context.Context, c Challenge) (Challenge, error) {
	files := c.Files
	if files == nil {
		files = []string{}
	}
	raw, err := json.Marshal(files)
	if err != nil {
		return Challenge{}, err
	}
	serviceRaw := "{}"
	if c.Service != nil {
		serviceRaw = marshalJSONOr(c.Service, "{}")
	}
	return scanChallenge(d.Pool.QueryRow(ctx, `INSERT INTO challenges(title,category,difficulty,description,expected_flag,flag_regex,files,platform_id,platform_name,remote_id,source_url,connection_info,service)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,$13::jsonb) RETURNING `+challengeColumns,
		c.Title, c.Category, c.Difficulty, c.Description, c.ExpectedFlag, c.FlagRegex, string(raw), c.PlatformID, c.PlatformName, c.RemoteID, c.SourceURL, c.ConnectionInfo, serviceRaw))
}

func (d *DB) UpdateChallenge(ctx context.Context, c Challenge) (Challenge, error) {
	serviceRaw := "{}"
	if c.Service != nil {
		serviceRaw = marshalJSONOr(c.Service, "{}")
	}
	return scanChallenge(d.Pool.QueryRow(ctx, `UPDATE challenges SET title=$2,category=$3,difficulty=$4,description=$5,
		expected_flag=$6,flag_regex=$7,files=$8::jsonb,service=$9::jsonb,updated_at=now() WHERE id=$1 RETURNING `+challengeColumns,
		c.ID, c.Title, c.Category, c.Difficulty, c.Description, c.ExpectedFlag, c.FlagRegex, string(marshalJSONOr(c.Files, "[]")), serviceRaw))
}

func (d *DB) SetChallengeFiles(ctx context.Context, id int64, files []string) error {
	if files == nil {
		files = []string{}
	}
	ct, err := d.Pool.Exec(ctx, `UPDATE challenges SET files=$2::jsonb, updated_at=now() WHERE id=$1`, id, marshalJSONOr(files, "[]"))
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) SetChallengeStatus(ctx context.Context, id int64, status string) error {
	ct, err := d.Pool.Exec(ctx, `UPDATE challenges SET status=$2, updated_at=now() WHERE id=$1`, id, status)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) GetChallenge(ctx context.Context, id int64) (Challenge, error) {
	return scanChallenge(d.Pool.QueryRow(ctx, `SELECT `+challengeColumns+` FROM challenges WHERE id=$1`, id))
}

func (d *DB) ListChallenges(ctx context.Context) ([]Challenge, error) {
	rows, err := d.Pool.Query(ctx, `SELECT `+challengeColumns+` FROM challenges ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Challenge{}
	for rows.Next() {
		c, err := scanChallenge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) DeleteChallenge(ctx context.Context, id int64) error {
	ct, err := d.Pool.Exec(ctx, `DELETE FROM challenges WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NormalizeFiles deduplicates and preserves order.
func NormalizeFiles(files []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func marshalJSONOr(v any, fallback string) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fallback
	}
	return string(b)
}
