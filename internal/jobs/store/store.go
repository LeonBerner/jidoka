// Package jobstore stores tickets and their log, and records what the job and
// run lifecycles decide. It owns the tables `tickets`, `ticket_entries`,
// `pending_triggers`, `tracker_reports`, `human_touches` and `source_cursors`,
// and no other module writes them.
//
// A ticket's runs live in the runs store. The transactions that change a
// ticket and its runs together are here, and take the ticket's row before the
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

type Ticket struct {
	ID string `json:"id"`
	// Source is where in Jidoka the ticket came in: api, run, a tracker's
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
	// ParentTicketID is the parent ticket that triggered this child job, if any.
	ParentTicketID string `json:"parent_ticket_id,omitempty"`
	// MergeSHA is the merge commit SHA passed to a child job triggered on_merge.
	MergeSHA string `json:"merge_sha,omitempty"`
	// Job is the ticket's lifecycle, which only jobs.Decide changes.
	jobs.Job
}

// Branch is the one branch every run of this ticket works on.
func (t Ticket) Branch() string { return "jidoka/" + t.ID }

// DefaultTicketLimit is how many tickets a list returns when no limit is given.
// MaxTicketLimit is the largest page size a caller can ask for.
// DefaultBoardDoneLimit is how many finished jobs the Board's Done column shows.
const (
	DefaultTicketLimit    = 200
	MaxTicketLimit        = 200
	DefaultBoardDoneLimit = 20
	maxListedTickets      = DefaultTicketLimit
)

type Entry struct {
	ID            int64      `json:"id"`
	TicketID      string     `json:"ticket_id"`
	Kind          string     `json:"kind"`
	Author        string     `json:"author"`
	Body          string     `json:"body"`
	CreatedAt     time.Time  `json:"created_at"`
	ConsumedByRun string     `json:"consumed_by_run,omitempty"`
	PostedAt      *time.Time `json:"posted_at,omitempty"`
}

// NewTicket is one piece of intake. SourceKey makes it idempotent.
type NewTicket struct {
	Source string
	// Origin is where the job came from, such as web or linear. Empty works
	// it out from Source and SourceKey.
	Origin string
	// SourceURL links to the original issue or message. Anything but an http
	// or https URL is dropped.
	SourceURL      string
	Repo           string
	BaseBranch     string
	IssueNumber    int
	Title          string
	Body           string
	Agent          string
	Harness        string
	Model          string
	RunsOn         []string
	Vars           map[string]string
	ParentTicketID string
	MergeSHA       string
	CreatedBy      string
	SourceKey      string
}

// Input is new text for an existing ticket. SourceKey makes it idempotent.
type Input struct {
	Kind      string
	Author    string
	Body      string
	SourceKey string
}

// Claim is a run given to a runner, with the ticket and log it works from.
type Claim struct {
	Run     runstore.Run
	Ticket  Ticket
	Entries []Entry
}

type querier = database.Querier

// New returns the store of jobs and the rest of what tickets owns, in db. It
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

// transaction is one database transaction, which the ticket queries and the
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

const ticketColumns = `id,source,origin,source_url,repo,COALESCE(base_branch,''),issue_number,title,state,agent,COALESCE(harness,''),COALESCE(model,''),COALESCE(runs_on,''),COALESCE(vars,''),pr_number,COALESCE(previous_pr_number,0),created_by,human_commits,merged_at,created_at,updated_at,COALESCE(pr_state,''),pr_state_at,pr_opened_at,human_reviews,first_review_at,COALESCE(shipping,''),COALESCE(merge_gate_decision,''),COALESCE(merge_gate_risk,''),COALESCE(merge_gate_reason,''),COALESCE(steward_retries,0),COALESCE(gate_step,''),COALESCE(gate_message,''),COALESCE(gate_details,''),gate_waiting_since,gate_timeout_at,COALESCE(gate_decided_by,''),gate_decided_at,COALESCE(gate_decision,''),COALESCE(gate_reason,''),remaining_timeout_ms,COALESCE(resume_from_step,''),COALESCE(resume_checkpoint_run,''),COALESCE(parent_ticket_id,''),COALESCE(merge_sha,'')`

type scanner interface{ Scan(...any) error }

