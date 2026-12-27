package solver

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/provider"
)

const MaxStepsLimit = 24

var (
	ErrRunNotActive = errors.New("solver run is not active")
	defaultFlagRe   = regexp.MustCompile(`^[A-Za-z0-9_]+\{[^{}\r\n]{1,300}\}$`)
)

// Service owns challenge workspaces and the bounded autonomous solver loop.
type Service struct {
	store           *db.DB
	manager         *provider.Manager
	workspaceRoot   string
	defaultMaxSteps int
	maxTokens       int

	mu      sync.Mutex
	cancels map[int64]context.CancelFunc
}

func New(store *db.DB, manager *provider.Manager, workspaceRoot string, defaultMaxSteps, maxTokens int) *Service {
	if defaultMaxSteps <= 0 {
		defaultMaxSteps = 6
	}
	if defaultMaxSteps > MaxStepsLimit {
		defaultMaxSteps = MaxStepsLimit
	}
	if maxTokens <= 0 {
		maxTokens = 120000
	}
	return &Service{
		store:           store,
		manager:         manager,
		workspaceRoot:   workspaceRoot,
		defaultMaxSteps: defaultMaxSteps,
		maxTokens:       maxTokens,
		cancels:         map[int64]context.CancelFunc{},
	}
}

func (s *Service) DefaultMaxSteps() int { return s.defaultMaxSteps }

func (s *Service) SetDefaultMaxSteps(n int) {
	if n >= 1 && n <= MaxStepsLimit {
		s.defaultMaxSteps = n
	}
}

// Attachment is a text or base64-encoded file uploaded with a challenge.
type Attachment struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

// ChallengeInput is the user-editable challenge definition.
type ChallengeInput struct {
	Title         string       `json:"title"`
	Category      string       `json:"category"`
	Difficulty    string       `json:"difficulty"`
	Description   string       `json:"description"`
	ExpectedFlag  string       `json:"expected_flag"`
	ClearExpected bool         `json:"clear_expected_flag"`
	FlagRegex     string       `json:"flag_regex"`
	Files         []Attachment `json:"files,omitempty"`
}

func validateChallengeInput(in ChallengeInput, hasExisting bool) (db.Challenge, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return db.Challenge{}, errors.New("title is required")
	}
	if len([]rune(title)) > 120 {
		return db.Challenge{}, errors.New("title exceeds 120 characters")
	}
	category := strings.ToLower(strings.TrimSpace(in.Category))
	if category == "" {
		category = "misc"
	}
	if len([]rune(category)) > 40 || strings.ContainsAny(category, "\r\n") {
		return db.Challenge{}, errors.New("category must be a single label up to 40 characters")
	}
	difficulty := strings.ToLower(strings.TrimSpace(in.Difficulty))
	if difficulty == "" {
		difficulty = "easy"
	}
	switch difficulty {
	case "easy", "medium", "hard", "insane":
	default:
		return db.Challenge{}, errors.New("difficulty must be easy, medium, hard, or insane")
	}
	desc := strings.TrimSpace(in.Description)
	if len([]rune(desc)) > 8000 {
		return db.Challenge{}, errors.New("description exceeds 8000 characters")
	}
	flag := strings.TrimSpace(in.ExpectedFlag)
	if len([]rune(flag)) > 300 {
		return db.Challenge{}, errors.New("expected flag exceeds 300 characters")
	}
	if strings.ContainsAny(flag, "\r\n\x00") {
		return db.Challenge{}, errors.New("expected flag must be a single line")
	}
	rx := strings.TrimSpace(in.FlagRegex)
	if len(rx) > 300 {
		return db.Challenge{}, errors.New("flag_regex exceeds 300 characters")
	}
	if rx != "" {
		if _, err := regexp.Compile(rx); err != nil {
			return db.Challenge{}, fmt.Errorf("flag_regex is invalid: %w", err)
		}
	}
	if hasExisting && flag == "" && !in.ClearExpected {
		// Caller will preserve the stored expected flag.
	}
	if len(in.Files) > MaxAttachments {
		return db.Challenge{}, fmt.Errorf("at most %d attachments are allowed", MaxAttachments)
	}
	return db.Challenge{
		Title: title, Category: category, Difficulty: difficulty, Description: desc,
		ExpectedFlag: flag, FlagRegex: rx,
	}, nil
}

func (s *Service) audit(ctx context.Context, actor, action string, challengeID int64, target string, detail any) {
	var ptr *int64
	if challengeID > 0 {
		ptr = &challengeID
	}
	if _, err := s.store.AppendAudit(ctx, actor, action, ptr, target, detail); err != nil {
		logbuf.Warnf("audit", "append %s failed: %v", action, err)
	}
}

