package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrApprovalNotPending = errors.New("approval is not pending")
	ErrRunActive          = errors.New("an active solver run already exists for this challenge")
)

type AuditEntry struct {
	ID          int64           `json:"id"`
	TS          time.Time       `json:"ts"`
	Actor       string          `json:"actor"`
	Action      string          `json:"action"`
	ChallengeID *int64          `json:"challenge_id,omitempty"`
	Target      string          `json:"target"`
	Detail      json.RawMessage `json:"detail"`
	PrevHash    string          `json:"prev_hash"`
	Hash        string          `json:"hash"`
}

type ProviderUsage struct {
	ID          int64     `json:"id"`
	TS          time.Time `json:"ts"`
	Provider    string    `json:"provider"`
	Model       string    `json:"model"`
	TotalTokens int       `json:"total_tokens"`
	OK          bool      `json:"ok"`
	Error       string    `json:"error"`
}

type ProviderSummary struct {
	Calls       int64 `json:"calls"`
	TotalTokens int64 `json:"total_tokens"`
	FailedCalls int64 `json:"failed_calls"`
}

func (d *DB) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := d.Pool.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.Pool.Exec(ctx, `INSERT INTO settings(key,value,updated_at) VALUES($1,$2,now())
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, key, value)
	return err
}

func canonicalDetail(detail any) ([]byte, error) {
	if detail == nil {
		return []byte("{}"), nil
	}
	if raw, ok := detail.(json.RawMessage); ok {
		return raw, nil
	}
	if s, ok := detail.(string); ok && json.Valid([]byte(s)) {
		return []byte(s), nil
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return nil, fmt.Errorf("marshal audit detail: %w", err)
	}
	return b, nil
}

// AppendAudit appends a hash-chained audit record serialized by an advisory lock.
func (d *DB) AppendAudit(ctx context.Context, actor, action string, challengeID *int64, target string, detail any) (AuditEntry, error) {
	detailBytes, err := canonicalDetail(detail)
	if err != nil {
		return AuditEntry{}, err
	}
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return AuditEntry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(94201428)`); err != nil {
		return AuditEntry{}, err
	}
	var prev string
	err = tx.QueryRow(ctx, `SELECT hash FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&prev)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return AuditEntry{}, err
	}
	sum := sha256.New()
	sum.Write([]byte(prev))
	sum.Write([]byte("\n" + actor + "\n" + action + "\n" + target + "\n"))
	sum.Write(detailBytes)
	hash := hex.EncodeToString(sum.Sum(nil))
	var e AuditEntry
	var detailStr string
	err = tx.QueryRow(ctx, `INSERT INTO audit_log(actor,action,challenge_id,target,detail,prev_hash,hash)
		VALUES($1,$2,$3,$4,$5,$6,$7)
		RETURNING id,ts,actor,action,challenge_id,target,detail,prev_hash,hash`,
		actor, action, challengeID, target, string(detailBytes), prev, hash).
		Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.ChallengeID, &e.Target, &detailStr, &e.PrevHash, &e.Hash)
	if err != nil {
		return AuditEntry{}, err
	}
	e.Detail = json.RawMessage(detailStr)
	if err := tx.Commit(ctx); err != nil {
		return AuditEntry{}, err
	}
	return e, nil
}

func (d *DB) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := d.Pool.Query(ctx, `SELECT id,ts,actor,action,challenge_id,target,detail,prev_hash,hash
		FROM audit_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var detailStr string
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.ChallengeID, &e.Target, &detailStr, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		e.Detail = json.RawMessage(detailStr)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (d *DB) RecordProviderUsage(ctx context.Context, provider, model string, tokens int, ok bool, errMsg string) error {
	_, err := d.Pool.Exec(ctx, `INSERT INTO provider_usage(provider,model,total_tokens,ok,error) VALUES($1,$2,$3,$4,$5)`,
		provider, model, tokens, ok, errMsg)
	return err
}

func (d *DB) ProviderUsageSummary(ctx context.Context) (ProviderSummary, error) {
	var s ProviderSummary
	err := d.Pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(total_tokens),0),
		count(*) FILTER (WHERE ok=false) FROM provider_usage`).Scan(&s.Calls, &s.TotalTokens, &s.FailedCalls)
	return s, err
}

func (d *DB) ListProviderUsage(ctx context.Context, limit int) ([]ProviderUsage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.Pool.Query(ctx, `SELECT id,ts,provider,model,total_tokens,ok,error FROM provider_usage ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProviderUsage{}
	for rows.Next() {
		var u ProviderUsage
		if err := rows.Scan(&u.ID, &u.TS, &u.Provider, &u.Model, &u.TotalTokens, &u.OK, &u.Error); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