func scanTicket(row scanner) (Ticket, error) {
	var ticket Ticket
	var issue, pr, commits, reviews, remainingTimeout sql.NullInt64
	var merged, prStateAt, prOpenedAt, firstReview, gateWaitingSince, gateTimeoutAt, gateDecidedAt sql.NullString
	var runsOn, rawVars, created, updated string
	var gate jobs.Gate
	if err := row.Scan(&ticket.ID, &ticket.Source, &ticket.Origin, &ticket.SourceURL, &ticket.Repo, &ticket.BaseBranch, &issue, &ticket.Title, &ticket.State, &ticket.Agent, &ticket.Harness, &ticket.Model, &runsOn, &rawVars, &pr, &ticket.PreviousPRNumber, &ticket.CreatedBy, &commits, &merged, &created, &updated, &ticket.PRState, &prStateAt, &prOpenedAt, &reviews, &firstReview, &ticket.Shipping, &ticket.MergeGateDecision, &ticket.MergeGateRisk, &ticket.MergeGateReason, &ticket.StewardRetries, &gate.Step, &gate.Message, &gate.Details, &gateWaitingSince, &gateTimeoutAt, &gate.DecidedBy, &gateDecidedAt, &gate.Decision, &gate.Reason, &remainingTimeout, &ticket.ResumeFromStep, &ticket.ResumeCheckpointRun, &ticket.ParentTicketID, &ticket.MergeSHA); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Ticket{}, ErrNotFound
		}
		return Ticket{}, err
	}
	ticket.RunsOn = splitLabels(runsOn)
	var err error
	if ticket.Vars, err = decodeVars(rawVars); err != nil {
		return Ticket{}, err
	}
	ticket.Automation = strings.HasPrefix(ticket.Source, sourceSchedulePrefix)
	ticket.IssueNumber, ticket.PRNumber = int(issue.Int64), int(pr.Int64)
	if commits.Valid {
		count := int(commits.Int64)
		ticket.HumanCommits = &count
	}
	ticket.MergedAt = database.ParseTime(merged)
	ticket.PRStateAt = database.ParseTime(prStateAt)
	ticket.PROpenedAt = database.ParseTime(prOpenedAt)
	if reviews.Valid {
		ticket.Reviews = &jobs.Reviews{Count: int(reviews.Int64), First: database.ParseTime(firstReview)}
	}
	ticket.CreatedAt = *database.ParseTime(sql.NullString{String: created, Valid: true})
	ticket.UpdatedAt = *database.ParseTime(sql.NullString{String: updated, Valid: true})
	gate.WaitingSince = database.ParseTime(gateWaitingSince)
	gate.TimeoutAt = database.ParseTime(gateTimeoutAt)
	gate.DecidedAt = database.ParseTime(gateDecidedAt)
	if gate != (jobs.Gate{}) {
		ticket.Gate = &gate
	}
	if remainingTimeout.Valid {
		ms := remainingTimeout.Int64
		ticket.RemainingTimeoutMillis = &ms
	}
	return ticket, nil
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

// decide asks jobs.Decide what event makes of ticket, records the answer,
// and returns the ticket as it now stands.
func (s *Store) decide(ctx context.Context, tx transaction, ticket Ticket, event jobs.Event, with linked, now time.Time) (Ticket, error) {
	next, effects, err := jobs.Decide(ticket.Job, event, now)
	if err != nil {
		return ticket, err
	}
	if err := s.record(ctx, tx, ticket, next, effects, with, now); err != nil {
		return ticket, err
	}
	return loadTicket(ctx, tx, ticket.ID)
}