func (s *Service) CreateChallenge(ctx context.Context, actor string, in ChallengeInput) (db.Challenge, error) {
	ch, err := validateChallengeInput(in, false)
	if err != nil {
		return db.Challenge{}, err
	}
	ch.Files = []string{}
	created, err := s.store.CreateChallenge(ctx, ch)
	if err != nil {
		return db.Challenge{}, err
	}
	dir, err := s.challengeDir(created.ID)
	if err != nil {
		return db.Challenge{}, err
	}
	names := []string{}
	for _, f := range in.Files {
		data, derr := decodeAttachment(f)
		if derr != nil {
			_ = s.store.DeleteChallenge(ctx, created.ID)
			_ = os.RemoveAll(dir)
			return db.Challenge{}, derr
		}
		clean, cerr := cleanRelPath(f.Path)
		if cerr != nil {
			_ = s.store.DeleteChallenge(ctx, created.ID)
			_ = os.RemoveAll(dir)
			return db.Challenge{}, fmt.Errorf("attachment %q: %w", f.Path, cerr)
		}
		if len(data) > MaxAttachmentSz {
			_ = s.store.DeleteChallenge(ctx, created.ID)
			_ = os.RemoveAll(dir)
			return db.Challenge{}, fmt.Errorf("attachment %q exceeds %d bytes", inputPath(f), MaxAttachmentSz)
		}
		if err := writeBinaryFile(dir, clean, data); err != nil {
			_ = s.store.DeleteChallenge(ctx, created.ID)
			_ = os.RemoveAll(dir)
			return db.Challenge{}, err
		}
		names = append(names, clean)
	}
	names = db.NormalizeFiles(names)
	if err := s.store.SetChallengeFiles(ctx, created.ID, names); err != nil {
		return db.Challenge{}, err
	}
	created.Files = names
	s.audit(ctx, actor, "challenge.create", created.ID, created.Title, map[string]any{
		"category": created.Category, "difficulty": created.Difficulty,
		"has_expected_flag": created.HasExpectedFlag, "files": names,
	})
	logbuf.Infof("challenge", "created challenge #%d %q (%d files)", created.ID, created.Title, len(names))
	return created, nil
}

func inputPath(f Attachment) string { return f.Path }

func decodeAttachment(f Attachment) ([]byte, error) {
	p := strings.TrimSpace(f.Path)
	if p == "" {
		return nil, errors.New("attachment path is required")
	}
	switch strings.ToLower(strings.TrimSpace(f.Encoding)) {
	case "", "utf8", "text":
		data := []byte(f.Content)
		if len(data) > MaxAttachmentSz {
			return nil, fmt.Errorf("attachment %q exceeds %d bytes", p, MaxAttachmentSz)
		}
		return data, nil
	case "base64":
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(f.Content))
		if err != nil {
			return nil, fmt.Errorf("attachment %q has invalid base64 content", p)
		}
		if len(data) > MaxAttachmentSz {
			return nil, fmt.Errorf("attachment %q exceeds %d bytes", p, MaxAttachmentSz)
		}
		return data, nil
	default:
		return nil, fmt.Errorf("attachment %q encoding must be utf8 or base64", p)
	}
}

func (s *Service) UpdateChallenge(ctx context.Context, actor string, id int64, in ChallengeInput) (db.Challenge, error) {
	existing, err := s.store.GetChallenge(ctx, id)
	if err != nil {
		return db.Challenge{}, err
	}
	ch, err := validateChallengeInput(in, true)
	if err != nil {
		return db.Challenge{}, err
	}
	ch.ID = id
	if in.ClearExpected {
		ch.ExpectedFlag = ""
	} else if ch.ExpectedFlag == "" {
		ch.ExpectedFlag = existing.ExpectedFlag
	}
	ch.Files = existing.Files
	updated, err := s.store.UpdateChallenge(ctx, ch)
	if err != nil {
		return db.Challenge{}, err
	}
	s.audit(ctx, actor, "challenge.update", id, updated.Title, map[string]any{
		"category": updated.Category, "difficulty": updated.Difficulty,
		"has_expected_flag": updated.HasExpectedFlag,
	})
	return updated, nil
}

