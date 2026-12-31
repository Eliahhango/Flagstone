package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ApprovedScopeEntry is a host:port/protocol pair an operator approved for a run.
type ApprovedScopeEntry struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

type SolverRun struct {
	ID                int64                `json:"id"`
	ChallengeID       int64                `json:"challenge_id"`
	ChallengeTitle    string               `json:"challenge_title"`
	ChallengeCategory string               `json:"challenge_category"`
	Instructions      string               `json:"instructions"`
	Status            string               `json:"status"`
	MaxSteps          int                  `json:"max_steps"`
	StepsUsed         int                  `json:"steps_used"`
	Model             string               `json:"model"`
	ProfileName       string               `json:"profile_name"`
	TotalTokens       int                  `json:"total_tokens"`
	FlagCandidate     string               `json:"flag_candidate"`
	FlagVerified      bool                 `json:"flag_verified"`
	WriteupPath       string               `json:"writeup_path"`
	Summary           string               `json:"summary"`
	Error             string               `json:"error"`
	ApprovalID        *int64               `json:"approval_id,omitempty"`
	ApprovedScope     []ApprovedScopeEntry `json:"approved_scope"`
	PendingAction     string               `json:"-"`
	CreatedAt         time.Time            `json:"created_at"`
	UpdatedAt         time.Time            `json:"updated_at"`
	StartedAt         *time.Time           `json:"started_at,omitempty"`
	FinishedAt        *time.Time           `json:"finished_at,omitempty"`
}

type SolverStep struct {
	ID         int64     `json:"id"`
	RunID      int64     `json:"run_id"`
	StepNumber int       `json:"step_number"`
	Kind       string    `json:"kind"`
	Thought    string    `json:"thought"`
	Action     string    `json:"action"`
	Input      string    `json:"input"`
	Output     string    `json:"output"`
	DurationMS int       `json:"duration_ms"`
	Tokens     int       `json:"tokens"`
	Error      string    `json:"error"`
	CreatedAt  time.Time `json:"created_at"`
}