// record saves the job jobs.Decide returned and carries out its effects.
func (s *Store) record(ctx context.Context, tx transaction, ticket Ticket, next jobs.Job, effects []jobs.Effect, with linked, now time.Time) error {
	if err := saveJob(ctx, tx, ticket.ID, next); err != nil {
		return err
	}
	for _, effect := range effects {
		var err error
		switch effect := effect.(type) {
		case jobs.Post:
			err = insertMessage(ctx, tx, ticket, effect.Body, nil, now)
		case jobs.Report:
			err = insertEntry(ctx, tx, ticket.ID, EntryReport, ticket.Agent, effect.Body, nil, now)
		case jobs.Log:
			err = insertEntry(ctx, tx, ticket.ID, effect.Input.Kind, effect.Input.By, effect.Input.Body, nullableString(effect.Input.Key), now)
		case jobs.Note:
			err = insertEntry(ctx, tx, ticket.ID, EntryComment, effect.By, effect.Comment.Body, nullableString(effect.Comment.Key), now)
		case jobs.Prompt:
			err = insertEntry(ctx, tx, ticket.ID, EntryCI, authorJidoka, effect.Body, nil, now)
		case jobs.StopRuns:
			err = s.runs.StopForJob(ctx, tx.Tx, ticket.ID, now)
		case jobs.DropCheckpoints:
			keep := ""
			if effect.KeepRun {
				keep = with.run
			}
			err = s.runs.DropCheckpoints(ctx, tx.Tx, ticket.ID, keep)
		case jobs.FailRun:
			// CompleteRun records the run as failed before it records the job.
		case jobs.StartLinked:
			triggers := with.step
			if effect.OnMerge {
				triggers = with.onMerge
			}
			err = insertPendingTriggers(ctx, tx, triggers, now)
		case jobs.RecordTouch:
			_, err = tx.ExecContext(ctx, `INSERT INTO human_touches(ticket_id,kind,author,at) VALUES(?,?,?,?)`, ticket.ID, effect.Touch, effect.By, database.Stamp(now))
		case jobs.ForgetTouches:
			_, err = tx.ExecContext(ctx, `DELETE FROM human_touches WHERE ticket_id=?`, ticket.ID)
		case jobs.Retell:
			err = retell(ctx, tx, ticket.ID, effect.Milestones)
		default:
			err = fmt.Errorf("jobs: unknown effect %T", effect)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func loadTicket(ctx context.Context, q querier, id string) (Ticket, error) {
	return scanTicket(q.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE id=?`, id))
}

func (s *Store) loadTicketForUpdate(ctx context.Context, q querier, id string) (Ticket, error) {
	return scanTicket(q.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE id=?`+s.forUpdate(), id))
}

func (s *Store) Ticket(ctx context.Context, id string) (Ticket, error) {
	return loadTicket(ctx, s.q(), id)
}

// ChildTickets lists direct child tickets triggered by parentID, oldest first.
func (s *Store) ChildTickets(ctx context.Context, parentID string) ([]Ticket, error) {
	if parentID == "" {
		return []Ticket{}, nil
	}
	rows, err := s.q().QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE parent_ticket_id=? ORDER BY seq ASC, id ASC`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	children := []Ticket{}
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		children = append(children, ticket)
	}
	return children, rows.Err()
}

// LatestCheckpoint returns the run ID and saved checkpoint of a ticket's
// latest run when that run failed or timed out and saved a checkpoint, and
// jobs.ErrNoCheckpoint otherwise.
func (s *Store) LatestCheckpoint(ctx context.Context, ticketID string) (string, *runnerv1.Checkpoint, error) {
	latest, ok, err := s.runs.LatestCheckpoint(ctx, ticketID)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, jobs.ErrNoCheckpoint
	}
	return latest.RunID, latest.Checkpoint, nil
}

func loadEntries(ctx context.Context, q querier, ticketID string) ([]Entry, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,ticket_id,kind,author,body,created_at,consumed_by_run,posted_at FROM ticket_entries WHERE ticket_id=? ORDER BY id`, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		var created string
		var consumed, posted sql.NullString
		if err := rows.Scan(&entry.ID, &entry.TicketID, &entry.Kind, &entry.Author, &entry.Body, &created, &consumed, &posted); err != nil {
			return nil, err
		}
		entry.CreatedAt = *database.ParseTime(sql.NullString{String: created, Valid: true})
		entry.ConsumedByRun = consumed.String
		entry.PostedAt = database.ParseTime(posted)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// Entries lists a ticket's log, oldest first.
func (s *Store) Entries(ctx context.Context, ticketID string) ([]Entry, error) {
	return loadEntries(ctx, s.q(), ticketID)
}

func insertEntry(ctx context.Context, q querier, ticketID, kind, author, body string, sourceKey any, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ticket_entries(ticket_id,kind,author,body,source_key,created_at) VALUES(?,?,?,?,?,?)`, ticketID, kind, author, body, sourceKey, database.Stamp(now))
	return err
}

// insertMessage adds an outbound message. Only jobs that came from an issue
// post comments back to GitHub; for all other jobs, the message is marked
// handled and shows only in Jidoka.
func insertMessage(ctx context.Context, q querier, ticket Ticket, body string, sourceKey any, now time.Time) error {
	var posted any
	if ticket.IssueNumber == 0 {
		posted = database.Stamp(now)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO ticket_entries(ticket_id,kind,author,body,source_key,created_at,posted_at) VALUES(?,?,?,?,?,?,?)`, ticket.ID, EntryMessage, authorJidoka, body, sourceKey, database.Stamp(now), posted)
	return err
}

func ticketForSourceKey(ctx context.Context, q querier, key string) (Ticket, error) {
	var id string
	if err := q.QueryRowContext(ctx, `SELECT ticket_id FROM ticket_entries WHERE source_key=?`, key).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Ticket{}, ErrNotFound
		}
		return Ticket{}, err
	}
	return loadTicket(ctx, q, id)
}

func (s *Store) findExistingTicket(ctx context.Context, q querier, request NewTicket) (Ticket, error) {
	existing, err := ticketForSourceKey(ctx, q, request.SourceKey)
	if err == nil || !errors.Is(err, ErrNotFound) {
		return existing, err
	}
	if request.IssueNumber != 0 {
		existing, err = scanTicket(q.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE repo=? AND issue_number=? AND state IN ('working','waiting','pr_ready')`, request.Repo, request.IssueNumber))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return existing, err
		}
	}
	if strings.HasPrefix(request.Source, sourceSchedulePrefix) {
		// An automation runs one ticket at a time. Jidoka no longer
		// follows pull requests, so an open one does not hold the schedule.
		existing, err = scanTicket(q.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE source=? AND state IN (?,?) LIMIT 1`, request.Source, jobs.Working, jobs.Waiting))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return existing, err
		}
	}
	return Ticket{}, ErrNotFound
}