func (s *Service) DeleteChallenge(ctx context.Context, actor string, id int64) error {
	ch, err := s.store.GetChallenge(ctx, id)
	if err != nil {
		return err
	}
	dir, err := s.challengeDir(id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteChallenge(ctx, id); err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	s.audit(ctx, actor, "challenge.delete", 0, ch.Title, map[string]any{"challenge_id": id})
	return nil
}

func (s *Service) AddChallengeFile(ctx context.Context, actor string, id int64, att Attachment) (db.Challenge, error) {
	ch, err := s.store.GetChallenge(ctx, id)
	if err != nil {
		return db.Challenge{}, err
	}
	if len(ch.Files) >= MaxAttachments {
		return db.Challenge{}, fmt.Errorf("at most %d attachments are allowed", MaxAttachments)
	}
	clean, err := cleanRelPath(att.Path)
	if err != nil {
		return db.Challenge{}, err
	}
	data, err := decodeAttachment(att)
	if err != nil {
		return db.Challenge{}, err
	}
	dir, err := s.challengeDir(id)
	if err != nil {
		return db.Challenge{}, err
	}
	if err := writeBinaryFile(dir, clean, data); err != nil {
		return db.Challenge{}, err
	}
	ch.Files = db.NormalizeFiles(append(ch.Files, clean))
	if err := s.store.SetChallengeFiles(ctx, id, ch.Files); err != nil {
		return db.Challenge{}, err
	}
	s.audit(ctx, actor, "challenge.file.add", id, ch.Title, map[string]any{"path": clean, "bytes": len(data)})
	return ch, nil
}

// ReadChallengeFile returns raw bytes for a challenge workspace file.
func (s *Service) ReadChallengeFile(ctx context.Context, id int64, rel string) ([]byte, error) {
	if _, err := s.store.GetChallenge(ctx, id); err != nil {
		return nil, err
	}
	dir, err := s.challengeDir(id)
	if err != nil {
		return nil, err
	}
	clean, err := cleanRelPath(rel)
	if err != nil {
		return nil, err
	}
	return readRawWithin(dir, clean, MaxAttachmentSz)
}

func readRawWithin(dir, clean string, maxBytes int64) ([]byte, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	abs, err := safeJoin(root, clean)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxBytes)
	}
	return os.ReadFile(abs)
}

func (s *Service) ListChallengeFiles(ctx context.Context, id int64) ([]string, error) {
	if _, err := s.store.GetChallenge(ctx, id); err != nil {
		return nil, err
	}
	dir, err := s.challengeDir(id)
	if err != nil {
		return nil, err
	}
	return listWorkspaceFiles(dir)
}

// StartRun creates a queued persisted solver run and launches the bounded loop.
func (s *Service) StartRun(ctx context.Context, actor string, challengeID int64, maxSteps int, instructions string) (db.SolverRun, error) {
	if !s.manager.Configured() {
		return db.SolverRun{}, provider.ErrNotConfigured
	}
	ch, err := s.store.GetChallenge(ctx, challengeID)
	if err != nil {
		return db.SolverRun{}, err
	}
	if strings.TrimSpace(ch.Description) == "" && len(ch.Files) == 0 {
		return db.SolverRun{}, errors.New("add a challenge description or attachment before starting the solver")
	}
	if maxSteps <= 0 {
		maxSteps = s.defaultMaxSteps
	}
	if maxSteps > MaxStepsLimit {
		maxSteps = MaxStepsLimit
	}
	if maxSteps < 1 {
		maxSteps = 1
	}
	instructions = strings.TrimSpace(instructions)
	if len([]rune(instructions)) > 2000 {
		return db.SolverRun{}, errors.New("instructions exceed 2000 characters")
	}
	run, err := s.store.CreateSolverRun(ctx, ch.ID, ch.Title, ch.Category, instructions, maxSteps)
	if err != nil {
		return db.SolverRun{}, err
	}
	status := s.manager.Status()
	run.Model = status.Model
	run.ProfileName = status.ProfileName
	_ = s.store.UpdateSolverRun(ctx, run)
	s.audit(ctx, actor, "solver.run.start", ch.ID, ch.Title, map[string]any{
		"run_id": run.ID, "max_steps": maxSteps, "model": status.Model, "profile": status.ProfileName,
	})
	logbuf.Infof("solver", "started run #%d for challenge #%d %q (max %d steps)", run.ID, ch.ID, ch.Title, maxSteps)
	s.launch(run.ID)
	return run, nil
}

func (s *Service) launch(runID int64) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[runID] = cancel
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.cancels, runID)
			s.mu.Unlock()
			cancel()
		}()
		defer func() {
			if rec := recover(); rec != nil {
				logbuf.Errorf("solver", "run #%d panicked: %v", runID, rec)
				s.failRun(context.Background(), runID, fmt.Sprintf("internal solver error: %v", rec))
			}
		}()
		s.runLoop(ctx, runID)
	}()
}