type RunApproval struct {
	ID          int64      `json:"id"`
	ChallengeID int64      `json:"challenge_id"`
	RunID       int64      `json:"run_id"`
	Action      string     `json:"action"`
	Payload     string     `json:"payload"`
	Status      string     `json:"status"`
	Note        string     `json:"note"`
	RequestedAt time.Time  `json:"requested_at"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
}

const solverRunColumns = `id,challenge_id,challenge_title,challenge_category,instructions,status,max_steps,steps_used,model,profile_name,total_tokens,flag_candidate,flag_verified,writeup_path,summary,error,approval_id,pending_action,created_at,updated_at,started_at,finished_at,approved_scope`

func scanSolverRun(row pgx.Row) (SolverRun, error) {
	var r SolverRun
	var scopeRaw []byte
	err := row.Scan(&r.ID, &r.ChallengeID, &r.ChallengeTitle, &r.ChallengeCategory, &r.Instructions, &r.Status,
		&r.MaxSteps, &r.StepsUsed, &r.Model, &r.ProfileName, &r.TotalTokens, &r.FlagCandidate, &r.FlagVerified,
		&r.WriteupPath, &r.Summary, &r.Error, &r.ApprovalID, &r.PendingAction, &r.CreatedAt, &r.UpdatedAt, &r.StartedAt, &r.FinishedAt, &scopeRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return SolverRun{}, ErrNotFound
	}
	if err == nil {
		if len(scopeRaw) > 0 {
			if jerr := json.Unmarshal(scopeRaw, &r.ApprovedScope); jerr != nil {
				return SolverRun{}, fmt.Errorf("decode approved_scope: %w", jerr)
			}
		}
		if r.ApprovedScope == nil {
			r.ApprovedScope = []ApprovedScopeEntry{}
		}
	}
	return r, err
}

func (d *DB) CreateSolverRun(ctx context.Context, challengeID int64, title, category, instructions string, maxSteps int) (SolverRun, error) {
	r, err := scanSolverRun(d.Pool.QueryRow(ctx, `INSERT INTO solver_runs(challenge_id,challenge_title,challenge_category,instructions,max_steps,status)
		VALUES($1,$2,$3,$4,$5,'queued') RETURNING `+solverRunColumns,
		challengeID, title, category, instructions, maxSteps))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return SolverRun{}, ErrRunActive
	}
	return r, err
}

func (d *DB) UpdateSolverRun(ctx context.Context, r SolverRun) error {
	scope := r.ApprovedScope
	if scope == nil {
		scope = []ApprovedScopeEntry{}
	}
	scopeJSON, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	_, err = d.Pool.Exec(ctx, `UPDATE solver_runs SET status=$2,steps_used=$3,model=$4,profile_name=$5,total_tokens=$6,
		flag_candidate=$7,flag_verified=$8,writeup_path=$9,summary=$10,error=$11,approval_id=$12,pending_action=$13,
		updated_at=now(),started_at=$14,finished_at=$15,max_steps=$16,approved_scope=$17::jsonb WHERE id=$1`,
		r.ID, r.Status, r.StepsUsed, r.Model, r.ProfileName, r.TotalTokens, r.FlagCandidate, r.FlagVerified, r.WriteupPath,
		r.Summary, r.Error, r.ApprovalID, r.PendingAction, r.StartedAt, r.FinishedAt, r.MaxSteps, string(scopeJSON))
	return err
}

func (d *DB) GetSolverRun(ctx context.Context, id int64) (SolverRun, error) {
	return scanSolverRun(d.Pool.QueryRow(ctx, `SELECT `+solverRunColumns+` FROM solver_runs WHERE id=$1`, id))
}

func (d *DB) ListSolverRuns(ctx context.Context, challengeID int64, limit int) ([]SolverRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var rows pgx.Rows
	var err error
	if challengeID > 0 {
		rows, err = d.Pool.Query(ctx, `SELECT `+solverRunColumns+` FROM solver_runs WHERE challenge_id=$1 ORDER BY id DESC LIMIT $2`, challengeID, limit)
	} else {
		rows, err = d.Pool.Query(ctx, `SELECT `+solverRunColumns+` FROM solver_runs ORDER BY id DESC LIMIT $1`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SolverRun{}
	for rows.Next() {
		r, err := scanSolverRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) AddSolverStep(ctx context.Context, st SolverStep) (SolverStep, error) {
	err := d.Pool.QueryRow(ctx, `INSERT INTO solver_steps(run_id,step_number,kind,thought,action,input,output,duration_ms,tokens,error)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id,created_at`,
		st.RunID, st.StepNumber, st.Kind, st.Thought, st.Action, st.Input, st.Output, st.DurationMS, st.Tokens, st.Error).
		Scan(&st.ID, &st.CreatedAt)
	return st, err
}

func (d *DB) ListSolverSteps(ctx context.Context, runID int64) ([]SolverStep, error) {
	rows, err := d.Pool.Query(ctx, `SELECT id,run_id,step_number,kind,thought,action,input,output,duration_ms,tokens,error,created_at
		FROM solver_steps WHERE run_id=$1 ORDER BY id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SolverStep{}
	for rows.Next() {
		var st SolverStep
		if err := rows.Scan(&st.ID, &st.RunID, &st.StepNumber, &st.Kind, &st.Thought, &st.Action, &st.Input, &st.Output, &st.DurationMS, &st.Tokens, &st.Error, &st.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// RecoverInterruptedSolverRuns marks queued/running/awaiting_approval runs paused
// after a restart so no run is silently stuck claiming progress. Paused runs
// can be resumed explicitly through the resume endpoint.
func (d *DB) RecoverInterruptedSolverRuns(ctx context.Context) (int64, error) {
	tag, err := d.Pool.Exec(ctx, `UPDATE solver_runs SET status='paused', error='interrupted by server restart; resume to continue',
		pending_action='', updated_at=now()
		WHERE status IN ('queued','running','awaiting_approval')`)
	if err != nil {
		return 0, err
	}
	// Close any pending approvals tied to the paused runs.
	_, _ = d.Pool.Exec(ctx, `UPDATE approvals SET status='cancelled', note='run paused by server restart', decided_at=now()
		WHERE status='pending' AND run_id IN (SELECT id FROM solver_runs WHERE status='paused')`)
	return tag.RowsAffected(), nil
}

const approvalColumns = `id,challenge_id,run_id,action,payload,status,note,requested_at,decided_at`

func scanRunApproval(row pgx.Row) (RunApproval, error) {
	var a RunApproval
	err := row.Scan(&a.ID, &a.ChallengeID, &a.RunID, &a.Action, &a.Payload, &a.Status, &a.Note, &a.RequestedAt, &a.DecidedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RunApproval{}, ErrNotFound
	}
	return a, err
}

func (d *DB) CreateRunApproval(ctx context.Context, challengeID, runID int64, action, payload string) (RunApproval, error) {
	return scanRunApproval(d.Pool.QueryRow(ctx, `INSERT INTO approvals(challenge_id,run_id,action,payload)
		VALUES($1,$2,$3,$4) RETURNING `+approvalColumns, challengeID, runID, action, payload))
}

func (d *DB) GetRunApproval(ctx context.Context, id int64) (RunApproval, error) {
	return scanRunApproval(d.Pool.QueryRow(ctx, `SELECT `+approvalColumns+` FROM approvals WHERE id=$1`, id))
}

func (d *DB) ListRunApprovals(ctx context.Context, status string, limit int) ([]RunApproval, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var rows pgx.Rows
	var err error
	if strings.TrimSpace(status) != "" {
		rows, err = d.Pool.Query(ctx, `SELECT `+approvalColumns+` FROM approvals WHERE status=$1 ORDER BY id DESC LIMIT $2`, status, limit)
	} else {
		rows, err = d.Pool.Query(ctx, `SELECT `+approvalColumns+` FROM approvals ORDER BY id DESC LIMIT $1`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunApproval{}
	for rows.Next() {
		a, err := scanRunApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PauseActiveSolverRuns marks any remaining queued/running/awaiting_approval
// runs paused during a clean server shutdown and cancels their approvals.
func (d *DB) PauseActiveSolverRuns(ctx context.Context) (int64, error) {
	tag, err := d.Pool.Exec(ctx, `UPDATE solver_runs SET status='paused',
		error='interrupted by server shutdown; resume to continue', pending_action='', approval_id=NULL, finished_at=NULL, updated_at=now()
		WHERE status IN ('queued','running','awaiting_approval')`)
	if err != nil {
		return 0, err
	}
	_, _ = d.Pool.Exec(ctx, `UPDATE approvals SET status='cancelled', note='run paused by server shutdown', decided_at=now()
		WHERE status='pending' AND run_id IN (SELECT id FROM solver_runs WHERE status='paused')`)
	return tag.RowsAffected(), nil
}

// CancelPendingRunApprovals cancels every pending approval for one run.
func (d *DB) CancelPendingRunApprovals(ctx context.Context, runID int64, note string) error {
	_, err := d.Pool.Exec(ctx, `UPDATE approvals SET status='cancelled', note=$2, decided_at=now()
		WHERE status='pending' AND run_id=$1`, runID, note)
	return err
}

func (d *DB) DecideRunApproval(ctx context.Context, id int64, status, note string) (RunApproval, error) {
	if status != "approved" && status != "rejected" {
		return RunApproval{}, fmt.Errorf("invalid approval decision")
	}
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return RunApproval{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var a RunApproval
	var err2 error
	a, err2 = scanRunApproval(tx.QueryRow(ctx, `SELECT `+approvalColumns+` FROM approvals WHERE id=$1 FOR UPDATE`, id))
	if err2 != nil {
		return RunApproval{}, err2
	}
	if a.Status != "pending" {
		return RunApproval{}, ErrApprovalNotPending
	}
	if _, err := tx.Exec(ctx, `UPDATE approvals SET status=$2, note=$3, decided_at=now() WHERE id=$1`, id, status, note); err != nil {
		return RunApproval{}, err
	}
	a.Status = status
	a.Note = note
	now := time.Now()
	a.DecidedAt = &now
	if err := tx.Commit(ctx); err != nil {
		return RunApproval{}, err
	}
	return a, nil
}

func (d *DB) PendingApprovalCount(ctx context.Context) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, `SELECT count(*) FROM approvals WHERE status='pending'`).Scan(&n)
	return n, err
}

// MarshalRunPayload is a helper for persisting approval payload JSON.
func MarshalRunPayload(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