// CreateTicket returns the existing ticket for a repeated source key or for an
// issue that already has an active ticket. The bool reports whether it created one.
func (s *Store) CreateTicket(ctx context.Context, request NewTicket) (Ticket, bool, error) {
	if request.Source == "" || request.Repo == "" || request.Body == "" || request.Agent == "" || request.SourceKey == "" {
		return Ticket{}, false, errors.New("source, repo, body, agent and source key are required")
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return Ticket{}, false, err
	}
	runsOn, err := config.NormalizeLabels(request.RunsOn)
	if err != nil {
		return Ticket{}, false, fmt.Errorf("runs_on: %w", err)
	}
	encodedVars, err := encodeVars(request.Vars)
	if err != nil {
		return Ticket{}, false, err
	}
	id, err := randomHex(8)
	if err != nil {
		return Ticket{}, false, err
	}
	id = "t_" + id
	var ticket Ticket
	created := false
	err = s.inTx(ctx, func(tx transaction) error {
		existing, err := s.findExistingTicket(ctx, tx, request)
		if err == nil {
			ticket = existing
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
		if _, err = tx.ExecContext(ctx, insertQuery, id, request.Source, origin, SourceURL(request.SourceURL), request.Repo, request.BaseBranch, nullableInt(request.IssueNumber), request.Title, jobs.Working, request.Agent, request.Harness, request.Model, strings.Join(runsOn, ","), encodedVars, request.ParentTicketID, request.MergeSHA, request.CreatedBy, database.Stamp(now), database.Stamp(now)); err != nil {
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
		ticket, err = loadTicket(ctx, tx, id)
		return err
	})
	if err != nil && database.IsUniqueViolation(err) {
		if existing, lookupErr := s.findExistingTicket(ctx, s.q(), request); lookupErr == nil {
			return existing, false, nil
		}
	}
	return ticket, created, err
}

func hasOtherWorkingScheduleTicket(ctx context.Context, q querier, ticket Ticket) (bool, error) {
	if !ticket.Automation {
		return false, nil
	}
	var otherWorking int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets WHERE source=? AND state IN (?,?) AND id<>?`, ticket.Source, jobs.Working, jobs.Waiting, ticket.ID).Scan(&otherWorking); err != nil {
		return false, err
	}
	return otherWorking > 0, nil
}

// busy reports whether a run of the ticket, or another ticket of its
// automation, is going, so the ticket cannot run again yet.
func (s *Store) busy(ctx context.Context, tx transaction, ticket Ticket) (bool, error) {
	if otherWorking, err := hasOtherWorkingScheduleTicket(ctx, tx, ticket); err != nil || otherWorking {
		return otherWorking, err
	}
	active, err := s.runs.ActiveCount(ctx, tx.Tx, ticket.ID)
	return active > 0, err
}

// AddInput appends new text to an active ticket and applies its state row. The
// bool reports whether the entry was added. It returns jobs.ErrStillWorking
// when moving a scheduled ticket from pr_ready to working would conflict with
// another working ticket for the same schedule.
func (s *Store) AddInput(ctx context.Context, ticketID string, input Input) (Ticket, bool, error) {
	var ticket Ticket
	added := false
	err := s.inTx(ctx, func(tx transaction) error {
		var err error
		if ticket, err = s.loadTicketForUpdate(ctx, tx, ticketID); err != nil {
			return err
		}
		if input.SourceKey != "" {
			if _, err = ticketForSourceKey(ctx, tx, input.SourceKey); err == nil {
				return nil
			} else if !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		event := jobs.InputAdded{Input: jobs.Input{Kind: input.Kind, By: input.Author, Body: input.Body, Key: input.SourceKey}}
		if ticket.State == jobs.PRReady {
			if event.ScheduleBusy, err = hasOtherWorkingScheduleTicket(ctx, tx, ticket); err != nil {
				return err
			}
		}
		updated, err := s.decide(ctx, tx, ticket, event, linked{}, s.now())
		if errors.Is(err, jobs.ErrEnded) {
			return nil
		}
		ticket, added = updated, err == nil
		return err
	})
	if err != nil {
		if isScheduleActiveUniqueViolation(err) {
			return Ticket{}, false, jobs.ErrStillWorking
		}
		if input.SourceKey != "" && isSourceKeyUniqueViolation(err) {
			if _, keyErr := ticketForSourceKey(ctx, s.q(), input.SourceKey); keyErr == nil {
				if existing, lookupErr := s.Ticket(ctx, ticketID); lookupErr == nil {
					return existing, false, nil
				}
			}
		}
		return Ticket{}, false, err
	}
	return ticket, added, nil
}

// TicketBySourceKey finds the ticket that a piece of intake went to.
func (s *Store) TicketBySourceKey(ctx context.Context, key string) (Ticket, error) {
	return ticketForSourceKey(ctx, s.q(), key)
}

// TicketFilter picks the tickets a list shows. An empty field matches all.
type TicketFilter struct {
	State string
	// States, when non-empty, matches tickets in any of these states, including
	// "running" and "queued" which distinguish working tickets held by a runner.
	States []string
	Repo   string
	// Source is where the jobs came from, such as web or linear.
	Source string
	// Sort orders results: "" or "created" puts newest created first;
	// "updated" puts most recently updated first.
	Sort string
	// Limit caps one page. Zero uses DefaultTicketLimit.
	Limit int
	// Offset skips the first Offset matching tickets.
	Offset int
}

// TicketCounts counts jobs in each UI quick filter within the current repo and source.
type TicketCounts struct {
	Queued      int `json:"queued"`
	Running     int `json:"running"`
	Waiting     int `json:"waiting"`
	Done        int `json:"done"`
	Failed      int `json:"failed"`
	NeedsPerson int `json:"needs_person"`
	Cancelled   int `json:"cancelled"`
}

// TicketPage is one page of tickets, with the total matching count and
// whether more tickets follow this page.
type TicketPage struct {
	Tickets   []Ticket     `json:"tickets"`
	Total     int          `json:"total"`
	Limit     int          `json:"limit"`
	Offset    int          `json:"offset"`
	HasMore   bool         `json:"has_more"`
	DoneTotal *int         `json:"done_total,omitempty"`
	DoneLimit *int         `json:"done_limit,omitempty"`
	Counts    TicketCounts `json:"counts"`
	Sources   []string     `json:"sources"`
}

// runningExpr is the SQL that says a ticket has a run running, given the
// tickets that do, which the runs store names. Its arguments are the IDs. The
// ticket queries never join the run tables.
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

// ticketWhere is the condition a filter puts on tickets, with its arguments.
// running holds the tickets that have a run running.
func ticketWhere(filter TicketFilter, running map[string]bool) (string, []any) {
	runningTicket, runningArgs := runningExpr(running)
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
				parts = append(parts, `(state='working' AND `+runningTicket+`)`)
				args = append(args, runningArgs...)
			case "queued":
				parts = append(parts, `(state='working' AND NOT `+runningTicket+`)`)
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

func scanTickets(rows *sql.Rows) ([]Ticket, error) {
	found := []Ticket{}
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, ticket)
	}
	return found, rows.Err()
}

func ticketSummary(ctx context.Context, q querier, repo, source string, running map[string]bool) (TicketCounts, []string, error) {
	var counts TicketCounts
	runningTicket, runningArgs := runningExpr(running)
	rows, err := q.QueryContext(ctx, `SELECT state,`+runningTicket+`,COUNT(*) FROM tickets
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

// ListTicketsPage lists one page of tickets matching the filter, with total
// matching count, filter counts, and available sources.
func (s *Store) ListTicketsPage(ctx context.Context, filter TicketFilter) (TicketPage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultTicketLimit
	}
	if limit > MaxTicketLimit {
		limit = MaxTicketLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	orderBy := "created_at DESC, id DESC"
	if filter.Sort == "updated" {
		orderBy = "updated_at DESC, id DESC"
	}

	var page TicketPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		// The runs are read in the same snapshot as the tickets, so the
		// totals, the page and the queued and running counts agree.
		running, err := s.runs.RunningJobIDsTx(ctx, tx.Tx)
		if err != nil {
			return err
		}
		where, args := ticketWhere(filter, running)
		var total int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets WHERE `+where, args...).Scan(&total); err != nil {
			return err
		}

		pageArgs := append(append([]any{}, args...), limit, offset)
		rows, err := tx.QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`, pageArgs...)
		if err != nil {
			return err
		}
		found, err := scanTickets(rows)
		rows.Close()
		if err != nil {
			return err
		}

		counts, sources, err := ticketSummary(ctx, tx, filter.Repo, filter.Source, running)
		if err != nil {
			return err
		}
		page = TicketPage{
			Tickets: found,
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
		return TicketPage{}, err
	}
	return page, nil
}

// ListBoardTickets returns every matching active (queued, running, waiting, or
// in-review) ticket uncapped, plus at most doneLimit of the most recently
// updated finished tickets.
func (s *Store) ListBoardTickets(ctx context.Context, filter TicketFilter, doneLimit int) (TicketPage, error) {
	if doneLimit <= 0 {
		doneLimit = DefaultBoardDoneLimit
	}
	if doneLimit > MaxTicketLimit {
		doneLimit = MaxTicketLimit
	}

	var page TicketPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		running, err := s.runs.RunningJobIDsTx(ctx, tx.Tx)
		if err != nil {
			return err
		}
		where, args := ticketWhere(filter, running)
		activeRows, err := tx.QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE state IN ('working','waiting','pr_ready') AND (`+where+`) ORDER BY created_at ASC, id ASC`, args...)
		if err != nil {
			return err
		}
		active, err := scanTickets(activeRows)
		activeRows.Close()
		if err != nil {
			return err
		}

		var doneTotal int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets WHERE state NOT IN ('working','waiting','pr_ready') AND (`+where+`)`, args...).Scan(&doneTotal); err != nil {
			return err
		}

		doneArgs := append(append([]any{}, args...), doneLimit)
		doneRows, err := tx.QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE state NOT IN ('working','waiting','pr_ready') AND (`+where+`) ORDER BY updated_at DESC, id DESC LIMIT ?`, doneArgs...)
		if err != nil {
			return err
		}
		done, err := scanTickets(doneRows)
		doneRows.Close()
		if err != nil {
			return err
		}

		counts, sources, err := ticketSummary(ctx, tx, filter.Repo, filter.Source, running)
		if err != nil {
			return err
		}

		combined := make([]Ticket, 0, len(active)+len(done))
		combined = append(combined, active...)
		combined = append(combined, done...)
		page = TicketPage{
			Tickets:   combined,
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
		return TicketPage{}, err
	}
	return page, nil
}

// ListTickets lists the newest tickets that match the filter, newest first.
func (s *Store) ListTickets(ctx context.Context, filter TicketFilter) ([]Ticket, error) {
	page, err := s.ListTicketsPage(ctx, filter)
	if err != nil {
		return nil, err
	}
	return page.Tickets, nil
}

// LatestMessage returns the newest thing Jidoka said on a ticket.
func (s *Store) LatestMessage(ctx context.Context, ticketID string) (string, error) {
	var body string
	err := s.q().QueryRowContext(ctx, `SELECT body FROM ticket_entries WHERE ticket_id=? AND kind=? ORDER BY id DESC LIMIT 1`, ticketID, EntryMessage).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

// LatestTicketBySource returns the newest ticket from a source.
func (s *Store) LatestTicketBySource(ctx context.Context, source string) (Ticket, error) {
	return scanTicket(s.q().QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE source=? ORDER BY seq DESC, id DESC LIMIT 1`, source))
}

