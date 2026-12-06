// Package jobstore stores jobs and their log, and records what the job and
// run lifecycles decide. It owns the tables `tickets`, `ticket_entries`,
// `pending_triggers`, `tracker_reports`, `human_touches` and `source_cursors`,
// and no other module writes them.
//
// A job's runs live in the runs store. The transactions that change a
// job and its runs together are here, and take the job's row before the
// run's. A few reads still join the run tables in one statement: QueuedSpecs in
// queue.go, and the ledger and the stats in ledger.go and stats.go, which the
// insights module takes over in #120.
package jobstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const (
	EntryRequest = "request"
	EntryComment = "comment"
	EntryReview  = "review"
	EntryCI      = "ci"
	EntryReport  = "report"
	EntryMessage = "message"

	authorJidoka = "jidoka"

	sourceSchedulePrefix = "schedule:"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrInvalidResumeStep = errors.New("invalid resume step")
)

type Store struct {
	db   *database.DB
	runs *runstore.Store
	now  func() time.Time
}

type Job struct {
	ID string `json:"id"`
	// Source is where in Jidoka the job came in: api, run, a tracker's
	// name, or schedule:<automation>. Origin is what the API calls its source.
	Source string `json:"intake"`
	// Origin is where the job came from: web, api, schedule, or a tracker's
	// name such as linear.
	Origin string `json:"source"`
	// SourceURL links to the issue or message the job came from, if any.
	SourceURL   string            `json:"source_url,omitempty"`
	Repo        string            `json:"repo"`
	BaseBranch  string            `json:"base_branch,omitempty"`
	IssueNumber int               `json:"issue_number,omitempty"`
	Title       string            `json:"title"`
	Agent       string            `json:"agent"`
	Harness     string            `json:"harness,omitempty"`
	Model       string            `json:"model,omitempty"`
	RunsOn      []string          `json:"runs_on,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
	// PRURL links to the pull request. The API sets it from the repository's
	// forge; the store never keeps it.
	PRURL        string    `json:"pr_url,omitempty"`
	CreatedBy    string    `json:"created_by"`
	HumanCommits *int      `json:"human_commits,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	// ParentJobID is the parent job that triggered this child job, if any.
	ParentJobID string `json:"parent_ticket_id,omitempty"`
	// MergeSHA is the merge commit SHA passed to a child job triggered on_merge.
	MergeSHA string `json:"merge_sha,omitempty"`
	// Job is the job's lifecycle, which only jobs.Decide changes.
	jobs.Job
}

// Branch is the one branch every run of this job works on.
func (t Job) Branch() string { return "jidoka/" + t.ID }

// DefaultJobLimit is how many jobs a list returns when no limit is given.
// MaxJobLimit is the largest page size a caller can ask for.
// DefaultBoardDoneLimit is how many finished jobs the Board's Done column shows.
const (
	DefaultJobLimit       = 200
	MaxJobLimit           = 200
	DefaultBoardDoneLimit = 20
	maxListedJobs         = DefaultJobLimit
)

type Entry struct {
	ID            int64      `json:"id"`
	JobID         string     `json:"ticket_id"`
	Kind          string     `json:"kind"`
	Author        string     `json:"author"`
	Body          string     `json:"body"`
	CreatedAt     time.Time  `json:"created_at"`
	ConsumedByRun string     `json:"consumed_by_run,omitempty"`
	PostedAt      *time.Time `json:"posted_at,omitempty"`
}

// NewJob is one piece of intake. SourceKey makes it idempotent.
type NewJob struct {
	Source string
	// Origin is where the job came from, such as web or linear. Empty works
	// it out from Source and SourceKey.
	Origin string
	// SourceURL links to the original issue or message. Anything but an http
	// or https URL is dropped.
	SourceURL   string
	Repo        string
	BaseBranch  string
	IssueNumber int
	Title       string
	Body        string
	Agent       string
	Harness     string
	Model       string
	RunsOn      []string
	Vars        map[string]string
	ParentJobID string
	MergeSHA    string
	CreatedBy   string
	SourceKey   string
}

// Input is new text for an existing job. SourceKey makes it idempotent.
type Input struct {
	Kind      string
	Author    string
	Body      string
	SourceKey string
}

// Claim is a run given to a runner, with the job and log it works from.
type Claim struct {
	Run     runstore.Run
	Job     Job
	Entries []Entry
}

type querier = database.Querier

// New returns the store of jobs and the rest of what it owns, in db. It
// reads and writes their runs through runs. The caller opened db and closes it.
func New(db *database.DB, runs *runstore.Store) *Store {
	return &Store{db: db, runs: runs, now: time.Now}
}

// SetClock replaces the store's clock, and its runs store's, so that one clock
// governs a test. Tests use it.
func (s *Store) SetClock(now func() time.Time) {
	s.now = now
	s.runs.SetClock(now)
}

func (s *Store) q() querier { return s.db.Q() }

func (s *Store) forUpdate() string { return s.db.ForUpdate() }

// transaction is one database transaction, which the job queries and the
// runs store run on in two ways: the ticket tables' hand-written SQL through
// the embedded querier, and the runs store's generated queries through Tx, the
// transaction itself.
type transaction struct {
	querier
	Tx *sql.Tx
}

func (s *Store) inTx(ctx context.Context, work func(transaction) error) error {
	return s.db.InTxNative(ctx, func(tx *sql.Tx, q querier) error { return work(transaction{q, tx}) })
}

func (s *Store) inTxReadOnly(ctx context.Context, work func(transaction) error) error {
	return s.db.InTxReadOnly(ctx, func(tx *sql.Tx, q querier) error { return work(transaction{q, tx}) })
}

func randomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func nullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func splitLabels(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func encodeVars(vars map[string]string) (string, error) {
	if len(vars) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(vars)
	if err != nil {
		return "", fmt.Errorf("encode vars: %w", err)
	}
	return string(encoded), nil
}

func decodeVars(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	var vars map[string]string
	if err := json.Unmarshal([]byte(raw), &vars); err != nil {
		return nil, fmt.Errorf("decode stored vars: %w", err)
	}
	if len(vars) == 0 {
		return nil, nil
	}
	return vars, nil
}

const jobColumns = `id,source,origin,source_url,repo,COALESCE(base_branch,''),issue_number,title,state,agent,COALESCE(harness,''),COALESCE(model,''),COALESCE(runs_on,''),COALESCE(vars,''),pr_number,COALESCE(previous_pr_number,0),created_by,human_commits,merged_at,created_at,updated_at,COALESCE(pr_state,''),pr_state_at,pr_opened_at,human_reviews,first_review_at,COALESCE(shipping,''),COALESCE(merge_gate_decision,''),COALESCE(merge_gate_risk,''),COALESCE(merge_gate_reason,''),COALESCE(steward_retries,0),COALESCE(gate_step,''),COALESCE(gate_message,''),COALESCE(gate_details,''),gate_waiting_since,gate_timeout_at,COALESCE(gate_decided_by,''),gate_decided_at,COALESCE(gate_decision,''),COALESCE(gate_reason,''),remaining_timeout_ms,COALESCE(resume_from_step,''),COALESCE(resume_checkpoint_run,''),COALESCE(parent_ticket_id,''),COALESCE(merge_sha,'')`

type scanner interface{ Scan(...any) error }

func scanJob(row scanner) (Job, error) {
	var job Job
	var issue, pr, commits, reviews, remainingTimeout sql.NullInt64
	var merged, prStateAt, prOpenedAt, firstReview, gateWaitingSince, gateTimeoutAt, gateDecidedAt sql.NullString
	var runsOn, rawVars, created, updated string
	var gate jobs.Gate
	if err := row.Scan(&job.ID, &job.Source, &job.Origin, &job.SourceURL, &job.Repo, &job.BaseBranch, &issue, &job.Title, &job.State, &job.Agent, &job.Harness, &job.Model, &runsOn, &rawVars, &pr, &job.PreviousPRNumber, &job.CreatedBy, &commits, &merged, &created, &updated, &job.PRState, &prStateAt, &prOpenedAt, &reviews, &firstReview, &job.Shipping, &job.MergeGateDecision, &job.MergeGateRisk, &job.MergeGateReason, &job.StewardRetries, &gate.Step, &gate.Message, &gate.Details, &gateWaitingSince, &gateTimeoutAt, &gate.DecidedBy, &gateDecidedAt, &gate.Decision, &gate.Reason, &remainingTimeout, &job.ResumeFromStep, &job.ResumeCheckpointRun, &job.ParentJobID, &job.MergeSHA); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Job{}, ErrNotFound
		}
		return Job{}, err
	}
	job.RunsOn = splitLabels(runsOn)
	var err error
	if job.Vars, err = decodeVars(rawVars); err != nil {
		return Job{}, err
	}
	job.Automation = strings.HasPrefix(job.Source, sourceSchedulePrefix)
	job.IssueNumber, job.PRNumber = int(issue.Int64), int(pr.Int64)
	if commits.Valid {
		count := int(commits.Int64)
		job.HumanCommits = &count
	}
	job.MergedAt = database.ParseTime(merged)
	job.PRStateAt = database.ParseTime(prStateAt)
	job.PROpenedAt = database.ParseTime(prOpenedAt)
	if reviews.Valid {
		job.Reviews = &jobs.Reviews{Count: int(reviews.Int64), First: database.ParseTime(firstReview)}
	}
	job.CreatedAt = *database.ParseTime(sql.NullString{String: created, Valid: true})
	job.UpdatedAt = *database.ParseTime(sql.NullString{String: updated, Valid: true})
	gate.WaitingSince = database.ParseTime(gateWaitingSince)
	gate.TimeoutAt = database.ParseTime(gateTimeoutAt)
	gate.DecidedAt = database.ParseTime(gateDecidedAt)
	if gate != (jobs.Gate{}) {
		job.Gate = &gate
	}
	if remainingTimeout.Valid {
		ms := remainingTimeout.Int64
		job.RemainingTimeoutMillis = &ms
	}
	return job, nil
}

// saveJob writes a job's lifecycle as jobs.Decide returned it.
func saveJob(ctx context.Context, q querier, id string, job jobs.Job) error {
	var gate jobs.Gate
	if job.Gate != nil {
		gate = *job.Gate
	}
	var reviews, firstReview any
	if job.Reviews != nil {
		reviews, firstReview = job.Reviews.Count, nullableTime(job.Reviews.First)
	}
	var remaining any
	if job.RemainingTimeoutMillis != nil {
		remaining = *job.RemainingTimeoutMillis
	}
	_, err := q.ExecContext(ctx, `UPDATE tickets SET state=?,pr_number=?,previous_pr_number=?,pr_state=?,pr_state_at=?,pr_opened_at=?,merged_at=?,human_reviews=?,first_review_at=?,
		shipping=?,merge_gate_decision=?,merge_gate_risk=?,merge_gate_reason=?,steward_retries=?,
		gate_step=?,gate_message=?,gate_details=?,gate_waiting_since=?,gate_timeout_at=?,gate_decided_by=?,gate_decided_at=?,gate_decision=?,gate_reason=?,
		remaining_timeout_ms=?,resume_from_step=?,resume_checkpoint_run=?,updated_at=? WHERE id=?`,
		job.State, nullableInt(job.PRNumber), job.PreviousPRNumber, nullableString(string(job.PRState)), nullableTime(job.PRStateAt), nullableTime(job.PROpenedAt), nullableTime(job.MergedAt), reviews, firstReview,
		nullableString(job.Shipping), job.MergeGateDecision, job.MergeGateRisk, job.MergeGateReason, job.StewardRetries,
		gate.Step, gate.Message, gate.Details, nullableTime(gate.WaitingSince), nullableTime(gate.TimeoutAt), gate.DecidedBy, nullableTime(gate.DecidedAt), gate.Decision, gate.Reason,
		remaining, job.ResumeFromStep, job.ResumeCheckpointRun, database.Stamp(job.UpdatedAt), id)
	return err
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return database.Stamp(*value)
}

// linked is what a job's effects need besides the job: the run that just
// ended, and the linked jobs it may start.
type linked struct {
	run     string
	step    []PendingTrigger
	onMerge []PendingTrigger
}

// decide asks jobs.Decide what event makes of job, records the answer,
// and returns the job as it now stands.
func (s *Store) decide(ctx context.Context, tx transaction, job Job, event jobs.Event, with linked, now time.Time) (Job, error) {
	next, effects, err := jobs.Decide(job.Job, event, now)
	if err != nil {
		return job, err
	}
	if err := s.record(ctx, tx, job, next, effects, with, now); err != nil {
		return job, err
	}
	return loadJob(ctx, tx, job.ID)
}

