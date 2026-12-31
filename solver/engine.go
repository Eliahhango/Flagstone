package solver

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/notify"
	"github.com/Eliahhango/Flagstone/provider"
)

const (
	// MaxStepsLimit is the default ceiling for a run's step budget. The server
	// can lower or raise it through Config.MaxStepsLimit within a safe bound.
	MaxStepsLimit           = 64
	MaxActionTimeoutSeconds = 600
	defaultCompletionTokens = 4000
	maxPlanParseRetries     = 2
	maxPlanTransportRetries = 1
)

var (
	ErrRunNotActive    = errors.New("solver run is not active")
	ErrRunNotResumable = errors.New("solver run is not resumable")
	errPlanUnparseable = errors.New("model reply could not be parsed as a valid action after retries")
	defaultFlagRe      = regexp.MustCompile(`^[A-Za-z0-9_]+\{[^{}\r\n]{1,300}\}$`)
	// planTransportRetryBackoff is a variable so tests can shorten the wait.
	planTransportRetryBackoff = time.Second
)

// FlagVerifier checks a candidate flag against an external platform (for
// example a connected CTFd/rCTF instance) when the challenge was imported
// from that platform and has no stored expected flag.
type FlagVerifier interface {
	AttemptFlag(ctx context.Context, platformID int64, remoteID, flag string) (bool, error)
}

// Service owns challenge workspaces and the bounded autonomous solver loop.
type Service struct {
	store            *db.DB
	manager          *provider.Manager
	workspaceRoot    string
	defaultMaxSteps  int
	maxStepsLimit    int
	maxTokens        int
	completionTokens int
	resumeStepDelta  int
	skillsDir        string
	verifier         FlagVerifier
	notifier         *notify.Notifier

	sandboxMu    sync.RWMutex
	baseDir      string
	jwtKeyPath   string
	configPath   string
	dbPaths      []string
	egressMode   string
	promptBudget int

	mu           sync.Mutex
	cancels      map[int64]context.CancelFunc
	services     map[int64]*runningService
	proxies      map[int64]*egressProxy
	pausedRuns   map[int64]bool
	shuttingDown bool
}

// SetFlagVerifier installs the optional platform verifier used on submit.
func (s *Service) SetFlagVerifier(v FlagVerifier) { s.verifier = v }

// SetNotifier installs the optional webhook notifier for approval events.
func (s *Service) SetNotifier(n *notify.Notifier) { s.notifier = n }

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
		store:            store,
		manager:          manager,
		workspaceRoot:    workspaceRoot,
		defaultMaxSteps:  defaultMaxSteps,
		maxStepsLimit:    MaxStepsLimit,
		maxTokens:        maxTokens,
		completionTokens: defaultCompletionTokens,
		resumeStepDelta:  MaxStepsLimit / 2,
		cancels:          map[int64]context.CancelFunc{},
		services:         map[int64]*runningService{},
		proxies:          map[int64]*egressProxy{},
		pausedRuns:       map[int64]bool{},
		egressMode:       egressModeServiceOnly,
	}
}

func (s *Service) isShuttingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shuttingDown
}

// Shutdown cancels every active run, waits for the run loops to persist their
// paused state and clean up, then stops any leftover local challenge services
// and egress proxies. Runs become resumable instead of being cancelled.
func (s *Service) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.shuttingDown = true
	cancels := make([]context.CancelFunc, 0, len(s.cancels))
	for _, cancel := range s.cancels {
		cancels = append(cancels, cancel)
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
waitLoop:
	for {
		s.mu.Lock()
		active := len(s.cancels)
		s.mu.Unlock()
		if active == 0 {
			break
		}
		select {
		case <-ctx.Done():
			break waitLoop
		case <-ticker.C:
		}
	}
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if n, err := s.store.PauseActiveSolverRuns(saveCtx); err != nil {
		logbuf.Warnf("solver", "pause remaining runs on shutdown failed: %v", err)
	} else if n > 0 {
		logbuf.Infof("solver", "paused %d remaining run(s) for server shutdown", n)
	}
	saveCancel()
	s.mu.Lock()
	serviceIDs := make([]int64, 0, len(s.services))
	for id := range s.services {
		serviceIDs = append(serviceIDs, id)
	}
	proxyIDs := make([]int64, 0, len(s.proxies))
	for id := range s.proxies {
		proxyIDs = append(proxyIDs, id)
	}
	s.mu.Unlock()
	for _, id := range serviceIDs {
		s.stopChallengeService(id)
	}
	for _, id := range proxyIDs {
		s.StopRunEgressProxy(id)
	}
}

func (s *Service) DefaultMaxSteps() int { return s.defaultMaxSteps }

func (s *Service) StepsLimit() int { return s.maxStepsLimit }

func (s *Service) SetMaxStepsLimit(n int) {
	if n < 1 {
		return
	}
	if n > 256 {
		n = 256
	}
	s.maxStepsLimit = n
	if s.defaultMaxSteps > n {
		s.defaultMaxSteps = n
	}
}

func (s *Service) SetDefaultMaxSteps(n int) {
	if n >= 1 && n <= s.maxStepsLimit {
		s.defaultMaxSteps = n
	}
}

func (s *Service) SetCompletionTokens(n int) {
	if n >= 64 && n <= 32768 {
		s.completionTokens = n
	}
}

func (s *Service) SetResumeStepDelta(n int) {
	if n >= 1 {
		s.resumeStepDelta = n
	}
}

func (s *Service) SetSkillsDir(dir string) {
	s.skillsDir = strings.TrimSpace(dir)
}

func (s *Service) SetPromptBudget(chars int) {
	if chars < 0 {
		chars = 0
	}
	s.promptBudget = chars
}