// ApproveGate approves a ticket waiting at a human approval gate. The ticket
// works again, resuming at nextStep from the checkpoint its last run saved.
// It returns jobs.ErrNotWaiting when the ticket is not waiting,
// ErrInvalidResumeStep when nextStep is empty, or jobs.ErrNoCheckpoint when no
// resumable checkpoint exists.
func (s *Store) ApproveGate(ctx context.Context, ticketID, by, reason, nextStep string) (Ticket, error) {
	nextStep = strings.TrimSpace(nextStep)
	if nextStep == "" {
		return Ticket{}, ErrInvalidResumeStep
	}
	event := jobs.GateApproved{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason), NextStep: nextStep}
	return s.applyLocked(ctx, ticketID, s.now(), func(tx transaction, ticket Ticket) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = s.resumableRun(ctx, tx, ticketID)
		return event, err
	})
}

// DenyGate denies a ticket waiting at a human approval gate, which cancels it.
func (s *Store) DenyGate(ctx context.Context, ticketID, by, reason string) (Ticket, error) {
	event := jobs.GateDenied{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason)}
	return s.applyLocked(ctx, ticketID, s.now(), func(transaction, Ticket) (jobs.Event, error) { return event, nil })
}

// ExpireGates cancels every waiting ticket whose gate timed out by now.
func (s *Store) ExpireGates(ctx context.Context, now time.Time) ([]Ticket, error) {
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

	var expired []Ticket
	for _, id := range ids {
		ticket, applied, err := s.applyAt(ctx, id, jobs.GateTimedOut{}, now)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return expired, err
		}
		if applied {
			expired = append(expired, ticket)
		}
	}
	return expired, nil
}