func (s *Service) failRun(ctx context.Context, runID int64, msg string) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return
	}
	if run.Status == "cancelled" || run.Status == "solved" || run.Status == "needs_verification" || run.Status == "failed" {
		return
	}
	now := time.Now()
	run.Status = "failed"
	run.Error = msg
	run.PendingAction = ""
	run.FinishedAt = &now
	_ = s.store.UpdateSolverRun(ctx, run)
}

func (s *Service) CancelRun(ctx context.Context, actor string, runID int64) (db.SolverRun, error) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return db.SolverRun{}, err
	}
	switch run.Status {
	case "queued", "running", "awaiting_approval":
	default:
		return db.SolverRun{}, ErrRunNotActive
	}
	s.mu.Lock()
	cancel := s.cancels[runID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	now := time.Now()
	run.Status = "cancelled"
	run.Error = "cancelled by operator"
	run.PendingAction = ""
	run.FinishedAt = &now
	if err := s.store.UpdateSolverRun(ctx, run); err != nil {
		return db.SolverRun{}, err
	}
	// Cancel any pending approvals belonging to this run.
	if approvals, err := s.store.ListRunApprovals(ctx, "pending", 500); err == nil {
		for _, a := range approvals {
			if a.RunID == runID {
				_, _ = s.store.DecideRunApproval(ctx, a.ID, "rejected", "run cancelled")
			}
		}
	}
	s.audit(ctx, actor, "solver.run.cancel", run.ChallengeID, run.ChallengeTitle, map[string]any{"run_id": run.ID})
	logbuf.Warnf("solver", "run #%d cancelled by operator", run.ID)
	return run, nil
}

// DecideApproval records a human decision on a network probe. Approved probes
// run once with a bounded GET and then continue the autonomous loop.
func (s *Service) DecideApproval(ctx context.Context, actor string, approvalID int64, approve bool, note string) (db.RunApproval, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 500 {
		return db.RunApproval{}, errors.New("note exceeds 500 characters")
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	approval, err := s.store.DecideRunApproval(ctx, approvalID, status, note)
	if err != nil {
		return db.RunApproval{}, err
	}
	run, err := s.store.GetSolverRun(ctx, approval.RunID)
	if err != nil {
		return db.RunApproval{}, err
	}
	s.audit(ctx, actor, "approval.decide", run.ChallengeID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
		"approval_id": approval.ID, "run_id": run.ID, "action": approval.Action, "decision": approval.Status, "note": note,
	})
	if !approve {
		now := time.Now()
		run.Status = "failed"
		run.Error = "http_probe was rejected by a human reviewer"
		run.PendingAction = ""
		run.ApprovalID = nil
		run.FinishedAt = &now
		_ = s.store.UpdateSolverRun(ctx, run)
		_, _ = s.store.AddSolverStep(ctx, db.SolverStep{
			RunID: run.ID, StepNumber: run.StepsUsed, Kind: "approval", Action: approval.Action,
			Input: approval.Payload, Output: "rejected by human reviewer" + noteSuffix(note), Error: "approval rejected",
		})
		logbuf.Warnf("solver", "run #%d network probe #%d rejected", run.ID, approval.ID)
		return approval, nil
	}
	if run.Status != "awaiting_approval" {
		return approval, errors.New("run is no longer awaiting approval")
	}
	var pending plan
	if err := json.Unmarshal([]byte(run.PendingAction), &pending); err != nil ||
		(pending.Action != "http_probe" && pending.Action != "tcp_probe") {
		now := time.Now()
		run.Status = "failed"
		run.Error = "approved action payload was invalid"
		run.PendingAction = ""
		run.FinishedAt = &now
		_ = s.store.UpdateSolverRun(ctx, run)
		return approval, nil
	}
	start := time.Now()
	var out string
	if pending.Action == "tcp_probe" {
		out, err = executeTCPProbe(ctx, pending)
	} else {
		out, err = executeHTTPProbe(ctx, pending)
	}
	step := db.SolverStep{
		RunID: run.ID, StepNumber: run.StepsUsed, Kind: pending.Action, Action: pending.Action,
		Input: planInput(pending), Output: truncateText(out, MaxOutputBytes), DurationMS: int(time.Since(start).Milliseconds()),
	}
	if err != nil {
		step.Error = err.Error()
		step.Output = pending.Action + " failed: " + err.Error()
	}
	_, _ = s.store.AddSolverStep(ctx, step)
	run.Status = "running"
	run.PendingAction = ""
	run.ApprovalID = nil
	if err := s.store.UpdateSolverRun(ctx, run); err != nil {
		return approval, err
	}
	logbuf.Infof("solver", "run #%d network probe #%d approved; continuing", run.ID, approval.ID)
	s.launch(run.ID)
	return approval, nil
}

