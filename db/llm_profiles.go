package db

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrActiveProfileDelete = errors.New("cannot delete the active model connection; activate another connection first")
)

type LLMProfile struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Format     string    `json:"format"`
	BaseURL    string    `json:"base_url"`
	Model      string    `json:"model"`
	APIKey     string    `json:"-"`
	APIKeyHint string    `json:"api_key_hint"`
	MaxTokens  int       `json:"max_tokens"`
	IsActive   bool      `json:"is_active"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

const llmProfileColumns = `id,name,format,base_url,model,api_key_hint,max_tokens,is_active,created_at,updated_at`
const llmProfileColumnsKey = `id,name,format,base_url,model,api_key,api_key_hint,max_tokens,is_active,created_at,updated_at`

func apiKeyHint(key string) string {
	if key == "" {
		return ""
	}
	if len(key) >= 4 {
		return "…" + key[len(key)-4:]
	}
	return "set"
}

func scanLLMProfile(row pgx.Row, withKey bool) (LLMProfile, error) {
	var p LLMProfile
	var err error
	if withKey {
		err = row.Scan(&p.ID, &p.Name, &p.Format, &p.BaseURL, &p.Model, &p.APIKey, &p.APIKeyHint, &p.MaxTokens, &p.IsActive, &p.CreatedAt, &p.UpdatedAt)
	} else {
		err = row.Scan(&p.ID, &p.Name, &p.Format, &p.BaseURL, &p.Model, &p.APIKeyHint, &p.MaxTokens, &p.IsActive, &p.CreatedAt, &p.UpdatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return LLMProfile{}, ErrNotFound
	}
	return p, err
}

func (d *DB) ListLLMProfiles(ctx context.Context) ([]LLMProfile, error) {
	rows, err := d.Pool.Query(ctx, `SELECT `+llmProfileColumns+` FROM llm_profiles ORDER BY is_active DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LLMProfile{}
	for rows.Next() {
		p, err := scanLLMProfile(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetLLMProfile returns one profile including its API key for server-side use.
func (d *DB) GetLLMProfile(ctx context.Context, id int64) (LLMProfile, error) {
	return scanLLMProfile(d.Pool.QueryRow(ctx, `SELECT `+llmProfileColumnsKey+` FROM llm_profiles WHERE id=$1`, id), true)
}

func (d *DB) ActiveLLMProfile(ctx context.Context) (LLMProfile, error) {
	return scanLLMProfile(d.Pool.QueryRow(ctx, `SELECT `+llmProfileColumnsKey+` FROM llm_profiles WHERE is_active LIMIT 1`), true)
}

func (d *DB) CountLLMProfiles(ctx context.Context) (int, error) {
	var n int
	err := d.Pool.QueryRow(ctx, `SELECT count(*) FROM llm_profiles`).Scan(&n)
	return n, err
}

// SaveLLMProfile inserts or updates a profile. The caller passes the final API
// key (existing key preserved on edits when unchanged) and the DB only stores a
// short hint for display.
func (d *DB) SaveLLMProfile(ctx context.Context, p LLMProfile) (LLMProfile, error) {
	p.Name = strings.TrimSpace(p.Name)
	hint := apiKeyHint(p.APIKey)
	if p.ID == 0 {
		var id int64
		err := d.Pool.QueryRow(ctx, `INSERT INTO llm_profiles(name,format,base_url,model,api_key,api_key_hint,max_tokens)
			VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
			p.Name, p.Format, p.BaseURL, p.Model, p.APIKey, hint, p.MaxTokens).Scan(&id)
		if err != nil {
			return LLMProfile{}, err
		}
		return d.GetLLMProfile(ctx, id)
	}
	_, err := d.Pool.Exec(ctx, `UPDATE llm_profiles SET name=$2,format=$3,base_url=$4,model=$5,api_key=$6,api_key_hint=$7,max_tokens=$8,updated_at=now()
		WHERE id=$1`, p.ID, p.Name, p.Format, p.BaseURL, p.Model, p.APIKey, hint, p.MaxTokens)
	if err != nil {
		return LLMProfile{}, err
	}
	return d.GetLLMProfile(ctx, p.ID)
}

func (d *DB) SetActiveLLMProfile(ctx context.Context, id int64) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var exists int64
	err = tx.QueryRow(ctx, `SELECT id FROM llm_profiles WHERE id=$1 FOR UPDATE`, id).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE llm_profiles SET is_active=false, updated_at=now() WHERE is_active AND id<>$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE llm_profiles SET is_active=true, updated_at=now() WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (d *DB) DeleteLLMProfile(ctx context.Context, id int64) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var active bool
	err = tx.QueryRow(ctx, `SELECT is_active FROM llm_profiles WHERE id=$1 FOR UPDATE`, id).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if active {
		return ErrActiveProfileDelete
	}
	if _, err := tx.Exec(ctx, `DELETE FROM llm_profiles WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// IsUniqueViolation reports a PostgreSQL unique constraint violation.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