func (s *Service) PromptBudget() int { return s.promptBudget }

// Attachment is a text or base64-encoded file uploaded with a challenge.
type Attachment struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

// ChallengeInput is the user-editable challenge definition.
type ChallengeInput struct {
	Title          string               `json:"title"`
	Category       string               `json:"category"`
	Difficulty     string               `json:"difficulty"`
	Description    string               `json:"description"`
	ExpectedFlag   string               `json:"expected_flag"`
	ClearExpected  bool                 `json:"clear_expected_flag"`
	FlagRegex      string               `json:"flag_regex"`
	Files          []Attachment         `json:"files,omitempty"`
	PlatformID     int64                `json:"platform_id,omitempty"`
	PlatformName   string               `json:"platform_name,omitempty"`
	RemoteID       string               `json:"remote_id,omitempty"`
	SourceURL      string               `json:"source_url,omitempty"`
	ConnectionInfo string               `json:"connection_info,omitempty"`
	Service        *db.ChallengeService `json:"service,omitempty"`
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
	var platformID *int64
	if in.PlatformID > 0 {
		id := in.PlatformID
		platformID = &id
	}
	sourceURL := strings.TrimSpace(in.SourceURL)
	if len(sourceURL) > 500 {
		sourceURL = sourceURL[:500]
	}
	remoteID := strings.TrimSpace(in.RemoteID)
	if len(remoteID) > 120 {
		remoteID = remoteID[:120]
	}
	platformName := strings.TrimSpace(in.PlatformName)
	if len(platformName) > 120 {
		platformName = platformName[:120]
	}
	connInfo := strings.TrimSpace(in.ConnectionInfo)
	if len([]rune(connInfo)) > 1000 {
		connInfo = string([]rune(connInfo)[:1000])
	}
	svc, err := validateChallengeService(in.Service)
	if err != nil {
		return db.Challenge{}, err
	}
	return db.Challenge{
		Title: title, Category: category, Difficulty: difficulty, Description: desc,
		ExpectedFlag: flag, FlagRegex: rx,
		PlatformID: platformID, PlatformName: platformName, RemoteID: remoteID, SourceURL: sourceURL,
		ConnectionInfo: connInfo, Service: svc,
	}, nil
}