func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

func (s *Service) runLoop(ctx context.Context, runID int64) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		logbuf.Warnf("solver", "load run #%d failed: %v", runID, err)
		return
	}
	if run.Status != "queued" && run.Status != "running" {
		return
	}
	if run.StartedAt == nil {
		now := time.Now()
		run.StartedAt = &now
	}
	run.Status = "running"
	run.PendingAction = ""
	run.ApprovalID = nil
	status := s.manager.Status()
	run.Model = status.Model
	run.ProfileName = status.ProfileName
	if err := s.store.UpdateSolverRun(ctx, run); err != nil {
		logbuf.Warnf("solver", "update run #%d failed: %v", runID, err)
		return
	}
	client, ok := s.manager.CloneForRun(run.MaxSteps+4, s.maxTokens)
	if !ok {
		s.failRun(ctx, run.ID, provider.ErrNotConfigured.Error())
		return
	}

	for {
		if ctx.Err() != nil {
			current, gerr := s.store.GetSolverRun(context.Background(), run.ID)
			if gerr == nil && current.Status != "cancelled" && current.Status != "solved" && current.Status != "needs_verification" && current.Status != "failed" {
				now := time.Now()
				current.Status = "cancelled"
				current.Error = "cancelled"
				current.FinishedAt = &now
				_ = s.store.UpdateSolverRun(context.Background(), current)
			}
			return
		}
		current, gerr := s.store.GetSolverRun(ctx, run.ID)
		if gerr != nil {
			return
		}
		if current.Status == "cancelled" {
			return
		}
		if current.StepsUsed >= current.MaxSteps {
			now := time.Now()
			current.Status = "exhausted"
			current.Error = fmt.Sprintf("step budget exhausted (%d/%d) without a verified flag", current.StepsUsed, current.MaxSteps)
			current.FinishedAt = &now
			current.PendingAction = ""
			_ = s.store.UpdateSolverRun(ctx, current)
			s.audit(context.Background(), "solver", "solver.run.exhausted", current.ChallengeID, current.ChallengeTitle, map[string]any{"run_id": current.ID})
			logbuf.Warnf("solver", "run #%d exhausted after %d steps", current.ID, current.StepsUsed)
			return
		}
		ch, cerr := s.store.GetChallenge(ctx, current.ChallengeID)
		if cerr != nil {
			s.failRun(ctx, current.ID, "challenge no longer exists")
			return
		}
		dir, derr := s.challengeDir(ch.ID)
		if derr != nil {
			s.failRun(ctx, current.ID, derr.Error())
			return
		}
		files, _ := listWorkspaceFiles(dir)
		steps, _ := s.store.ListSolverSteps(ctx, current.ID)
		prompt := buildPrompt(ch, current, files, steps)
		res, perr := client.Complete(ctx, prompt, 1600)
		if perr != nil {
			if ctx.Err() != nil || errors.Is(perr, context.Canceled) {
				return
			}
			s.failRun(ctx, current.ID, "model call failed: "+perr.Error())
			return
		}
		current.TotalTokens += res.TotalTokens
		current.StepsUsed++
		p, parseErr := parsePlan(res.Content)
		if parseErr != nil {
			_, _ = s.store.AddSolverStep(ctx, db.SolverStep{
				RunID: current.ID, StepNumber: current.StepsUsed, Kind: "plan", Action: "",
				Output: truncateText(res.Content, 1500), Tokens: res.TotalTokens, Error: parseErr.Error(),
			})
			if err := s.store.UpdateSolverRun(ctx, current); err != nil {
				return
			}
			logbuf.Warnf("solver", "run #%d step %d invalid plan: %v", current.ID, current.StepsUsed, parseErr)
			continue
		}
		_, _ = s.store.AddSolverStep(ctx, db.SolverStep{
			RunID: current.ID, StepNumber: current.StepsUsed, Kind: "plan", Thought: p.Thought,
			Action: p.Action, Input: planInput(p), Tokens: res.TotalTokens,
		})
		start := time.Now()
		out := s.executeAction(ctx, ch, current, dir, p)
		step := db.SolverStep{
			RunID: current.ID, StepNumber: current.StepsUsed, Kind: out.kind, Action: p.Action,
			Input: planInput(p), Output: truncateText(out.output, MaxOutputBytes),
			DurationMS: int(time.Since(start).Milliseconds()), Error: out.errText,
		}
		if out.kind == "" {
			step.Kind = p.Action
		}
		_, _ = s.store.AddSolverStep(ctx, step)

		if out.approval != nil {
			current.Status = "awaiting_approval"
			current.ApprovalID = &out.approval.ID
			current.PendingAction = out.pendingAction
			current.Summary = "Waiting for human approval of a network probe"
			if err := s.store.UpdateSolverRun(ctx, current); err != nil {
				logbuf.Warnf("solver", "run #%d save approval state failed: %v", current.ID, err)
			}
			logbuf.Infof("solver", "run #%d awaiting approval #%d for http_probe", current.ID, out.approval.ID)
			return
		}
		if out.finalStatus != "" {
			now := time.Now()
			current.Status = out.finalStatus
			current.FlagCandidate = out.flagCandidate
			current.FlagVerified = out.flagVerified
			current.WriteupPath = out.writeupPath
			current.Summary = out.summary
			current.Error = out.errorText
			current.PendingAction = ""
			current.FinishedAt = &now
			if err := s.store.UpdateSolverRun(ctx, current); err != nil {
				logbuf.Warnf("solver", "run #%d finalize failed: %v", current.ID, err)
				return
			}
			if out.flagVerified {
				_ = s.store.SetChallengeStatus(ctx, ch.ID, "solved")
			}
			s.audit(ctx, "solver", "solver.run."+out.finalStatus, ch.ID, ch.Title, map[string]any{
				"run_id": current.ID, "steps_used": current.StepsUsed, "flag_verified": out.flagVerified,
				"flag_candidate": out.flagCandidate, "tokens": current.TotalTokens, "writeup": out.writeupPath,
			})
			logbuf.Infof("solver", "run #%d finished: %s (verified=%v, steps=%d)", current.ID, out.finalStatus, out.flagVerified, current.StepsUsed)
			return
		}
		if err := s.store.UpdateSolverRun(ctx, current); err != nil {
			s.failRun(ctx, current.ID, "persist solver state failed: "+err.Error())
			return
		}
	}
}

