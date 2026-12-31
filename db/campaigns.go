package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// PlatformCampaign tracks an autonomous run across a platform's unsolved
// challenges. Totals are updated as each challenge finishes.
type PlatformCampaign struct {
	ID                 int64      `json:"id"`
	PlatformID         int64      `json:"platform_id"`
	Status             string     `json:"status"`
	MaxSteps           int        `json:"max_steps"`
	MaxAttempts        int        `json:"max_attempts"`
	MaxTokens          int        `json:"max_tokens"`
	MaxDurationMinutes int        `json:"max_duration_minutes"`
	TotalTokens        int        `json:"total_tokens"`
	Total              int        `json:"total"`
	Solved             int        `json:"solved"`
	Failed             int        `json:"failed"`
	Skipped            int        `json:"skipped"`
	CurrentRemoteID    string     `json:"current_remote_id"`
	CurrentTitle       string     `json:"current_title"`
	CurrentChallengeID *int64     `json:"current_challenge_id,omitempty"`
	CurrentRunID       *int64     `json:"current_run_id,omitempty"`
	Error              string     `json:"error"`
	Summary            string     `json:"summary"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	FinishedAt         *time.Time `json:"finished_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

const campaignColumns = `id,platform_id,status,max_steps,max_attempts,max_tokens,max_duration_minutes,total_tokens,total,solved,failed,skipped,current_remote_id,current_title,current_challenge_id,current_run_id,error,summary,started_at,finished_at,created_at,updated_at`

func scanCampaign(row pgx.Row) (PlatformCampaign, error) {
	var c PlatformCampaign
	err := row.Scan(&c.ID, &c.PlatformID, &c.Status, &c.MaxSteps, &c.MaxAttempts, &c.MaxTokens, &c.MaxDurationMinutes, &c.TotalTokens,
		&c.Total, &c.Solved, &c.Failed,
		&c.Skipped, &c.CurrentRemoteID, &c.CurrentTitle, &c.CurrentChallengeID, &c.CurrentRunID, &c.Error, &c.Summary,
		&c.StartedAt, &c.FinishedAt, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlatformCampaign{}, ErrNotFound
	}
	return c, err
}

func (d *DB) CreatePlatformCampaign(ctx context.Context, c PlatformCampaign) (PlatformCampaign, error) {
	return scanCampaign(d.Pool.QueryRow(ctx, `INSERT INTO platform_campaigns(platform_id,status,max_steps,max_attempts,max_tokens,max_duration_minutes)
		VALUES($1,$2,$3,$4,$5,$6) RETURNING `+campaignColumns, c.PlatformID, c.Status, c.MaxSteps, c.MaxAttempts, c.MaxTokens, c.MaxDurationMinutes))
}

func (d *DB) GetPlatformCampaign(ctx context.Context, id int64) (PlatformCampaign, error) {
	return scanCampaign(d.Pool.QueryRow(ctx, `SELECT `+campaignColumns+` FROM platform_campaigns WHERE id=$1`, id))
}

func (d *DB) ListPlatformCampaigns(ctx context.Context, platformID int64, limit int) ([]PlatformCampaign, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := d.Pool.Query(ctx, `SELECT `+campaignColumns+` FROM platform_campaigns
		WHERE platform_id=$1 ORDER BY id DESC LIMIT $2`, platformID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatformCampaign{}
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ActivePlatformCampaign returns a queued/running/waiting campaign for a
// platform, or ErrNotFound.
func (d *DB) ActivePlatformCampaign(ctx context.Context, platformID int64) (PlatformCampaign, error) {
	return scanCampaign(d.Pool.QueryRow(ctx, `SELECT `+campaignColumns+` FROM platform_campaigns
		WHERE platform_id=$1 AND status IN ('queued','running','waiting_approval') ORDER BY id DESC LIMIT 1`, platformID))
}

func (d *DB) UpdatePlatformCampaign(ctx context.Context, c PlatformCampaign) error {
	ct, err := d.Pool.Exec(ctx, `UPDATE platform_campaigns SET
		status=$2,max_steps=$3,max_attempts=$4,max_tokens=$5,max_duration_minutes=$6,total_tokens=$7,
		total=$8,solved=$9,failed=$10,skipped=$11,
		current_remote_id=$12,current_title=$13,current_challenge_id=$14,current_run_id=$15,
		error=$16,summary=$17,started_at=$18,finished_at=$19,updated_at=now() WHERE id=$1`,
		c.ID, c.Status, c.MaxSteps, c.MaxAttempts, c.MaxTokens, c.MaxDurationMinutes, c.TotalTokens,
		c.Total, c.Solved, c.Failed, c.Skipped,
		c.CurrentRemoteID, c.CurrentTitle, c.CurrentChallengeID, c.CurrentRunID,
		c.Error, c.Summary, c.StartedAt, c.FinishedAt)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListPausedPlatformCampaigns returns campaigns paused by a restart, oldest
// first, so the server can resume them when automatic resume is enabled.
func (d *DB) ListPausedPlatformCampaigns(ctx context.Context, limit int) ([]PlatformCampaign, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := d.Pool.Query(ctx, `SELECT `+campaignColumns+` FROM platform_campaigns
		WHERE status='paused' ORDER BY id ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatformCampaign{}
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RecoverInterruptedPlatformCampaigns marks campaigns interrupted by a server
// restart as paused instead of letting them look active forever.
func (d *DB) RecoverInterruptedPlatformCampaigns(ctx context.Context) (int64, error) {
	tag, err := d.Pool.Exec(ctx, `UPDATE platform_campaigns SET status='paused',
		error='interrupted by server restart; resume the campaign to continue', updated_at=now()
		WHERE status IN ('queued','running','waiting_approval')`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