func (s *Service) audit(ctx context.Context, actor, action string, challengeID int64, target string, detail any) {
	if s.store == nil {
		return
	}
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
	verificationWarning := created.ExpectedFlag == "" && created.FlagRegex == ""
	if verificationWarning {
		logbuf.Warnf("challenge", "challenge #%d %q has neither an expected flag nor flag_regex; submissions can only stay needs_verification", created.ID, created.Title)
	}
	s.audit(ctx, actor, "challenge.create", created.ID, created.Title, map[string]any{
		"category": created.Category, "difficulty": created.Difficulty,
		"has_expected_flag": created.HasExpectedFlag, "files": names,
		"verification_warning": verificationWarning,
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
	if in.Service == nil {
		ch.Service = existing.Service
	}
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
	if maxSteps > s.maxStepsLimit {
		maxSteps = s.maxStepsLimit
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
	// Local challenge services make loopback targets part of the approved scope.
	if ch.Service != nil && len(ch.Service.Ports) > 0 {
		auto := make([]db.ApprovedScopeEntry, 0, len(ch.Service.Ports)*2)
		for _, p := range ch.Service.Ports {
			auto = append(auto, db.ApprovedScopeEntry{Host: "127.0.0.1", Port: p, Protocol: "tcp"},
				db.ApprovedScopeEntry{Host: "127.0.0.1", Port: p, Protocol: "http"})
		}
		newScope, added := addScopeEntries(run.ApprovedScope, auto)
		run.ApprovedScope = newScope
		if len(added) > 0 {
			s.audit(ctx, actor, "solver.scope.auto_service", ch.ID, ch.Title, map[string]any{
				"run_id": run.ID, "scope": scopeStrings(added),
			})
		}
	}
	_ = s.store.UpdateSolverRun(ctx, run)
	// Deterministic artifact triage runs before the first model call and is
	// stored as a non-budget step so the prompt carries the facts up front.
	triageOK := false
	if dir, derr := s.challengeDir(ch.ID); derr != nil {
		logbuf.Warnf("solver", "run #%d triage skipped: %v", run.ID, derr)
	} else {
		if copied := prepareELFSupport(dir, ch.Files); len(copied) > 0 {
			logbuf.Infof("solver", "run #%d copied ELF runtime support into workspace: %v", run.ID, copied)
		}
		tctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		triageOut, _, terr := runTriage(tctx, dir)
		cancel()
		tstep := db.SolverStep{RunID: run.ID, StepNumber: 0, Kind: "triage", Action: "triage",
			Output: truncateText(triageOut, MaxOutputBytes)}
		if terr != nil {
			tstep.Error = terr.Error()
			tstep.Output = "triage failed: " + terr.Error()
		} else {
			triageOK = true
		}
		if _, serr := s.store.AddSolverStep(ctx, tstep); serr != nil {
			logbuf.Warnf("solver", "run #%d save triage step failed: %v", run.ID, serr)
		}
	}
	s.audit(ctx, actor, "solver.run.start", ch.ID, ch.Title, map[string]any{
		"run_id": run.ID, "max_steps": maxSteps, "model": status.Model, "profile": status.ProfileName,
		"triage": triageOK,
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

func (s *Service) pauseRequested(runID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pausedRuns[runID]
}

func (s *Service) clearPauseRequest(runID int64) {
	s.mu.Lock()
	delete(s.pausedRuns, runID)
	s.mu.Unlock()
}

// markRunInterrupted persists cancellation or pause for a run whose loop
// context ended before it reached a terminal state.
func (s *Service) markRunInterrupted(runID int64) {
	current, gerr := s.store.GetSolverRun(context.Background(), runID)
	if gerr != nil {
		return
	}
	switch current.Status {
	case "cancelled", "solved", "needs_verification", "failed", "paused", "exhausted":
		return
	}
	operatorPause := s.pauseRequested(runID)
	if operatorPause {
		defer s.clearPauseRequest(runID)
	}
	if s.isShuttingDown() || operatorPause {
		reason := "server_shutdown"
		errText := "interrupted by server shutdown; resume to continue"
		note := "run paused by server shutdown"
		if operatorPause && !s.isShuttingDown() {
			reason = "operator"
			errText = "paused by operator; resume to continue"
			note = "run paused by operator"
		}
		current.Status = "paused"
		current.Error = errText
		current.FinishedAt = nil
		current.PendingAction = ""
		current.ApprovalID = nil
		_ = s.store.UpdateSolverRun(context.Background(), current)
		_ = s.store.CancelPendingRunApprovals(context.Background(), current.ID, note)
		s.audit(context.Background(), "solver", "solver.run.paused", current.ChallengeID, current.ChallengeTitle, map[string]any{
			"run_id": current.ID, "reason": reason,
		})
		logbuf.Infof("solver", "run #%d paused (%s)", current.ID, reason)
		return
	}
	now := time.Now()
	current.Status = "cancelled"
	current.Error = "cancelled"
	current.FinishedAt = &now
	current.PendingAction = ""
	current.ApprovalID = nil
	_ = s.store.UpdateSolverRun(context.Background(), current)
}

func (s *Service) failRun(ctx context.Context, runID int64, msg string) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return
	}
	if run.Status == "cancelled" || run.Status == "solved" || run.Status == "needs_verification" || run.Status == "failed" || run.Status == "paused" || run.Status == "exhausted" {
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
	delete(s.pausedRuns, runID)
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

// PauseRun stops an active or approval-waiting run and keeps it resumable.
// The run keeps its transcript, notes, artifacts, steps, and token usage.
func (s *Service) PauseRun(ctx context.Context, actor string, runID int64) (db.SolverRun, error) {
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return db.SolverRun{}, err
	}
	switch run.Status {
	case "paused":
		return run, nil
	case "queued", "running", "awaiting_approval":
	default:
		return db.SolverRun{}, ErrRunNotActive
	}
	s.mu.Lock()
	if s.pausedRuns == nil {
		s.pausedRuns = map[int64]bool{}
	}
	s.pausedRuns[runID] = true
	cancel := s.cancels[runID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	} else {
		s.markRunInterrupted(runID)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		cur, gerr := s.store.GetSolverRun(ctx, runID)
		if gerr != nil {
			return db.SolverRun{}, gerr
		}
		if cur.Status == "paused" {
			s.audit(ctx, actor, "solver.run.pause", cur.ChallengeID, cur.ChallengeTitle, map[string]any{"run_id": cur.ID})
			return cur, nil
		}
		if time.Now().After(deadline) {
			return cur, errors.New("run did not pause in time")
		}
		select {
		case <-ctx.Done():
			return db.SolverRun{}, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// ResumeRun resumes a paused, failed, exhausted, or cancelled run with a fresh
// step budget delta. It refuses to create a second active run for a challenge.
func (s *Service) ResumeRun(ctx context.Context, actor string, runID int64) (db.SolverRun, error) {
	return s.resumeRun(ctx, actor, runID, 0)
}

// ResumeRunWithDelta resumes a run and adds an explicit step budget. Campaigns
// use it to extend the same run (keeping triage, notes, PoC files and the full
// transcript) across attempts instead of restarting from zero context.
func (s *Service) ResumeRunWithDelta(ctx context.Context, actor string, runID int64, delta int) (db.SolverRun, error) {
	return s.resumeRun(ctx, actor, runID, delta)
}

func (s *Service) resumeRun(ctx context.Context, actor string, runID int64, delta int) (db.SolverRun, error) {
	if !s.manager.Configured() {
		return db.SolverRun{}, provider.ErrNotConfigured
	}
	run, err := s.store.GetSolverRun(ctx, runID)
	if err != nil {
		return db.SolverRun{}, err
	}
	previous := run.Status
	switch run.Status {
	case "paused", "failed", "exhausted", "cancelled":
	default:
		return db.SolverRun{}, ErrRunNotResumable
	}
	runs, lerr := s.store.ListSolverRuns(ctx, run.ChallengeID, 100)
	if lerr != nil {
		return db.SolverRun{}, lerr
	}
	for _, other := range runs {
		if other.ID == run.ID {
			continue
		}
		switch other.Status {
		case "queued", "running", "awaiting_approval", "paused":
			return db.SolverRun{}, db.ErrRunActive
		}
	}
	if delta < 1 {
		delta = s.resumeStepDelta
	}
	if delta < 1 {
		delta = 1
	}
	base := run.StepsUsed
	if run.MaxSteps > base {
		base = run.MaxSteps
	}
	run.MaxSteps = base + delta
	run.Status = "queued"
	run.Error = ""
	run.FinishedAt = nil
	run.PendingAction = ""
	run.ApprovalID = nil
	s.clearPauseRequest(run.ID)
	if err := s.store.UpdateSolverRun(ctx, run); err != nil {
		return db.SolverRun{}, err
	}
	s.audit(ctx, actor, "solver.run.resume", run.ChallengeID, run.ChallengeTitle, map[string]any{
		"run_id": run.ID, "previous_status": previous, "max_steps": run.MaxSteps, "steps_used": run.StepsUsed, "step_delta": delta,
	})
	logbuf.Infof("solver", "run #%d resumed from %s (max %d steps)", run.ID, previous, run.MaxSteps)
	s.launch(run.ID)
	return run, nil
}

// DecideApproval records a human decision on a network probe or session.
// Approved actions run with their scope added to the run and then continue the
// autonomous loop.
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
		if strings.HasPrefix(note, "approval timed out") {
			run.Error = note
		} else {
			run.Error = approval.Action + " was rejected by a human reviewer"
		}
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
		(pending.Action != "http_probe" && pending.Action != "tcp_probe" && pending.Action != "http_session" &&
			pending.Action != "tcp_session" && pending.Action != "port_scan" && pending.Action != "http_fuzz") {
		now := time.Now()
		run.Status = "failed"
		run.Error = "approved action payload was invalid"
		run.PendingAction = ""
		run.FinishedAt = &now
		_ = s.store.UpdateSolverRun(ctx, run)
		return approval, nil
	}
	targets, serr := sessionScopeEntries(pending)
	if serr != nil {
		now := time.Now()
		run.Status = "failed"
		run.Error = "approved action scope was invalid: " + serr.Error()
		run.PendingAction = ""
		run.FinishedAt = &now
		_ = s.store.UpdateSolverRun(ctx, run)
		return approval, nil
	}
	newScope, added := addScopeEntries(run.ApprovedScope, targets)
	run.ApprovedScope = newScope
	if proxy := s.proxyForRun(run.ID); proxy != nil {
		proxy.setScope(run.ApprovedScope)
	}
	if len(added) > 0 {
		s.audit(ctx, actor, "solver.scope.approve", run.ChallengeID, fmt.Sprintf("run:%d", run.ID), map[string]any{
			"run_id": run.ID, "approval_id": approval.ID, "scope": scopeStrings(added),
		})
	}
	// Operator approval may arrive right as the browser tab closes. Run the
	// approved action with a context that is not cancelled by the HTTP request
	// ending, so an approved action still finishes and is persisted honestly.
	execCtx := context.WithoutCancel(ctx)
	start := time.Now()
	sessionDir, _ := s.challengeDir(run.ChallengeID)
	var out string
	switch pending.Action {
	case "tcp_probe":
		probeStart := time.Now()
		out, err = executeTCPProbe(execCtx, pending)
		tcpErr := ""
		if err != nil {
			tcpErr = err.Error()
		}
		recordTraffic(sessionDir, TrafficRecord{RunID: run.ID, Action: "tcp_probe",
			Target:        net.JoinHostPort(pending.Host, fmt.Sprintf("%d", pending.Port)),
			RequestSHA256: sha256Hex([]byte(pending.Data)), RequestBytes: len(pending.Data),
			ResponsePreview: previewText([]byte(out), 500), Error: tcpErr,
			DurationMS: int(time.Since(probeStart).Milliseconds())})
	case "http_session":
		out, err = executeHTTPSessionCore(execCtx, pending, run.ApprovedScope, sessionDir, run.ID)
		if err == nil {
			s.auditSessionPersist(execCtx, run, sessionDir)
		}
	case "tcp_session":
		out, err = executeTCPSessionCore(execCtx, pending, sessionDir, run.ID)
	case "port_scan":
		out, err = executePortScan(execCtx, pending, sessionDir, run.ID)
	case "http_fuzz":
		out, err = executeHTTPFuzz(execCtx, pending, run.ApprovedScope, sessionDir, run.ID)
	default:
		out, err = executeHTTPProbeCore(execCtx, pending, run.ApprovedScope, sessionDir, run.ID)
	}
	step := db.SolverStep{
		RunID: run.ID, StepNumber: run.StepsUsed, Kind: pending.Action, Action: pending.Action,
		Input: planInput(pending), Output: truncateText(out, MaxOutputBytes), DurationMS: int(time.Since(start).Milliseconds()),
	}
	if err != nil {
		step.Error = err.Error()
		step.Output = pending.Action + " failed: " + err.Error() + "\n" + out
	}
	_, _ = s.store.AddSolverStep(execCtx, step)
	run.Status = "running"
	run.PendingAction = ""
	run.ApprovalID = nil
	if err := s.store.UpdateSolverRun(execCtx, run); err != nil {
		return approval, err
	}
	logbuf.Infof("solver", "run #%d network action %q approval #%d approved; continuing", run.ID, pending.Action, approval.ID)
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
	run, err := s.store.GetSolverRun(context.Background(), runID)
	if err != nil {
		logbuf.Warnf("solver", "load run #%d failed: %v", runID, err)
		return
	}
	if run.Status != "queued" && run.Status != "running" {
		return
	}
	if ctx.Err() != nil {
		s.markRunInterrupted(runID)
		return
	}
	if run.TotalTokens >= s.maxTokens {
		now := time.Now()
		run.Status = "exhausted"
		run.Error = fmt.Sprintf("token budget exhausted (%d/%d) without a verified flag", run.TotalTokens, s.maxTokens)
		run.PendingAction = ""
		run.ApprovalID = nil
		run.FinishedAt = &now
		if err := s.store.UpdateSolverRun(ctx, run); err != nil {
			logbuf.Warnf("solver", "update token-exhausted run #%d failed: %v", runID, err)
		}
		s.audit(context.Background(), "solver", "solver.run.exhausted", run.ChallengeID, run.ChallengeTitle, map[string]any{
			"run_id": run.ID, "reason": "token_budget", "total_tokens": run.TotalTokens, "max_tokens": s.maxTokens,
		})
		logbuf.Warnf("solver", "run #%d exhausted token budget (%d/%d)", run.ID, run.TotalTokens, s.maxTokens)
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
	startCh, cerr := s.store.GetChallenge(ctx, run.ChallengeID)
	if cerr != nil {
		s.failRun(ctx, run.ID, "challenge no longer exists")
		return
	}
	if _, serr := s.startChallengeService(ctx, startCh, run.ID); serr != nil {
		s.audit(ctx, "solver", "solver.service.failed", startCh.ID, startCh.Title, map[string]any{"run_id": run.ID, "error": serr.Error()})
		s.failRun(ctx, run.ID, "challenge service failed to start: "+serr.Error())
		return
	}
	defer s.stopChallengeService(run.ID)
	if proxy, perr := s.StartRunEgressProxy(run.ID, run.ApprovedScope); perr != nil {
		s.audit(ctx, "solver", "solver.egress.proxy.failed", startCh.ID, startCh.Title, map[string]any{"run_id": run.ID, "error": perr.Error()})
		s.failRun(ctx, run.ID, "egress proxy failed to start: "+perr.Error())
		return
	} else if proxy != nil {
		s.audit(ctx, "solver", "solver.egress.proxy.start", startCh.ID, startCh.Title, map[string]any{
			"run_id": run.ID, "addr": proxy.Addr(), "mode": s.EgressMode(), "scope": scopeStrings(run.ApprovedScope),
		})
		logbuf.Infof("solver", "run #%d egress proxy listening on %s (mode=%s)", run.ID, proxy.Addr(), s.EgressMode())
		defer func() {
			s.StopRunEgressProxy(run.ID)
			s.audit(context.Background(), "solver", "solver.egress.proxy.stop", startCh.ID, startCh.Title, map[string]any{
				"run_id": run.ID, "addr": proxy.Addr(),
			})
		}()
	}
	// Each remaining step may use up to 1 initial model call + 2 parse-retry
	// calls, plus one report-writer call after a flag submission. The token
	// budget is cumulative for the whole run across resumes.
	remainingTokens := s.maxTokens - run.TotalTokens
	if remainingTokens <= 0 {
		s.failRun(ctx, run.ID, fmt.Sprintf("token budget exhausted (%d/%d)", run.TotalTokens, s.maxTokens))
		return
	}
	remainingSteps := run.MaxSteps - run.StepsUsed
	if remainingSteps < 1 {
		remainingSteps = 1
	}
	client, ok := s.manager.CloneForRun(remainingSteps*3+1, remainingTokens)
	if !ok {
		s.failRun(ctx, run.ID, provider.ErrNotConfigured.Error())
		return
	}

	for {
		if ctx.Err() != nil {
			s.markRunInterrupted(run.ID)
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
		prompt := buildPromptWithBudget(ch, current, files, steps, dir, s.loadPlaybookIndex(ch), s.promptBudget) +
			evidenceGraphPromptSection(ch, dir, files, steps) + s.servicePromptSection(current.ID)
		completionTokens := s.completionTokens
		if completionTokens == defaultCompletionTokens {
			if profileMax := s.manager.MaxOutputTokens(); profileMax > 0 {
				completionTokens = profileMax
			}
		}
		planResult, planErr := requestValidPlan(ctx, client, prompt, completionTokens, fmt.Sprintf("run #%d step %d", current.ID, current.StepsUsed+1))
		current.TotalTokens += planResult.Tokens
		if ctx.Err() != nil || errors.Is(planErr, context.Canceled) {
			if planResult.Tokens > 0 {
				_ = s.store.UpdateSolverRun(context.Background(), current)
			}
			s.markRunInterrupted(run.ID)
			return
		}
		if planErr != nil && !errors.Is(planErr, errPlanUnparseable) {
			s.failRun(ctx, current.ID, "model call failed: "+planErr.Error())
			return
		}
		// Parse-before-count: the step budget is only charged once a valid
		// action is parsed, or after all parse-retry attempts still fail.
		if errors.Is(planErr, errPlanUnparseable) {
			current.StepsUsed++
			_, _ = s.store.AddSolverStep(ctx, db.SolverStep{
				RunID: current.ID, StepNumber: current.StepsUsed, Kind: "plan", Action: "",
				Output: truncateText(planResult.Raw, 4000), Tokens: planResult.Tokens, Error: planResult.ParseErr.Error(),
			})
			if err := s.store.UpdateSolverRun(ctx, current); err != nil {
				if ctx.Err() != nil {
					s.markRunInterrupted(current.ID)
				}
				return
			}
			logbuf.Warnf("solver", "run #%d step %d unparseable reply after %d attempts: %v", current.ID, current.StepsUsed, planResult.Attempts, planResult.ParseErr)
			continue
		}
		current.StepsUsed++
		p := planResult.Plan
		_, _ = s.store.AddSolverStep(ctx, db.SolverStep{
			RunID: current.ID, StepNumber: current.StepsUsed, Kind: "plan", Thought: p.Thought,
			Action: p.Action, Input: planInput(p), Tokens: planResult.Tokens,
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
			if s.notifier != nil {
				s.notifier.Notify(ctx, "approval.requested", map[string]any{
					"approval_id": out.approval.ID, "run_id": current.ID, "challenge_id": ch.ID,
					"challenge_title": ch.Title, "action": out.approval.Action,
				})
			}
			return
		}
		if out.finalStatus != "" {
			if out.finalStatus == "solved" || out.finalStatus == "needs_verification" {
				reportRun := current
				reportRun.Status = out.finalStatus
				reportRun.FlagCandidate = out.flagCandidate
				reportRun.FlagVerified = out.flagVerified
				reportRun.WriteupPath = out.writeupPath
				reportRun.Summary = out.summary
				reportRun.Error = out.errorText
				tokens, rerr := s.writeAutoFindingReport(ctx, client, ch, reportRun)
				current.TotalTokens += tokens
				if rerr != nil {
					logbuf.Warnf("solver", "run #%d detailed report writer fell back to the generated report: %v", current.ID, rerr)
				}
			}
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
				if ctx.Err() != nil {
					s.markRunInterrupted(current.ID)
				}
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
			if ctx.Err() != nil {
				s.markRunInterrupted(current.ID)
				return
			}
			s.failRun(ctx, current.ID, "persist solver state failed: "+err.Error())
			return
		}
	}
}

type planRequestResult struct {
	Plan     plan
	Tokens   int
	Raw      string
	ParseErr error
	Attempts int
}

// planTransportRetryable reports whether a Complete error is a transient
// transport failure that is safe to retry once. Context cancellation and
// provider configuration/budget errors are never retried.
func planTransportRetryable(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, provider.ErrNotConfigured) || errors.Is(err, provider.ErrBudgetExceeded) {
		return false
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		if errors.Is(uerr.Err, context.Canceled) || errors.Is(uerr.Err, context.DeadlineExceeded) {
			return false
		}
		return true
	}
	var nerr net.Error
	if errors.As(err, &nerr) {
		return true
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// completePlanWithTransportRetry calls the model and retries one time on a
// transient transport error after planTransportRetryBackoff.
func completePlanWithTransportRetry(ctx context.Context, client *provider.Client, prompt string, maxTokens int, logPrefix string, result *planRequestResult) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= maxPlanTransportRetries; attempt++ {
		if attempt > 0 {
			logbuf.Warnf("solver", "%s transport error: %v; retrying once after %s", logPrefix, lastErr, planTransportRetryBackoff)
			timer := time.NewTimer(planTransportRetryBackoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
		}
		res, err := client.Complete(ctx, prompt, maxTokens)
		result.Attempts++
		result.Tokens += res.TotalTokens
		result.Raw = res.Content
		if err == nil {
			return res.Content, nil
		}
		lastErr = err
		if attempt >= maxPlanTransportRetries || !planTransportRetryable(ctx, err) {
			return "", err
		}
	}
	return "", lastErr
}

// requestValidPlan calls the model and parses its reply. Transient transport
// errors are retried once; invalid JSON is retried up to maxPlanParseRetries
// times with the parse error appended to the prompt. Every raw reply is logged
// in full to logbuf for diagnosis.
func requestValidPlan(ctx context.Context, client *provider.Client, basePrompt string, maxTokens int, logPrefix string) (planRequestResult, error) {
	var result planRequestResult
	prompt := basePrompt
	for attempt := 0; attempt <= maxPlanParseRetries; attempt++ {
		content, err := completePlanWithTransportRetry(ctx, client, prompt, maxTokens, logPrefix, &result)
		if err != nil {
			return result, err
		}
		p, parseErr := parsePlan(content)
		if parseErr == nil {
			result.Plan = p
			result.ParseErr = nil
			return result, nil
		}
		result.ParseErr = parseErr
		logbuf.Warnf("solver", "%s attempt %d/%d invalid plan: %v; raw reply:\n%s", logPrefix, attempt+1, maxPlanParseRetries+1, parseErr, content)
		if attempt < maxPlanParseRetries {
			prompt = basePrompt + "\n\nprevious reply was invalid JSON: " + parseErr.Error() + "\nReply with ONE valid JSON action object matching the allowed shapes, and nothing else.\n"
		}
	}
	return result, errPlanUnparseable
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
	if p.Action == "add_note" {
		b, _ := json.Marshal(map[string]any{"chars": len([]rune(p.Text)), "preview": truncateText(p.Text, 200)})
		return string(b)
	}
	if p.Action == "http_session" {
		b, _ := json.Marshal(map[string]any{"method": p.Method, "urls": sessionURLStrings(p), "url": p.URL, "headers": p.Headers})
		return string(b)
	}
	if p.Action == "read_playbook" {
		b, _ := json.Marshal(map[string]any{"category": p.Category, "offset": p.Offset, "limit": p.Limit})
		return string(b)
	}
	if p.Action == "tcp_session" {
		b, _ := json.Marshal(map[string]any{"host": p.Host, "port": p.Port, "framing": p.Framing, "exchanges": len(p.Exchanges)})
		return string(b)
	}
	if p.Action == "port_scan" {
		b, _ := json.Marshal(map[string]any{"host": p.Host, "ports": p.Ports})
		return string(b)
	}
	if p.Action == "http_fuzz" {
		b, _ := json.Marshal(map[string]any{"method": p.Method, "url": p.URL, "paths": len(p.Paths), "preview": truncateText(strings.Join(p.Paths, ","), 300)})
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
	case "add_note":
		entry, size, err := addWorkspaceNote(dir, p.Text, run.StepsUsed)
		if err != nil {
			return actionOutcome{kind: "add_note", output: "note failed", errText: err.Error()}
		}
		return actionOutcome{kind: "add_note", output: fmt.Sprintf("saved note to %s (%d bytes in notes.md): %s", notesRelPath, size, truncateText(strings.TrimSpace(entry), 300))}
	case "read_notes":
		notes, err := readWorkspaceNotes(dir)
		if err != nil {
			return actionOutcome{kind: "read_notes", output: "read notes failed", errText: err.Error()}
		}
		if strings.TrimSpace(notes) == "" {
			notes = "(no notes yet)"
		}
		return actionOutcome{kind: "read_notes", output: notes}
	case "read_playbook":
		page, err := s.readPlaybookPage(p.Category, p.Offset, p.Limit)
		if err != nil {
			return actionOutcome{kind: "read_playbook", output: "read playbook failed", errText: err.Error()}
		}
		return actionOutcome{kind: "read_playbook", output: truncateText(page, MaxOutputBytes)}
	case "run_python":
		timeout := time.Duration(p.TimeoutSeconds) * time.Second
		out, code, err := runPythonWithOptions(ctx, dir, p.Path, p.Args, timeout, s.sandboxOptionsForRun(run.ID))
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
		out, code, err := runCommandWithOptions(ctx, dir, p.Command, timeout, s.sandboxOptionsForRun(run.ID))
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
		scopeEntries, _ := sessionScopeEntries(p)
		payload := db.MarshalRunPayload(map[string]any{
			"url": p.URL, "method": p.Method, "headers": p.Headers, "body": p.Body,
			"scope": scopeStrings(scopeEntries), "thought": p.Thought, "run_id": run.ID,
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
		scopeEntries, _ := sessionScopeEntries(p)
		payload := db.MarshalRunPayload(map[string]any{
			"host": p.Host, "port": p.Port, "data": p.Data,
			"scope": scopeStrings(scopeEntries), "thought": p.Thought, "run_id": run.ID,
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
	case "http_session":
		if err := normalizeHTTPSessionPlan(&p); err != nil {
			return actionOutcome{kind: "http_session", output: "invalid HTTP session", errText: err.Error()}
		}
		targets, terr := sessionScopeEntries(p)
		if terr != nil {
			return actionOutcome{kind: "http_session", output: "invalid HTTP session target", errText: terr.Error()}
		}
		if scopeContainsAll(run.ApprovedScope, targets) {
			out, err := executeHTTPSessionCore(ctx, p, run.ApprovedScope, dir, run.ID)
			if err != nil {
				return actionOutcome{kind: "http_session", output: truncateText(out, MaxOutputBytes), errText: err.Error()}
			}
			s.auditSessionPersist(ctx, run, dir)
			return actionOutcome{kind: "http_session", output: out}
		}
		payload := db.MarshalRunPayload(map[string]any{
			"method": p.Method, "urls": sessionURLStrings(p), "headers": p.Headers, "body": p.Body,
			"scope": scopeStrings(targets), "thought": p.Thought, "run_id": run.ID, "outside_scope": true,
		})
		approval, err := s.store.CreateRunApproval(ctx, ch.ID, run.ID, "network_session", payload)
		if err != nil {
			return actionOutcome{kind: "http_session", output: "could not create approval", errText: err.Error()}
		}
		pending, _ := json.Marshal(p)
		s.audit(ctx, "solver", "approval.request", ch.ID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
			"approval_id": approval.ID, "run_id": run.ID, "action": "http_session", "scope": scopeStrings(targets),
		})
		return actionOutcome{
			kind: "approval", output: fmt.Sprintf("awaiting human approval #%d for http_session targets outside approved scope: %s", approval.ID, strings.Join(scopeStrings(targets), ", ")),
			approval: &approval, pendingAction: string(pending),
		}
	case "tcp_session":
		if err := normalizeTCPSessionPlan(&p); err != nil {
			return actionOutcome{kind: "tcp_session", output: "invalid TCP session", errText: err.Error()}
		}
		targets, terr := sessionScopeEntries(p)
		if terr != nil {
			return actionOutcome{kind: "tcp_session", output: "invalid TCP session target", errText: terr.Error()}
		}
		if scopeContainsAll(run.ApprovedScope, targets) {
			out, err := executeTCPSessionCore(ctx, p, dir, run.ID)
			if err != nil {
				return actionOutcome{kind: "tcp_session", output: truncateText(out, MaxOutputBytes), errText: err.Error()}
			}
			return actionOutcome{kind: "tcp_session", output: out}
		}
		payload := db.MarshalRunPayload(map[string]any{
			"host": p.Host, "port": p.Port, "framing": p.Framing, "exchanges": len(p.Exchanges),
			"scope": scopeStrings(targets), "thought": p.Thought, "run_id": run.ID, "outside_scope": true,
		})
		approval, err := s.store.CreateRunApproval(ctx, ch.ID, run.ID, "network_session", payload)
		if err != nil {
			return actionOutcome{kind: "tcp_session", output: "could not create approval", errText: err.Error()}
		}
		pending, _ := json.Marshal(p)
		s.audit(ctx, "solver", "approval.request", ch.ID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
			"approval_id": approval.ID, "run_id": run.ID, "action": "tcp_session", "scope": scopeStrings(targets),
		})
		return actionOutcome{
			kind: "approval", output: fmt.Sprintf("awaiting human approval #%d for tcp_session target outside approved scope: %s", approval.ID, strings.Join(scopeStrings(targets), ", ")),
			approval: &approval, pendingAction: string(pending),
		}
	case "port_scan":
		if err := normalizePortScanPlan(&p); err != nil {
			return actionOutcome{kind: "port_scan", output: "invalid port scan", errText: err.Error()}
		}
		targets, terr := sessionScopeEntries(p)
		if terr != nil {
			return actionOutcome{kind: "port_scan", output: "invalid port scan target", errText: terr.Error()}
		}
		if scopeContainsAll(run.ApprovedScope, targets) {
			out, err := executePortScan(ctx, p, dir, run.ID)
			if err != nil {
				return actionOutcome{kind: "port_scan", output: truncateText(out, MaxOutputBytes), errText: err.Error()}
			}
			return actionOutcome{kind: "port_scan", output: out}
		}
		payload := db.MarshalRunPayload(map[string]any{
			"host": p.Host, "ports": p.Ports, "scope": scopeStrings(targets), "ports_count": len(targets),
			"thought": p.Thought, "run_id": run.ID, "outside_scope": true,
		})
		approval, err := s.store.CreateRunApproval(ctx, ch.ID, run.ID, "network_scan", payload)
		if err != nil {
			return actionOutcome{kind: "port_scan", output: "could not create approval", errText: err.Error()}
		}
		pending, _ := json.Marshal(p)
		s.audit(ctx, "solver", "approval.request", ch.ID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
			"approval_id": approval.ID, "run_id": run.ID, "action": "port_scan", "host": p.Host, "port_count": len(targets),
		})
		return actionOutcome{
			kind: "approval", output: fmt.Sprintf("awaiting human approval #%d for port_scan of %s (%d ports): %s", approval.ID, p.Host, len(targets), truncateText(p.Ports, 300)),
			approval: &approval, pendingAction: string(pending),
		}
	case "http_fuzz":
		if err := normalizeHTTPFuzzPlan(&p); err != nil {
			return actionOutcome{kind: "http_fuzz", output: "invalid HTTP fuzz plan", errText: err.Error()}
		}
		targets, terr := sessionScopeEntries(p)
		if terr != nil {
			return actionOutcome{kind: "http_fuzz", output: "invalid HTTP fuzz target", errText: terr.Error()}
		}
		if scopeContainsAll(run.ApprovedScope, targets) {
			out, err := executeHTTPFuzz(ctx, p, run.ApprovedScope, dir, run.ID)
			if err != nil {
				return actionOutcome{kind: "http_fuzz", output: truncateText(out, MaxOutputBytes), errText: err.Error()}
			}
			s.auditSessionPersist(ctx, run, dir)
			return actionOutcome{kind: "http_fuzz", output: out}
		}
		payload := db.MarshalRunPayload(map[string]any{
			"method": p.Method, "url": p.URL, "paths": len(p.Paths), "path_preview": truncateText(strings.Join(p.Paths, ", "), 500),
			"scope": scopeStrings(targets), "thought": p.Thought, "run_id": run.ID, "outside_scope": true,
		})
		approval, err := s.store.CreateRunApproval(ctx, ch.ID, run.ID, "network_fuzz", payload)
		if err != nil {
			return actionOutcome{kind: "http_fuzz", output: "could not create approval", errText: err.Error()}
		}
		pending, _ := json.Marshal(p)
		s.audit(ctx, "solver", "approval.request", ch.ID, fmt.Sprintf("approval:%d", approval.ID), map[string]any{
			"approval_id": approval.ID, "run_id": run.ID, "action": "http_fuzz", "url": p.URL, "paths": len(p.Paths), "scope": scopeStrings(targets),
		})
		return actionOutcome{
			kind: "approval", output: fmt.Sprintf("awaiting human approval #%d for http_fuzz of %s (%d paths) outside approved scope: %s", approval.ID, p.URL, len(p.Paths), strings.Join(scopeStrings(targets), ", ")),
			approval: &approval, pendingAction: string(pending),
		}
	case "submit":
		return s.handleSubmit(ctx, ch, run, dir, p)
	default:
		return actionOutcome{kind: p.Action, output: "unsupported action", errText: "unsupported action"}
	}
}

// flagMatchesFormat checks a candidate against the challenge's explicit
// FlagRegex, or the default flag format when no FlagRegex is configured.
func flagMatchesFormat(ch db.Challenge, flag string) (bool, error) {
	re := defaultFlagRe
	if strings.TrimSpace(ch.FlagRegex) != "" {
		compiled, err := regexp.Compile(ch.FlagRegex)
		if err != nil {
			return false, fmt.Errorf("flag_regex is invalid: %w", err)
		}
		// A challenge-level FlagRegex fully overrides the default format.
		re = compiled
	}
	return re.MatchString(flag), nil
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
		ok, rerr := flagMatchesFormat(ch, flag)
		if rerr != nil {
			return actionOutcome{kind: "submit", output: "challenge flag format is invalid", errText: rerr.Error()}
		}
		if !ok {
			return actionOutcome{kind: "submit", output: "Submitted candidate does not match the challenge flag format. Keep working and submit a real flag."}
		}
		if s.verifier != nil && ch.PlatformID != nil && strings.TrimSpace(ch.RemoteID) != "" {
			ok, verr := s.verifier.AttemptFlag(ctx, *ch.PlatformID, ch.RemoteID, flag)
			if verr != nil {
				return actionOutcome{kind: "submit", output: "Platform flag verification failed: " + verr.Error(), errText: verr.Error()}
			}
			if !ok {
				return actionOutcome{kind: "submit", output: "The platform rejected that flag. Re-examine your evidence and try again."}
			}
			verified = true
		}
	}
	writeup := buildWriteup(ch, run, steps, p, flag, files, dir)
	if _, err := writeTextFile(dir, writeupRel, []byte(writeup)); err != nil {
		return actionOutcome{kind: "submit", output: "could not save writeup", errText: err.Error()}
	}
	// Refresh the workspace listing so the report includes the saved writeup.
	files, _ = listWorkspaceFiles(dir)
	s.recordAutoFinding(context.WithoutCancel(ctx), ch, run, dir, p, flag, verified, writeupRel, writeup, steps, files)
	if verified {
		if summary == "" {
			if ch.ExpectedFlag == "" {
				summary = "Flag verified by the connected platform; writeup and PoC saved."
			} else {
				summary = "Flag verified against the stored expected flag; writeup and PoC saved."
			}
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
	fmt.Fprintf(&b, "- Category: %s\n- Difficulty: %s\n- Run: #%d\n- Model: %s\n- Steps: %d/%d\n- Flag: `%s`\n", ch.Category, ch.Difficulty, run.ID, run.Model, run.StepsUsed, run.MaxSteps, flag)
	if ch.PlatformName != "" || ch.SourceURL != "" {
		fmt.Fprintf(&b, "- Source: %s %s\n", ch.PlatformName, ch.SourceURL)
	}
	b.WriteString("\n## Challenge\n\n")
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