func planInput(p plan) string {
	if p.Action == "write_file" {
		b, _ := json.Marshal(map[string]any{"path": p.Path, "bytes": len(p.Content), "preview": truncateText(p.Content, 300)})
		return string(b)
	}
	if p.Action == "submit" {
		b, _ := json.Marshal(map[string]any{"flag": p.Flag, "writeup_chars": len(p.Writeup), "summary": p.Summary})
		return string(b)
	}
	if p.Action == "http_probe" {
		b, _ := json.Marshal(map[string]any{
			"method": p.Method, "url": p.URL, "headers": p.Headers,
			"body_bytes": len(p.Body), "body_preview": truncateText(p.Body, 300),
		})
		return string(b)
	}
	if p.Action == "tcp_probe" {
		b, _ := json.Marshal(map[string]any{
			"host": p.Host, "port": p.Port, "data_bytes": len(p.Data), "data_preview": truncateText(p.Data, 300),
		})
		return string(b)
	}
	if p.Action == "run_python" {
		b, _ := json.Marshal(map[string]any{"path": p.Path, "args": p.Args, "timeout_seconds": p.TimeoutSeconds})
		return string(b)
	}
	if p.Action == "run_command" {
		b, _ := json.Marshal(map[string]any{"command": p.Command, "timeout_seconds": p.TimeoutSeconds})
		return string(b)
	}
	if p.Action == "search_files" {
		b, _ := json.Marshal(map[string]any{"query": p.Query, "path": p.Path})
		return string(b)
	}
	if p.Path != "" {
		return p.Path
	}
	return ""
}

type actionOutcome struct {
	kind          string
	output        string
	errText       string
	approval      *db.RunApproval
	pendingAction string
	finalStatus   string
	errorText     string
	flagCandidate string
	flagVerified  bool
	writeupPath   string
	summary       string
}