// record saves the job jobs.Decide returned and carries out its effects.
func (s *Store) record(ctx context.Context, tx transaction, job Job, next jobs.Job, effects []jobs.Effect, with linked, now time.Time) error {
	if err := saveJob(ctx, tx, job.ID, next); err != nil {
		return err
	}
	for _, effect := range effects {
		var err error
		switch effect := effect.(type) {
		case jobs.Post:
			err = insertMessage(ctx, tx, job, effect.Body, nil, now)
		case jobs.Report:
			err = insertEntry(ctx, tx, job.ID, EntryReport, job.Agent, effect.Body, nil, now)
		case jobs.Log:
			err = insertEntry(ctx, tx, job.ID, effect.Input.Kind, effect.Input.By, effect.Input.Body, nullableString(effect.Input.Key), now)
		case jobs.Note:
			err = insertEntry(ctx, tx, job.ID, EntryComment, effect.By, effect.Comment.Body, nullableString(effect.Comment.Key), now)
		case jobs.Prompt:
			err = insertEntry(ctx, tx, job.ID, EntryCI, authorJidoka, effect.Body, nil, now)
		case jobs.StopRuns:
			err = s.runs.StopForJob(ctx, tx.Tx, job.ID, now)
		case jobs.DropCheckpoints:
			keep := ""
			if effect.KeepRun {
				keep = with.run
			}
			err = s.runs.DropCheckpoints(ctx, tx.Tx, job.ID, keep)
		case jobs.FailRun:
			// CompleteRun records the run as failed before it records the job.
		case jobs.StartLinked:
			triggers := with.step
			if effect.OnMerge {
				triggers = with.onMerge
			}
			err = insertPendingTriggers(ctx, tx, triggers, now)
		case jobs.RecordTouch:
			_, err = tx.ExecContext(ctx, `INSERT INTO human_touches(ticket_id,kind,author,at) VALUES(?,?,?,?)`, job.ID, effect.Touch, effect.By, database.Stamp(now))
		case jobs.ForgetTouches:
			_, err = tx.ExecContext(ctx, `DELETE FROM human_touches WHERE ticket_id=?`, job.ID)
		case jobs.Retell:
			err = retell(ctx, tx, job.ID, effect.Milestones)
		default:
			err = fmt.Errorf("jobs: unknown effect %T", effect)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func loadJob(ctx context.Context, q querier, id string) (Job, error) {
	return scanJob(q.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE id=?`, id))
}

func (s *Store) loadJobForUpdate(ctx context.Context, q querier, id string) (Job, error) {
	return scanJob(q.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE id=?`+s.forUpdate(), id))
}

func (s *Store) Job(ctx context.Context, id string) (Job, error) {
	return loadJob(ctx, s.q(), id)
}

// ChildJobs lists direct child jobs triggered by parentID, oldest first.
func (s *Store) ChildJobs(ctx context.Context, parentID string) ([]Job, error) {
	if parentID == "" {
		return []Job{}, nil
	}
	rows, err := s.q().QueryContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE parent_ticket_id=? ORDER BY seq ASC, id ASC`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	children := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		children = append(children, job)
	}
	return children, rows.Err()
}

// LatestCheckpoint returns the run ID and saved checkpoint of a job's
// latest run when that run failed or timed out and saved a checkpoint, and
// jobs.ErrNoCheckpoint otherwise.
func (s *Store) LatestCheckpoint(ctx context.Context, jobID string) (string, *runnerv1.Checkpoint, error) {
	latest, ok, err := s.runs.LatestCheckpoint(ctx, jobID)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, jobs.ErrNoCheckpoint
	}
	return latest.RunID, latest.Checkpoint, nil
}

func loadEntries(ctx context.Context, q querier, jobID string) ([]Entry, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,ticket_id,kind,author,body,created_at,consumed_by_run,posted_at FROM ticket_entries WHERE ticket_id=? ORDER BY id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		var created string
		var consumed, posted sql.NullString
		if err := rows.Scan(&entry.ID, &entry.JobID, &entry.Kind, &entry.Author, &entry.Body, &created, &consumed, &posted); err != nil {
			return nil, err
		}
		entry.CreatedAt = *database.ParseTime(sql.NullString{String: created, Valid: true})
		entry.ConsumedByRun = consumed.String
		entry.PostedAt = database.ParseTime(posted)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// Entries lists a job's log, oldest first.
func (s *Store) Entries(ctx context.Context, jobID string) ([]Entry, error) {
	return loadEntries(ctx, s.q(), jobID)
}

func insertEntry(ctx context.Context, q querier, jobID, kind, author, body string, sourceKey any, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ticket_entries(ticket_id,kind,author,body,source_key,created_at) VALUES(?,?,?,?,?,?)`, jobID, kind, author, body, sourceKey, database.Stamp(now))
	return err
}

// insertMessage adds an outbound message. Only jobs that came from an issue
// post comments back to GitHub; for all other jobs, the message is marked
// handled and shows only in Jidoka.
func insertMessage(ctx context.Context, q querier, job Job, body string, sourceKey any, now time.Time) error {
	var posted any
	if job.IssueNumber == 0 {
		posted = database.Stamp(now)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO ticket_entries(ticket_id,kind,author,body,source_key,created_at,posted_at) VALUES(?,?,?,?,?,?,?)`, job.ID, EntryMessage, authorJidoka, body, sourceKey, database.Stamp(now), posted)
	return err
}

func jobForSourceKey(ctx context.Context, q querier, key string) (Job, error) {
	var id string
	if err := q.QueryRowContext(ctx, `SELECT ticket_id FROM ticket_entries WHERE source_key=?`, key).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Job{}, ErrNotFound
		}
		return Job{}, err
	}
	return loadJob(ctx, q, id)
}

func (s *Store) findExistingJob(ctx context.Context, q querier, request NewJob) (Job, error) {
	existing, err := jobForSourceKey(ctx, q, request.SourceKey)
	if err == nil || !errors.Is(err, ErrNotFound) {
		return existing, err
	}
	if request.IssueNumber != 0 {
		existing, err = scanJob(q.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE repo=? AND issue_number=? AND state IN ('working','waiting','pr_ready')`, request.Repo, request.IssueNumber))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return existing, err
		}
	}
	if strings.HasPrefix(request.Source, sourceSchedulePrefix) {
		// An automation runs one job at a time. Jidoka no longer
		// follows pull requests, so an open one does not hold the schedule.
		existing, err = scanJob(q.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE source=? AND state IN (?,?) LIMIT 1`, request.Source, jobs.Working, jobs.Waiting))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return existing, err
		}
	}
	return Job{}, ErrNotFound
}

// CreateJob returns the existing job for a repeated source key or for an
// issue that already has an active job. The bool reports whether it created one.
func (s *Store) CreateJob(ctx context.Context, request NewJob) (Job, bool, error) {
	if request.Source == "" || request.Repo == "" || request.Body == "" || request.Agent == "" || request.SourceKey == "" {
		return Job{}, false, errors.New("source, repo, body, agent and source key are required")
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return Job{}, false, err
	}
	runsOn, err := config.NormalizeLabels(request.RunsOn)
	if err != nil {
		return Job{}, false, fmt.Errorf("runs_on: %w", err)
	}
	encodedVars, err := encodeVars(request.Vars)
	if err != nil {
		return Job{}, false, err
	}
	id, err := randomHex(8)
	if err != nil {
		return Job{}, false, err
	}
	id = "t_" + id
	var job Job
	created := false
	err = s.inTx(ctx, func(tx transaction) error {
		existing, err := s.findExistingJob(ctx, tx, request)
		if err == nil {
			job = existing
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		now := s.now()
		origin := request.Origin
		if origin == "" {
			origin = originOf(request.Source, request.SourceKey)
		}
		insertQuery := `INSERT INTO tickets(id,source,origin,source_url,repo,base_branch,issue_number,title,state,agent,harness,model,runs_on,vars,parent_ticket_id,merge_sha,created_by,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
		if _, err = tx.ExecContext(ctx, insertQuery, id, request.Source, origin, SourceURL(request.SourceURL), request.Repo, request.BaseBranch, nullableInt(request.IssueNumber), request.Title, jobs.Working, request.Agent, request.Harness, request.Model, strings.Join(runsOn, ","), encodedVars, request.ParentJobID, request.MergeSHA, request.CreatedBy, database.Stamp(now), database.Stamp(now)); err != nil {
			return err
		}
		if err = insertEntry(ctx, tx, id, EntryRequest, request.CreatedBy, request.Body, request.SourceKey, now); err != nil {
			return err
		}
		if request.IssueNumber != 0 {
			if err = insertEntry(ctx, tx, id, EntryMessage, authorJidoka, "Working on this as ticket "+id+".", nil, now); err != nil {
				return err
			}
		}
		created = true
		job, err = loadJob(ctx, tx, id)
		return err
	})
	if err != nil && database.IsUniqueViolation(err) {
		if existing, lookupErr := s.findExistingJob(ctx, s.q(), request); lookupErr == nil {
			return existing, false, nil
		}
	}
	return job, created, err
}