// Cancel ends a ticket. A queued run stops here. A running run is marked, and
// told to stop by its next heartbeat. The mark keeps it cancelled even if the
// ticket runs again before then, so its result never lands on the new run.
// It returns jobs.ErrEnded when the ticket has already ended.
func (s *Store) Cancel(ctx context.Context, ticketID, by string) (Ticket, error) {
	return s.applyLocked(ctx, ticketID, s.now(), func(transaction, Ticket) (jobs.Event, error) { return jobs.Cancel{By: by}, nil })
}

// applyLocked loads a ticket for update, builds the event it takes from it,
// and records what jobs.Decide makes of it.
func (s *Store) applyLocked(ctx context.Context, ticketID string, now time.Time, eventFor func(transaction, Ticket) (jobs.Event, error)) (Ticket, error) {
	var ticket Ticket
	err := s.inTx(ctx, func(tx transaction) error {
		var err error
		if ticket, err = s.loadTicketForUpdate(ctx, tx, ticketID); err != nil {
			return err
		}
		event, err := eventFor(tx, ticket)
		if err != nil {
			return err
		}
		ticket, err = s.decide(ctx, tx, ticket, event, linked{}, now)
		return err
	})
	if err != nil {
		return Ticket{}, err
	}
	return ticket, nil
}

// Apply records what jobs.Decide makes of event on a ticket. It returns the
// ticket as it now stands, and false when the ticket could not take the event
// in its state, so nothing changed.
func (s *Store) Apply(ctx context.Context, ticketID string, event jobs.Event) (Ticket, bool, error) {
	return s.applyAt(ctx, ticketID, event, s.now())
}

func (s *Store) applyAt(ctx context.Context, ticketID string, event jobs.Event, now time.Time) (Ticket, bool, error) {
	ticket, err := s.applyLocked(ctx, ticketID, now, func(transaction, Ticket) (jobs.Event, error) { return event, nil })
	var illegal *jobs.IllegalError
	if errors.As(err, &illegal) {
		current, err := s.Ticket(ctx, ticketID)
		return current, false, err
	}
	return ticket, err == nil, err
}