func (s *Service) executeAction(ctx context.Context, ch db.Challenge, run db.SolverRun, dir string, p plan) actionOutcome {
	switch p.Action {
	case "list_files":
		files, err := listWorkspaceFiles(dir)
		if err != nil {
			return actionOutcome{kind: "list_files", output: "list failed", errText: err.Error()}
		}
		b, _ := json.Marshal(files)
		return actionOutcome{kind: "list_files", output: string(b)}
	case "read_file":
		text, err := readTextFile(dir, p.Path, MaxFileBytes)
		if err != nil {
			return actionOutcome{kind: "read_file", output: "read failed", errText: err.Error()}
		}
		return actionOutcome{kind: "read_file", output: text}
	case "write_file":
		n, err := writeTextFile(dir, p.Path, []byte(p.Content))
		if err != nil {
			return actionOutcome{kind: "write_file", output: "write failed", errText: err.Error()}
		}
		return actionOutcome{kind: "write_file", output: fmt.Sprintf("wrote %d bytes to %s", n, p.Path)}
	case "search_files":
		out, err := searchWorkspace(dir, p.Query, p.Path)
		if err != nil {
			return actionOutcome{kind: "search_files", output: "search failed", errText: err.Error()}
		}
		return actionOutcome{kind: "search_files", output: out}
	case "run_python":
		timeout := time.Duration(p.TimeoutSeconds) * time.Second
		out, code, err := runPython(ctx, dir, p.Path, p.Args, timeout)
		if err != nil {
			return actionOutcome{kind: "run_python", output: truncateText(out, MaxOutputBytes), errText: err.Error()}
		}
		body := strings.TrimSpace(out)
		if body == "" {
			body = "(no output)"
		}
		return actionOutcome{kind: "run_python", output: fmt.Sprintf("exit_code=%d\n%s", code, body)}
	case "run_command":
		timeout := time.Duration(p.TimeoutSeconds) * time.Second
		out, code, err := runCommand(ctx, dir, p.Command, timeout)
		if err != nil {
			return actionOutcome{kind: "run_command", output: truncateText(out, MaxOutputBytes), errText: err.Error()}
		}
		body := strings.TrimSpace(out)
		if body == "" {
			body = "(no output)"
		}
		return actionOutcome{kind: "run_command", output: fmt.Sprintf("exit_code=%d\n%s", code, body)}
	case "http_probe":
		if _, err := validateProbeURL(p.URL); err != nil {
			return actionOutcome{kind: "http_probe", output: "invalid URL", errText: err.Error()}
		}
		method, headers, body, err := normalizeHTTPProbe(p.Method, p.Headers, p.Body)
		if err != nil {
			return actionOutcome{kind: "http_probe", output: "invalid HTTP probe", errText: err.Error()}
		}
		p.Method, p.Headers, p.Body = method, headers, body
		payload := db.MarshalRunPayload(map[string]any{
			"url": p.URL, "method": p.Method, "headers": p.Headers, "body": p.Body,
			"thought": p.Thought, "run_id": run.ID,
		})
		approval, err := s.store.CreateRunApproval(ctx, ch.ID, run.ID, "network_probe", payload)
		if err != nil {
			return actionOutcome{kind: "http_probe", output: "could not create approval", errText: err.Error()}
		}
		pending, _ := json.Marshal(p)
		s.audit(ctx, "solver", "approval.request", ch.ID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
			"approval_id": approval.ID, "run_id": run.ID, "url": p.URL, "method": p.Method,
		})
		return actionOutcome{
			kind: "approval", output: fmt.Sprintf("awaiting human approval #%d for %s %s", approval.ID, p.Method, p.URL),
			approval: &approval, pendingAction: string(pending),
		}
	case "tcp_probe":
		host, port, data, err := normalizeTCPProbe(p.Host, p.Port, p.Data)
		if err != nil {
			return actionOutcome{kind: "tcp_probe", output: "invalid TCP probe", errText: err.Error()}
		}
		p.Host, p.Port, p.Data = host, port, data
		payload := db.MarshalRunPayload(map[string]any{
			"host": p.Host, "port": p.Port, "data": p.Data,
			"thought": p.Thought, "run_id": run.ID,
		})
		approval, err := s.store.CreateRunApproval(ctx, ch.ID, run.ID, "tcp_probe", payload)
		if err != nil {
			return actionOutcome{kind: "tcp_probe", output: "could not create approval", errText: err.Error()}
		}
		pending, _ := json.Marshal(p)
		s.audit(ctx, "solver", "approval.request", ch.ID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
			"approval_id": approval.ID, "run_id": run.ID, "host": p.Host, "port": p.Port,
		})
		return actionOutcome{
			kind: "approval", output: fmt.Sprintf("awaiting human approval #%d for TCP %s:%d", approval.ID, p.Host, p.Port),
			approval: &approval, pendingAction: string(pending),
		}
	case "submit":
		return s.handleSubmit(ctx, ch, run, dir, p)
	default:
		return actionOutcome{kind: p.Action, output: "unsupported action", errText: "unsupported action"}
	}
}