func hasOtherWorkingScheduleJob(ctx context.Context, q querier, job Job) (bool, error) {
	if !job.Automation {
		return false, nil
	}
	var otherWorking int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets WHERE source=? AND state IN (?,?) AND id<>?`, job.Source, jobs.Working, jobs.Waiting, job.ID).Scan(&otherWorking); err != nil {
		return false, err
	}
	return otherWorking > 0, nil
}

// busy reports whether a run of the job, or another job of its
// automation, is going, so the job cannot run again yet.
func (s *Store) busy(ctx context.Context, tx transaction, job Job) (bool, error) {
	if otherWorking, err := hasOtherWorkingScheduleJob(ctx, tx, job); err != nil || otherWorking {
		return otherWorking, err
	}
	active, err := s.runs.ActiveCount(ctx, tx.Tx, job.ID)
	return active > 0, err
}

// AddInput appends new text to an active job and applies its state row. The
// bool reports whether the entry was added. It returns jobs.ErrStillWorking
// when moving a scheduled job from pr_ready to working would conflict with
// another working job for the same schedule.
func (s *Store) AddInput(ctx context.Context, jobID string, input Input) (Job, bool, error) {
	var job Job
	added := false
	err := s.inTx(ctx, func(tx transaction) error {
		var err error
		if job, err = s.loadJobForUpdate(ctx, tx, jobID); err != nil {
			return err
		}
		if input.SourceKey != "" {
			if _, err = jobForSourceKey(ctx, tx, input.SourceKey); err == nil {
				return nil
			} else if !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		event := jobs.InputAdded{Input: jobs.Input{Kind: input.Kind, By: input.Author, Body: input.Body, Key: input.SourceKey}}
		if job.State == jobs.PRReady {
			if event.ScheduleBusy, err = hasOtherWorkingScheduleJob(ctx, tx, job); err != nil {
				return err
			}
		}
		updated, err := s.decide(ctx, tx, job, event, linked{}, s.now())
		if errors.Is(err, jobs.ErrEnded) {
			return nil
		}
		job, added = updated, err == nil
		return err
	})
	if err != nil {
		if isScheduleActiveUniqueViolation(err) {
			return Job{}, false, jobs.ErrStillWorking
		}
		if input.SourceKey != "" && isSourceKeyUniqueViolation(err) {
			if _, keyErr := jobForSourceKey(ctx, s.q(), input.SourceKey); keyErr == nil {
				if existing, lookupErr := s.Job(ctx, jobID); lookupErr == nil {
					return existing, false, nil
				}
			}
		}
		return Job{}, false, err
	}
	return job, added, nil
}

// JobBySourceKey finds the job that a piece of intake went to.
func (s *Store) JobBySourceKey(ctx context.Context, key string) (Job, error) {
	return jobForSourceKey(ctx, s.q(), key)
}

// JobFilter picks the jobs a list shows. An empty field matches all.
type JobFilter struct {
	State string
	// States, when non-empty, matches jobs in any of these states, including
	// "running" and "queued" which distinguish working jobs held by a runner.
	States []string
	Repo   string
	// Source is where the jobs came from, such as web or linear.
	Source string
	// Sort orders results: "" or "created" puts newest created first;
	// "updated" puts most recently updated first.
	Sort string
	// Limit caps one page. Zero uses DefaultJobLimit.
	Limit int
	// Offset skips the first Offset matching jobs.
	Offset int
}

// FilterCounts counts jobs in each UI quick filter within the current repo and source.
type FilterCounts struct {
	Queued      int `json:"queued"`
	Running     int `json:"running"`
	Waiting     int `json:"waiting"`
	Done        int `json:"done"`
	Failed      int `json:"failed"`
	NeedsPerson int `json:"needs_person"`
	Cancelled   int `json:"cancelled"`
}

// JobPage is one page of jobs, with the total matching count and
// whether more jobs follow this page.
type JobPage struct {
	Jobs      []Job        `json:"tickets"`
	Total     int          `json:"total"`
	Limit     int          `json:"limit"`
	Offset    int          `json:"offset"`
	HasMore   bool         `json:"has_more"`
	DoneTotal *int         `json:"done_total,omitempty"`
	DoneLimit *int         `json:"done_limit,omitempty"`
	Counts    FilterCounts `json:"counts"`
	Sources   []string     `json:"sources"`
}

// runningExpr is the SQL that says a job has a run running, given the
// jobs that do, which the runs store names. Its arguments are the IDs. The
// job queries never join the run tables.
func runningExpr(running map[string]bool) (string, []any) {
	if len(running) == 0 {
		return "0=1", nil
	}
	ids := slices.Sorted(maps.Keys(running))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

// jobWhere is the condition a filter puts on jobs, with its arguments.
// running holds the jobs that have a run running.
func jobWhere(filter JobFilter, running map[string]bool) (string, []any) {
	runningJob, runningArgs := runningExpr(running)
	clauses := []string{}
	args := []any{}
	states := make([]string, 0, len(filter.States)+1)
	if filter.State != "" {
		states = append(states, filter.State)
	}
	states = append(states, filter.States...)
	if len(states) > 0 {
		parts := make([]string, 0, len(states))
		for _, state := range states {
			switch state {
			case "running":
				parts = append(parts, `(state='working' AND `+runningJob+`)`)
				args = append(args, runningArgs...)
			case "queued":
				parts = append(parts, `(state='working' AND NOT `+runningJob+`)`)
				args = append(args, runningArgs...)
			default:
				parts = append(parts, `state=?`)
				args = append(args, state)
			}
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
	}
	if filter.Repo != "" {
		clauses = append(clauses, "repo=?")
		args = append(args, filter.Repo)
	}
	if filter.Source != "" {
		clauses = append(clauses, "origin=?")
		args = append(args, filter.Source)
	}
	if len(clauses) == 0 {
		return "1=1", args
	}
	return strings.Join(clauses, " AND "), args
}

func scanJobs(rows *sql.Rows) ([]Job, error) {
	found := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, job)
	}
	return found, rows.Err()
}

func jobSummary(ctx context.Context, q querier, repo, source string, running map[string]bool) (FilterCounts, []string, error) {
	var counts FilterCounts
	runningJob, runningArgs := runningExpr(running)
	rows, err := q.QueryContext(ctx, `SELECT state,`+runningJob+`,COUNT(*) FROM tickets
  WHERE (?='' OR repo=?) AND (?='' OR origin=?) GROUP BY 1,2`, append(runningArgs, repo, repo, source, source)...)
	if err != nil {
		return counts, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var state jobs.State
		var running bool
		var n int
		if err := rows.Scan(&state, &running, &n); err != nil {
			return counts, nil, err
		}
		switch state {
		case jobs.Working:
			if running {
				counts.Running += n
			} else {
				counts.Queued += n
			}
		case jobs.Waiting:
			counts.Waiting += n
			counts.NeedsPerson += n
		case jobs.PRReady:
			counts.Done += n
			counts.NeedsPerson += n
		case jobs.Done:
			counts.Done += n
		case jobs.Cancelled:
			counts.Cancelled += n
		default:
			counts.Failed += n
		}
	}
	if err := rows.Err(); err != nil {
		return counts, nil, err
	}

	sourceRows, err := q.QueryContext(ctx, `SELECT DISTINCT origin FROM tickets WHERE origin<>'' AND (?='' OR repo=?) ORDER BY origin`, repo, repo)
	if err != nil {
		return counts, nil, err
	}
	defer sourceRows.Close()
	sources := []string{}
	for sourceRows.Next() {
		var origin string
		if err := sourceRows.Scan(&origin); err != nil {
			return counts, nil, err
		}
		sources = append(sources, origin)
	}
	return counts, sources, sourceRows.Err()
}

// ListJobsPage lists one page of jobs matching the filter, with total
// matching count, filter counts, and available sources.
func (s *Store) ListJobsPage(ctx context.Context, filter JobFilter) (JobPage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultJobLimit
	}
	if limit > MaxJobLimit {
		limit = MaxJobLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	orderBy := "created_at DESC, id DESC"
	if filter.Sort == "updated" {
		orderBy = "updated_at DESC, id DESC"
	}

	var page JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		// The runs are read in the same snapshot as the jobs, so the
		// totals, the page and the queued and running counts agree.
		running, err := s.runs.RunningJobIDsTx(ctx, tx.Tx)
		if err != nil {
			return err
		}
		where, args := jobWhere(filter, running)
		var total int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets WHERE `+where, args...).Scan(&total); err != nil {
			return err
		}

		pageArgs := append(append([]any{}, args...), limit, offset)
		rows, err := tx.QueryContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`, pageArgs...)
		if err != nil {
			return err
		}
		found, err := scanJobs(rows)
		rows.Close()
		if err != nil {
			return err
		}

		counts, sources, err := jobSummary(ctx, tx, filter.Repo, filter.Source, running)
		if err != nil {
			return err
		}
		page = JobPage{
			Jobs:    found,
			Total:   total,
			Limit:   limit,
			Offset:  offset,
			HasMore: offset+len(found) < total,
			Counts:  counts,
			Sources: sources,
		}
		return nil
	})
	if err != nil {
		return JobPage{}, err
	}
	return page, nil
}

// ListBoardJobs returns every matching active (queued, running, waiting, or
// in-review) job uncapped, plus at most doneLimit of the most recently
// updated finished jobs.
func (s *Store) ListBoardJobs(ctx context.Context, filter JobFilter, doneLimit int) (JobPage, error) {
	if doneLimit <= 0 {
		doneLimit = DefaultBoardDoneLimit
	}
	if doneLimit > MaxJobLimit {
		doneLimit = MaxJobLimit
	}

	var page JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		running, err := s.runs.RunningJobIDsTx(ctx, tx.Tx)
		if err != nil {
			return err
		}
		where, args := jobWhere(filter, running)
		activeRows, err := tx.QueryContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE state IN ('working','waiting','pr_ready') AND (`+where+`) ORDER BY created_at ASC, id ASC`, args...)
		if err != nil {
			return err
		}
		active, err := scanJobs(activeRows)
		activeRows.Close()
		if err != nil {
			return err
		}

		var doneTotal int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets WHERE state NOT IN ('working','waiting','pr_ready') AND (`+where+`)`, args...).Scan(&doneTotal); err != nil {
			return err
		}

		doneArgs := append(append([]any{}, args...), doneLimit)
		doneRows, err := tx.QueryContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE state NOT IN ('working','waiting','pr_ready') AND (`+where+`) ORDER BY updated_at DESC, id DESC LIMIT ?`, doneArgs...)
		if err != nil {
			return err
		}
		done, err := scanJobs(doneRows)
		doneRows.Close()
		if err != nil {
			return err
		}

		counts, sources, err := jobSummary(ctx, tx, filter.Repo, filter.Source, running)
		if err != nil {
			return err
		}

		combined := make([]Job, 0, len(active)+len(done))
		combined = append(combined, active...)
		combined = append(combined, done...)
		page = JobPage{
			Jobs:      combined,
			Total:     len(active) + doneTotal,
			Limit:     doneLimit,
			Offset:    0,
			HasMore:   doneTotal > len(done),
			DoneTotal: &doneTotal,
			DoneLimit: &doneLimit,
			Counts:    counts,
			Sources:   sources,
		}
		return nil
	})
	if err != nil {
		return JobPage{}, err
	}
	return page, nil
}