// DeleteTicket permanently removes a ticket and every row belonging to it or
// its runs. It returns ErrNotFound when the ticket does not exist and
// jobs.ErrStillWorking when the ticket is still working or has a queued or running
// run.
func (s *Store) DeleteTicket(ctx context.Context, ticketID string) error {
	return s.inTx(ctx, func(tx transaction) error {
		ticket, err := s.loadTicketForUpdate(ctx, tx, ticketID)
		if err != nil {
			return err
		}
		if ticket.State == jobs.Working || ticket.State == jobs.Waiting {
			return jobs.ErrStillWorking
		}
		active, err := s.runs.ActiveCount(ctx, tx.Tx, ticketID)
		if err != nil {
			return err
		}
		if active > 0 {
			return jobs.ErrStillWorking
		}
		if err = s.runs.DeleteForJob(ctx, tx.Tx, ticketID); err != nil {
			return err
		}
		for _, stmt := range []string{
			`DELETE FROM ticket_entries WHERE ticket_id=?`,
			`DELETE FROM tracker_reports WHERE ticket_id=?`,
			`DELETE FROM human_touches WHERE ticket_id=?`,
			`DELETE FROM pending_triggers WHERE parent_ticket_id=?`,
			`DELETE FROM tickets WHERE id=?`,
		} {
			if _, err = tx.ExecContext(ctx, stmt, ticketID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Rerun starts a ticket's preset again from the first step, on the same branch.
// It works on any ticket with nothing running: done, failed, cancelled, or with
// its pull request open. A cancelled run that has not stopped yet still counts
// as running. The request is logged as a comment from by, so the
// next run sees it and the lost-runner count starts again.
func (s *Store) Rerun(ctx context.Context, ticketID, by string) (Ticket, error) {
	return s.runAgain(ctx, ticketID, jobs.RunAgain{By: by, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: "Run the job again."}}})
}

// RerunFromStep resumes a failed job from fromStep using the checkpoint saved
// by its latest failed run. It returns jobs.ErrNoCheckpoint when the latest run
// has no saved checkpoint, or jobs.ErrStillWorking when a run is still active.
func (s *Store) RerunFromStep(ctx context.Context, ticketID, by, fromStep string) (Ticket, error) {
	fromStep = strings.TrimSpace(fromStep)
	if fromStep == "" {
		return Ticket{}, ErrInvalidResumeStep
	}
	return s.runAgain(ctx, ticketID, jobs.RunAgain{By: by, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: fmt.Sprintf("Retry from step %s.", fromStep)}}, FromStep: fromStep})
}

// Reply adds comments to an ended ticket and runs it again on the same
// branch. The new run's prompt is the whole log, so it sees them. It returns
// jobs.ErrStillWorking while any run of the ticket is queued or running.
func (s *Store) Reply(ctx context.Context, ticketID, by string, comments []jobs.Comment) (Ticket, error) {
	return s.runAgain(ctx, ticketID, jobs.RunAgain{By: by, Touch: jobs.TouchReply, Comments: comments})
}

func (s *Store) runAgain(ctx context.Context, ticketID string, event jobs.RunAgain) (Ticket, error) {
	ticket, err := s.applyLocked(ctx, ticketID, s.now(), func(tx transaction, ticket Ticket) (jobs.Event, error) {
		var err error
		if event.Busy, err = s.busy(ctx, tx, ticket); err != nil {
			return nil, err
		}
		if event.FromStep != "" {
			event.CheckpointRun, err = s.resumableRun(ctx, tx, ticketID)
		}
		return event, err
	})
	if err != nil && isScheduleActiveUniqueViolation(err) {
		return Ticket{}, jobs.ErrStillWorking
	}
	return ticket, err
}

// resumableRun is the ticket's latest run when it saved a checkpoint a new
// run can resume from, or empty.
func (s *Store) resumableRun(ctx context.Context, tx transaction, ticketID string) (string, error) {
	latest, _, err := s.runs.LatestCheckpointTx(ctx, tx.Tx, ticketID)
	return latest.RunID, err
}

// retell makes the ticket's tracker hear these milestones again.
func retell(ctx context.Context, q querier, ticketID string, milestones []jobs.Milestone) error {
	args := []any{ticketID}
	for _, milestone := range milestones {
		args = append(args, milestone)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(milestones)), ",")
	_, err := q.ExecContext(ctx, `DELETE FROM tracker_reports WHERE ticket_id=? AND kind IN (`+placeholders+`)`, args...)
	return err
}