func (s *Service) handleSubmit(ctx context.Context, ch db.Challenge, run db.SolverRun, dir string, p plan) actionOutcome {
	flag := strings.TrimSpace(p.Flag)
	if flag == "" {
		return actionOutcome{kind: "submit", output: "submission rejected", errText: "flag is required"}
	}
	if len([]rune(flag)) > 300 || strings.ContainsAny(flag, "\r\n\x00") {
		return actionOutcome{kind: "submit", output: "submission rejected", errText: "flag is invalid"}
	}
	writeupRel, werr := cleanRelPath("writeup.md")
	if werr != nil {
		return actionOutcome{kind: "submit", output: "writeup path error", errText: werr.Error()}
	}
	steps, _ := s.store.ListSolverSteps(ctx, run.ID)
	files, _ := listWorkspaceFiles(dir)
	summary := strings.TrimSpace(p.Summary)
	if len([]rune(summary)) > 300 {
		summary = string([]rune(summary)[:300])
	}
	verified := false
	if strings.TrimSpace(ch.ExpectedFlag) != "" {
		verified = subtle.ConstantTimeCompare([]byte(strings.TrimSpace(ch.ExpectedFlag)), []byte(flag)) == 1
		if !verified {
			return actionOutcome{kind: "submit", output: "Submitted flag did not match the expected flag. Re-examine your evidence and try again."}
		}
	} else {
		re := defaultFlagRe
		if strings.TrimSpace(ch.FlagRegex) != "" {
			if compiled, err := regexp.Compile(ch.FlagRegex); err == nil {
				re = compiled
			}
		}
		if !re.MatchString(flag) {
			return actionOutcome{kind: "submit", output: "Submitted candidate does not match the challenge flag format. Keep working and submit a real flag."}
		}
	}
	writeup := buildWriteup(ch, run, steps, p, flag, files, dir)
	if _, err := writeTextFile(dir, writeupRel, []byte(writeup)); err != nil {
		return actionOutcome{kind: "submit", output: "could not save writeup", errText: err.Error()}
	}
	if verified {
		if summary == "" {
			summary = "Flag verified against the stored expected flag; writeup and PoC saved."
		}
		return actionOutcome{
			kind: "submit", output: "FLAG VERIFIED. Writeup saved to writeup.md.",
			finalStatus: "solved", flagCandidate: flag, flagVerified: true, writeupPath: writeupRel, summary: summary,
		}
	}
	if summary == "" {
		summary = "Candidate flag matches the format but no expected flag was configured for server-side verification."
	}
	return actionOutcome{
		kind: "submit", output: "Candidate flag matches format; saved as needs_verification (no expected flag configured).",
		finalStatus: "needs_verification", flagCandidate: flag, flagVerified: false, writeupPath: writeupRel, summary: summary,
		errorText: "no expected flag configured for exact verification",
	}
}

func buildWriteup(ch db.Challenge, run db.SolverRun, steps []db.SolverStep, p plan, flag string, files []string, dir string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s — Solver Writeup\n\n", ch.Title)
	fmt.Fprintf(&b, "- Category: %s\n- Difficulty: %s\n- Run: #%d\n- Model: %s\n- Steps: %d/%d\n- Flag: `%s`\n\n", ch.Category, ch.Difficulty, run.ID, run.Model, run.StepsUsed, run.MaxSteps, flag)
	b.WriteString("## Challenge\n\n")
	if strings.TrimSpace(ch.Description) != "" {
		b.WriteString(ch.Description + "\n\n")
	}
	b.WriteString("## Method\n\n")
	if strings.TrimSpace(p.Writeup) != "" {
		b.WriteString(strings.TrimSpace(p.Writeup) + "\n\n")
	} else {
		b.WriteString("The solver analysed the local challenge artifacts with confined tools and derived the flag from observed evidence.\n\n")
	}
	b.WriteString("## Reproducible steps\n\n")
	if len(steps) == 0 {
		b.WriteString("No tool steps were recorded.\n\n")
	}
	for _, st := range steps {
		if st.Kind == "plan" {
			fmt.Fprintf(&b, "%d. Model chose `%s` — %s\n", st.StepNumber, st.Action, oneLine(st.Thought, 300))
			continue
		}
		fmt.Fprintf(&b, "   - Tool `%s`", st.Kind)
		if st.Action != "" && st.Action != st.Kind {
			fmt.Fprintf(&b, " (%s)", st.Action)
		}
		if st.Error != "" {
			fmt.Fprintf(&b, " error: %s", oneLine(st.Error, 200))
		}
		fmt.Fprintf(&b, "\n     ```\n%s\n     ```\n", indent(truncateText(strings.TrimSpace(st.Output), 1200), "     "))
	}
	b.WriteString("\n## Workspace artifacts\n\n")
	for _, f := range files {
		if sum, err := fileSHA256(dir, f); err == nil {
			fmt.Fprintf(&b, "- `%s` (sha256 `%s`)\n", f, sum)
		} else {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
	}
	if run.Instructions != "" {
		b.WriteString("\n## Operator instructions\n\n" + run.Instructions + "\n")
	}
	return b.String()
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > max {
		return string([]rune(s)[:max]) + "…"
	}
	return s
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}