// ListJobs lists the newest jobs that match the filter, newest first.
func (s *Store) ListJobs(ctx context.Context, filter JobFilter) ([]Job, error) {
	page, err := s.ListJobsPage(ctx, filter)
	if err != nil {
		return nil, err
	}
	return page.Jobs, nil
}

// LatestMessage returns the newest thing Jidoka said on a job.
func (s *Store) LatestMessage(ctx context.Context, jobID string) (string, error) {
	var body string
	err := s.q().QueryRowContext(ctx, `SELECT body FROM ticket_entries WHERE ticket_id=? AND kind=? ORDER BY id DESC LIMIT 1`, jobID, EntryMessage).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

// LatestJobBySource returns the newest job from a source.
func (s *Store) LatestJobBySource(ctx context.Context, source string) (Job, error) {
	return scanJob(s.q().QueryRowContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE source=? ORDER BY seq DESC, id DESC LIMIT 1`, source))
}

// ApproveGate approves a job waiting at a human approval gate. The job
// works again, resuming at nextStep from the checkpoint its last run saved.
// It returns jobs.ErrNotWaiting when the job is not waiting,
// ErrInvalidResumeStep when nextStep is empty, or jobs.ErrNoCheckpoint when no
// resumable checkpoint exists.
func (s *Store) ApproveGate(ctx context.Context, jobID, by, reason, nextStep string) (Job, error) {
	nextStep = strings.TrimSpace(nextStep)
	if nextStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	event := jobs.GateApproved{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason), NextStep: nextStep}
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = s.resumableRun(ctx, tx, jobID)
		return event, err
	})
}

// DenyGate denies a job waiting at a human approval gate, which cancels it.
func (s *Store) DenyGate(ctx context.Context, jobID, by, reason string) (Job, error) {
	event := jobs.GateDenied{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason)}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

// ExpireGates cancels every waiting job whose gate timed out by now.
func (s *Store) ExpireGates(ctx context.Context, now time.Time) ([]Job, error) {
	if now.IsZero() {
		now = s.now()
	}
	rows, err := s.q().QueryContext(ctx, `SELECT id FROM tickets WHERE state=? AND gate_timeout_at IS NOT NULL AND gate_timeout_at<=? ORDER BY gate_timeout_at ASC, id ASC`, jobs.Waiting, database.Stamp(now))
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}

	var expired []Job
	for _, id := range ids {
		job, applied, err := s.applyAt(ctx, id, jobs.GateTimedOut{}, now)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return expired, err
		}
		if applied {
			expired = append(expired, job)
		}
	}
	return expired, nil
}

// Cancel ends a job. A queued run stops here. A running run is marked, and
// told to stop by its next heartbeat. The mark keeps it cancelled even if the
// job runs again before then, so its result never lands on the new run.
// It returns jobs.ErrEnded when the job has already ended.
func (s *Store) Cancel(ctx context.Context, jobID, by string) (Job, error) {
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return jobs.Cancel{By: by}, nil })
}

// applyLocked loads a job for update, builds the event it takes from it,
// and records what jobs.Decide makes of it.
func (s *Store) applyLocked(ctx context.Context, jobID string, now time.Time, eventFor func(transaction, Job) (jobs.Event, error)) (Job, error) {
	var job Job
	err := s.inTx(ctx, func(tx transaction) error {
		var err error
		if job, err = s.loadJobForUpdate(ctx, tx, jobID); err != nil {
			return err
		}
		event, err := eventFor(tx, job)
		if err != nil {
			return err
		}
		job, err = s.decide(ctx, tx, job, event, linked{}, now)
		return err
	})
	if err != nil {
		return Job{}, err
	}
	return job, nil
}

// Apply records what jobs.Decide makes of event on a job. It returns the
// job as it now stands, and false when the job could not take the event
// in its state, so nothing changed.
func (s *Store) Apply(ctx context.Context, jobID string, event jobs.Event) (Job, bool, error) {
	return s.applyAt(ctx, jobID, event, s.now())
}

func (s *Store) applyAt(ctx context.Context, jobID string, event jobs.Event, now time.Time) (Job, bool, error) {
	job, err := s.applyLocked(ctx, jobID, now, func(transaction, Job) (jobs.Event, error) { return event, nil })
	var illegal *jobs.IllegalError
	if errors.As(err, &illegal) {
		current, err := s.Job(ctx, jobID)
		return current, false, err
	}
	return job, err == nil, err
}

// DeleteJob permanently removes a job and every row belonging to it or
// its runs. It returns ErrNotFound when the job does not exist and
// jobs.ErrStillWorking when the job is still working or has a queued or running
// run.
func (s *Store) DeleteJob(ctx context.Context, jobID string) error {
	return s.inTx(ctx, func(tx transaction) error {
		job, err := s.loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		if job.State == jobs.Working || job.State == jobs.Waiting {
			return jobs.ErrStillWorking
		}
		active, err := s.runs.ActiveCount(ctx, tx.Tx, jobID)
		if err != nil {
			return err
		}
		if active > 0 {
			return jobs.ErrStillWorking
		}
		if err = s.runs.DeleteForJob(ctx, tx.Tx, jobID); err != nil {
			return err
		}
		for _, stmt := range []string{
			`DELETE FROM ticket_entries WHERE ticket_id=?`,
			`DELETE FROM tracker_reports WHERE ticket_id=?`,
			`DELETE FROM human_touches WHERE ticket_id=?`,
			`DELETE FROM pending_triggers WHERE parent_ticket_id=?`,
			`DELETE FROM tickets WHERE id=?`,
		} {
			if _, err = tx.ExecContext(ctx, stmt, jobID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Rerun starts a job's pipeline again from the first step, on the same branch.
// It works on any job with nothing running: done, failed, cancelled, or with
// its pull request open. A cancelled run that has not stopped yet still counts
// as running. The request is logged as a comment from by, so the
// next run sees it and the lost-runner count starts again.
func (s *Store) Rerun(ctx context.Context, jobID, by string) (Job, error) {
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: "Run the job again."}}})
}

// RerunFromStep resumes a failed job from fromStep using the checkpoint saved
// by its latest failed run. It returns jobs.ErrNoCheckpoint when the latest run
// has no saved checkpoint, or jobs.ErrStillWorking when a run is still active.
func (s *Store) RerunFromStep(ctx context.Context, jobID, by, fromStep string) (Job, error) {
	fromStep = strings.TrimSpace(fromStep)
	if fromStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: fmt.Sprintf("Retry from step %s.", fromStep)}}, FromStep: fromStep})
}

// Reply adds comments to an ended job and runs it again on the same
// branch. The new run's prompt is the whole log, so it sees them. It returns
// jobs.ErrStillWorking while any run of the job is queued or running.
func (s *Store) Reply(ctx context.Context, jobID, by string, comments []jobs.Comment) (Job, error) {
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, Touch: jobs.TouchReply, Comments: comments})
}

func (s *Store) runAgain(ctx context.Context, jobID string, event jobs.RunAgain) (Job, error) {
	job, err := s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		var err error
		if event.Busy, err = s.busy(ctx, tx, job); err != nil {
			return nil, err
		}
		if event.FromStep != "" {
			event.CheckpointRun, err = s.resumableRun(ctx, tx, jobID)
		}
		return event, err
	})
	if err != nil && isScheduleActiveUniqueViolation(err) {
		return Job{}, jobs.ErrStillWorking
	}
	return job, err
}

// resumableRun is the job's latest run when it saved a checkpoint a new
// run can resume from, or empty.
func (s *Store) resumableRun(ctx context.Context, tx transaction, jobID string) (string, error) {
	latest, _, err := s.runs.LatestCheckpointTx(ctx, tx.Tx, jobID)
	return latest.RunID, err
}

// retell makes the job's tracker hear these milestones again.
func retell(ctx context.Context, q querier, jobID string, milestones []jobs.Milestone) error {
	args := []any{jobID}
	for _, milestone := range milestones {
		args = append(args, milestone)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(milestones)), ",")
	_, err := q.ExecContext(ctx, `DELETE FROM tracker_reports WHERE ticket_id=? AND kind IN (`+placeholders+`)`, args...)
	return err
}

// JobsAwaitingRun lists working jobs with no queued or running agent run.
// The jobs and the runs are read in one snapshot.
func (s *Store) JobsAwaitingRun(ctx context.Context) ([]Job, error) {
	awaiting := []Job{}
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		active, err := s.runs.ActiveAgentJobs(ctx, tx.Tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE state=? ORDER BY created_at`, jobs.Working)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			job, err := scanJob(rows)
			if err != nil {
				return err
			}
			if !active[job.ID] {
				awaiting = append(awaiting, job)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return awaiting, nil
}

// TurnsSinceHuman counts agent runs since the last input entry (human input or
// automatic PR Steward requeue). Input not yet given to a run means none have
// happened since.
func (s *Store) TurnsSinceHuman(ctx context.Context, jobID string) (int, error) {
	var consumed sql.NullString
	err := s.q().QueryRowContext(ctx, `SELECT consumed_by_run FROM ticket_entries WHERE ticket_id=? AND kind IN (?,?,?,?) ORDER BY id DESC LIMIT 1`, jobID, EntryRequest, EntryComment, EntryReview, EntryCI).Scan(&consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil || !consumed.Valid {
		return 0, err
	}
	return s.runs.AgentRunsSince(ctx, jobID, consumed.String)
}

// LastReport returns the text of the job's newest agent report.
func (s *Store) LastReport(ctx context.Context, jobID string) (string, error) {
	var body string
	err := s.q().QueryRowContext(ctx, `SELECT body FROM ticket_entries WHERE ticket_id=? AND kind=? ORDER BY id DESC LIMIT 1`, jobID, EntryReport).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

// QueueRun adds an agent run for a working job. The state is read in the same
// transaction, so a job that was cancelled or merged a moment ago gets no run.
// factorySnapshot is the hash of the factory and settings the run is promised,
// which the run keeps for its whole life. keep stores the snapshot it names, or
// marks it as used, in the same transaction, so a prune can never delete it
// from under the run. An empty hash queues a run with no snapshot, and keep is
// not called.
func (s *Store) QueueRun(ctx context.Context, jobID, harness string, snapshot Snapshot) (runstore.Run, error) {
	var run runstore.Run
	err := s.inTx(ctx, func(tx transaction) error {
		job, err := s.loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		if job.State != jobs.Working {
			return jobs.ErrNotWorking
		}
		hash := ""
		if snapshot != nil {
			if err := snapshot.Keep(ctx, tx.Tx); err != nil {
				return err
			}
			hash = snapshot.Hash()
		}
		run, err = s.runs.Enqueue(ctx, tx.Tx, runstore.NewRun{
			JobID:           jobID,
			Harness:         harness,
			ResumeFromStep:  job.ResumeFromStep,
			CheckpointRunID: job.ResumeCheckpointRun,
			FactorySnapshot: hash,
		}, s.now())
		return err
	})
	return run, err
}

// firstAccepted returns the first queued run for these harnesses whose job
// accept allows, or ErrNotFound.
func (s *Store) firstAccepted(ctx context.Context, harnesses []string, accept func(runstore.Run, Job) bool) (runstore.Run, error) {
	// Page through the queue, so runs this runner cannot take never hide a
	// run it can behind them.
	for offset := 0; ; offset += claimPage {
		queued, err := s.runs.Queued(ctx, harnesses, claimPage, offset)
		if err != nil {
			return runstore.Run{}, err
		}
		for _, run := range queued {
			if accept == nil {
				return run, nil
			}
			job, err := loadJob(ctx, s.q(), run.JobID)
			if err != nil {
				return runstore.Run{}, err
			}
			if accept(run, job) {
				return run, nil
			}
		}
		if len(queued) < claimPage {
			return runstore.Run{}, ErrNotFound
		}
	}
}

// claimPage is how many queued runs a claim reads at a time.
var claimPage = 500

const maxClaimRetries = 32

// ClaimRun gives the oldest queued run for these harnesses that accept allows,
// given the run and its job, to a runner, and marks waiting input as read by
// it. A nil accept allows every run. It returns nil when no such run is queued.
func (s *Store) ClaimRun(ctx context.Context, runner string, harnesses []string, leaseUntil time.Time, accept func(runstore.Run, Job) bool) (*Claim, error) {
	if len(harnesses) == 0 {
		return nil, nil
	}
	for range maxClaimRetries {
		candidate, err := s.firstAccepted(ctx, harnesses, accept)
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var claim *Claim
		err = s.inTx(ctx, func(tx transaction) error {
			// Global lock order: jobs FOR UPDATE before updating runs.
			_, err := s.loadJobForUpdate(ctx, tx, candidate.JobID)
			if errors.Is(err, ErrNotFound) {
				return runstore.ErrContended
			}
			if err != nil {
				return err
			}
			now := s.now()
			if err = s.runs.Claim(ctx, tx.Tx, candidate.ID, runner, leaseUntil, now); err != nil {
				return err
			}
			// The job moves from queued to running, so it has changed.
			if _, err = tx.ExecContext(ctx, `UPDATE tickets SET updated_at=? WHERE id=?`, database.Stamp(now), candidate.JobID); err != nil {
				return err
			}
			if candidate.Kind == runstore.KindAgent {
				if _, err = tx.ExecContext(ctx, `UPDATE ticket_entries SET consumed_by_run=? WHERE ticket_id=? AND consumed_by_run IS NULL AND kind IN (?,?,?,?)`, candidate.ID, candidate.JobID, EntryRequest, EntryComment, EntryReview, EntryCI); err != nil {
					return err
				}
			}
			run, err := s.runs.GetTx(ctx, tx.Tx, candidate.ID)
			if err != nil {
				return err
			}
			job, err := loadJob(ctx, tx, candidate.JobID)
			if err != nil {
				return err
			}
			entries, err := loadEntries(ctx, tx, candidate.JobID)
			if err != nil {
				return err
			}
			claim = &Claim{Run: run, Job: job, Entries: entries}
			return nil
		})
		if errors.Is(err, runstore.ErrContended) {
			continue
		}
		return claim, err
	}
	return nil, nil
}

// RenewLease extends a running run's lease and reports whether it should stop.
func (s *Store) RenewLease(ctx context.Context, runID string, leaseUntil time.Time) (bool, error) {
	cancel := false
	err := s.inTx(ctx, func(tx transaction) error {
		jobID, err := s.runs.JobOf(ctx, tx.Tx, runID)
		if err != nil {
			return err
		}
		// Global lock order: jobs FOR UPDATE -> runs FOR UPDATE.
		job, err := s.loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		run, err := s.runs.LockRunning(ctx, tx.Tx, runID)
		if err != nil {
			return err
		}
		cancel = run.ShouldStop(job.State == jobs.Working)
		return s.runs.Renew(ctx, tx.Tx, runID, leaseUntil)
	})
	return cancel, err
}

// CompleteRun records a run's end. When the run was its working job's
// turn, ended says how the run went and jobs.Decide says what becomes of the
// job; the store fills in the run's final status and whether input arrived
// meanwhile. It returns the updated job and true when the job moved.
func (s *Store) CompleteRun(ctx context.Context, completion runstore.Completion, ended jobs.RunEnded, triggers, onMerge []PendingTrigger) (Job, bool, error) {
	var updated Job
	var transitioned bool
	err := s.inTx(ctx, func(tx transaction) error {
		jobID, err := s.runs.JobOf(ctx, tx.Tx, completion.RunID)
		if err != nil {
			return err
		}
		// Global lock order: jobs FOR UPDATE -> runs FOR UPDATE.
		job, err := s.loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		run, err := s.runs.LockRunning(ctx, tx.Tx, completion.RunID)
		if err != nil {
			return err
		}
		final, err := runs.Decide(run, runs.Ended{Reported: completion.Status, Turn: job.State == jobs.Working})
		if err != nil {
			return err
		}
		status, failedStep, checkpoint := final.State, completion.FailedStep, completion.Checkpoint
		if run.CancelRequested {
			// Someone cancelled this run. Its checkpoint is no use to anyone.
			checkpoint = nil
		}

		// A cancelled run never moves its job, which may already be running again.
		isTurn := job.State == jobs.Working && !run.CancelRequested
		now := s.now()
		var next jobs.Job
		var effects []jobs.Effect
		if isTurn {
			ended.Status = status
			var waiting int
			if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ticket_entries WHERE ticket_id=? AND consumed_by_run IS NULL AND kind IN (?,?,?,?)`, job.ID, EntryRequest, EntryComment, EntryReview, EntryCI).Scan(&waiting); err != nil {
				return err
			}
			ended.UnreadInput = waiting > 0
			if next, effects, err = jobs.Decide(job.Job, ended, now); err != nil {
				return err
			}
			for _, effect := range effects {
				if failed, ok := effect.(jobs.FailRun); ok {
					status, failedStep, checkpoint = runs.Failed, failed.Step, nil
				}
			}
		}

		finished := completion
		finished.Status, finished.FailedStep, finished.Checkpoint = status, failedStep, checkpoint
		if err = s.runs.Finish(ctx, tx.Tx, finished, now); err != nil {
			return err
		}
		if !isTurn {
			return nil
		}
		if err = s.record(ctx, tx, job, next, effects, linked{run: completion.RunID, step: triggers, onMerge: onMerge}, now); err != nil {
			return err
		}
		updated, err = loadJob(ctx, tx, job.ID)
		transitioned = err == nil
		return err
	})
	if err != nil {
		return Job{}, false, err
	}
	return updated, transitioned, nil
}

// ActiveJobFor finds the active job on an issue or PR number.
func (s *Store) ActiveJobFor(ctx context.Context, repo string, number int) (Job, error) {
	return scanJob(s.q().QueryRowContext(ctx, `SELECT `+jobColumns+` FROM tickets WHERE repo=? AND (issue_number=? OR pr_number=?) AND state IN (?,?,?) ORDER BY created_at DESC LIMIT 1`, repo, number, number, jobs.Working, jobs.Waiting, jobs.PRReady))
}

// Cursor returns a source's stored position. The bool is false on first use.
func (s *Store) Cursor(ctx context.Context, source, repo string) (time.Time, bool, error) {
	var value string
	err := s.q().QueryRowContext(ctx, `SELECT cursor FROM source_cursors WHERE source=? AND repo=?`, source, repo).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return parsed, err == nil, err
}

// SetCursor stores a source's position.
func (s *Store) SetCursor(ctx context.Context, source, repo string, value time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO source_cursors(source,repo,cursor) VALUES(?,?,?) ON CONFLICT(source,repo) DO UPDATE SET cursor=excluded.cursor`, source, repo, database.Stamp(value))
	return err
}

// Outbound is one message waiting to be posted.
type Outbound struct {
	EntryID int64
	Repo    string
	Number  int
	Body    string
}

// UnpostedMessages lists messages to post on GitHub, oldest first. Only jobs
// that came from an issue post comments to GitHub.
func (s *Store) UnpostedMessages(ctx context.Context) ([]Outbound, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT e.id,t.repo,t.issue_number,e.body FROM ticket_entries e JOIN tickets t ON t.id=e.ticket_id WHERE e.kind=? AND e.posted_at IS NULL AND t.issue_number IS NOT NULL ORDER BY e.id`, EntryMessage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []Outbound{}
	for rows.Next() {
		var message Outbound
		if err := rows.Scan(&message.EntryID, &message.Repo, &message.Number, &message.Body); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

// MarkPosted records that a message reached GitHub.
func (s *Store) MarkPosted(ctx context.Context, entryID int64) error {
	_, err := s.q().ExecContext(ctx, `UPDATE ticket_entries SET posted_at=? WHERE id=?`, database.Stamp(s.now()), entryID)
	return err
}