// TicketsAwaitingRun lists working tickets with no queued or running agent run.
// The tickets and the runs are read in one snapshot.
func (s *Store) TicketsAwaitingRun(ctx context.Context) ([]Ticket, error) {
	tickets := []Ticket{}
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		active, err := s.runs.ActiveAgentJobs(ctx, tx.Tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE state=? ORDER BY created_at`, jobs.Working)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			ticket, err := scanTicket(rows)
			if err != nil {
				return err
			}
			if !active[ticket.ID] {
				tickets = append(tickets, ticket)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return tickets, nil
}

// TurnsSinceHuman counts agent runs since the last input entry (human input or
// automatic PR Steward requeue). Input not yet given to a run means none have
// happened since.
func (s *Store) TurnsSinceHuman(ctx context.Context, ticketID string) (int, error) {
	var consumed sql.NullString
	err := s.q().QueryRowContext(ctx, `SELECT consumed_by_run FROM ticket_entries WHERE ticket_id=? AND kind IN (?,?,?,?) ORDER BY id DESC LIMIT 1`, ticketID, EntryRequest, EntryComment, EntryReview, EntryCI).Scan(&consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil || !consumed.Valid {
		return 0, err
	}
	return s.runs.AgentRunsSince(ctx, ticketID, consumed.String)
}

// LastReport returns the text of the ticket's newest agent report.
func (s *Store) LastReport(ctx context.Context, ticketID string) (string, error) {
	var body string
	err := s.q().QueryRowContext(ctx, `SELECT body FROM ticket_entries WHERE ticket_id=? AND kind=? ORDER BY id DESC LIMIT 1`, ticketID, EntryReport).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

// QueueRun adds an agent run for a working ticket. The state is read in the same
// transaction, so a ticket that was cancelled or merged a moment ago gets no run.
// factorySnapshot is the hash of the factory and settings the run is promised,
// which the run keeps for its whole life. keep stores the snapshot it names, or
// marks it as used, in the same transaction, so a prune can never delete it
// from under the run. An empty hash queues a run with no snapshot, and keep is
// not called.
func (s *Store) QueueRun(ctx context.Context, ticketID, harness string, snapshot Snapshot) (runstore.Run, error) {
	var run runstore.Run
	err := s.inTx(ctx, func(tx transaction) error {
		ticket, err := s.loadTicketForUpdate(ctx, tx, ticketID)
		if err != nil {
			return err
		}
		if ticket.State != jobs.Working {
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
			JobID:           ticketID,
			Harness:         harness,
			ResumeFromStep:  ticket.ResumeFromStep,
			CheckpointRunID: ticket.ResumeCheckpointRun,
			FactorySnapshot: hash,
		}, s.now())
		return err
	})
	return run, err
}

// firstAccepted returns the first queued run for these harnesses whose ticket
// accept allows, or ErrNotFound.
func (s *Store) firstAccepted(ctx context.Context, harnesses []string, accept func(runstore.Run, Ticket) bool) (runstore.Run, error) {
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
			ticket, err := loadTicket(ctx, s.q(), run.JobID)
			if err != nil {
				return runstore.Run{}, err
			}
			if accept(run, ticket) {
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
// given the run and its ticket, to a runner, and marks waiting input as read by
// it. A nil accept allows every run. It returns nil when no such run is queued.
func (s *Store) ClaimRun(ctx context.Context, runner string, harnesses []string, leaseUntil time.Time, accept func(runstore.Run, Ticket) bool) (*Claim, error) {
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
			// Global lock order: tickets FOR UPDATE before updating runs.
			_, err := s.loadTicketForUpdate(ctx, tx, candidate.JobID)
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
			// The ticket moves from queued to running, so it has changed.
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
			ticket, err := loadTicket(ctx, tx, candidate.JobID)
			if err != nil {
				return err
			}
			entries, err := loadEntries(ctx, tx, candidate.JobID)
			if err != nil {
				return err
			}
			claim = &Claim{Run: run, Ticket: ticket, Entries: entries}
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
		ticketID, err := s.runs.JobOf(ctx, tx.Tx, runID)
		if err != nil {
			return err
		}
		// Global lock order: tickets FOR UPDATE -> runs FOR UPDATE.
		ticket, err := s.loadTicketForUpdate(ctx, tx, ticketID)
		if err != nil {
			return err
		}
		run, err := s.runs.LockRunning(ctx, tx.Tx, runID)
		if err != nil {
			return err
		}
		cancel = run.ShouldStop(ticket.State == jobs.Working)
		return s.runs.Renew(ctx, tx.Tx, runID, leaseUntil)
	})
	return cancel, err
}

// CompleteRun records a run's end. When the run was its working ticket's
// turn, ended says how the run went and jobs.Decide says what becomes of the
// ticket; the store fills in the run's final status and whether input arrived
// meanwhile. It returns the updated ticket and true when the ticket moved.
func (s *Store) CompleteRun(ctx context.Context, completion runstore.Completion, ended jobs.RunEnded, triggers, onMerge []PendingTrigger) (Ticket, bool, error) {
	var updated Ticket
	var transitioned bool
	err := s.inTx(ctx, func(tx transaction) error {
		ticketID, err := s.runs.JobOf(ctx, tx.Tx, completion.RunID)
		if err != nil {
			return err
		}
		// Global lock order: tickets FOR UPDATE -> runs FOR UPDATE.
		ticket, err := s.loadTicketForUpdate(ctx, tx, ticketID)
		if err != nil {
			return err
		}
		run, err := s.runs.LockRunning(ctx, tx.Tx, completion.RunID)
		if err != nil {
			return err
		}
		final, err := runs.Decide(run, runs.Ended{Reported: completion.Status, Turn: ticket.State == jobs.Working})
		if err != nil {
			return err
		}
		status, failedStep, checkpoint := final.State, completion.FailedStep, completion.Checkpoint
		if run.CancelRequested {
			// Someone cancelled this run. Its checkpoint is no use to anyone.
			checkpoint = nil
		}

		// A cancelled run never moves its ticket, which may already be running again.
		isTurn := ticket.State == jobs.Working && !run.CancelRequested
		now := s.now()
		var next jobs.Job
		var effects []jobs.Effect
		if isTurn {
			ended.Status = status
			var waiting int
			if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ticket_entries WHERE ticket_id=? AND consumed_by_run IS NULL AND kind IN (?,?,?,?)`, ticket.ID, EntryRequest, EntryComment, EntryReview, EntryCI).Scan(&waiting); err != nil {
				return err
			}
			ended.UnreadInput = waiting > 0
			if next, effects, err = jobs.Decide(ticket.Job, ended, now); err != nil {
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
		if err = s.record(ctx, tx, ticket, next, effects, linked{run: completion.RunID, step: triggers, onMerge: onMerge}, now); err != nil {
			return err
		}
		updated, err = loadTicket(ctx, tx, ticket.ID)
		transitioned = err == nil
		return err
	})
	if err != nil {
		return Ticket{}, false, err
	}
	return updated, transitioned, nil
}

// ActiveTicketFor finds the active ticket on an issue or PR number.
func (s *Store) ActiveTicketFor(ctx context.Context, repo string, number int) (Ticket, error) {
	return scanTicket(s.q().QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE repo=? AND (issue_number=? OR pr_number=?) AND state IN (?,?,?) ORDER BY created_at DESC LIMIT 1`, repo, number, number, jobs.Working, jobs.Waiting, jobs.PRReady))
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
