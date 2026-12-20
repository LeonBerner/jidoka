package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

const (
	// DeliverTrigger starts a linked job. Its payload is a Trigger.
	DeliverTrigger = "trigger"
	// DeliverMessage is Jidoka's comment on a job's issue or pull request. Its payload is an
	// IssueMessage.
	DeliverMessage = "message"
	// DeliverWebhook tells notify.webhook that a job needs a person. Its payload is a Notice.
	DeliverWebhook = "webhook"
	// DeliverTracker tells a job's issue tracker a milestone. Its payload is a TrackerMessage.
	DeliverTracker = "tracker"
	// DeliverTrace sends spans of a traced job to the OTLP collector. Its payload is a TraceMessage.
	DeliverTrace = "trace"
)

// DeliveryKinds is every kind of outbox row.
var DeliveryKinds = []string{DeliverTrigger, DeliverMessage, DeliverWebhook, DeliverTracker, DeliverTrace}

// TraceMessage says which spans of a job's trace to send (ADR 0011). The facts the spans are
// built from are read when the row is sent. The exception is the facts that change later: the
// state the job moved to, and when.
type TraceMessage struct {
	TraceID string `json:"trace_id"`
	// Run is the run whose subtree to send. Empty sends the job's own span.
	Run string `json:"run,omitempty"`
	// State and At are where the job moved to, and when, for the job span. They are empty for a run.
	State jobs.State `json:"state,omitempty"`
	At    time.Time  `json:"at,omitzero"`
}

// orderedKinds are sent in order: a row waits while an earlier row of its job and kind is not
// delivered. A tracker hears of a job's milestones in the order they happened. So a late
// start never moves a job that merged back to In Progress.
var orderedKinds = []string{DeliverTracker}

// IssueMessage is a comment on a job's issue, or on its pull request, which a forge numbers
// as an issue.
type IssueMessage struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Body   string `json:"body"`
}

// TrackerMessage is what a job's issue tracker is told. It holds what the call needs when the
// event is written. What the delivery can read live, such as the forge's link to the pull
// request, is not in it.
type TrackerMessage struct {
	// Source and Issue find the tracker and the issue: the job's source, and the issue's ID
	// in that tracker.
	Source    string         `json:"source"`
	Issue     string         `json:"issue"`
	Milestone jobs.Milestone `json:"milestone"`
	Repo      string         `json:"repo,omitempty"`
	PR        int            `json:"pr,omitempty"`
	// Text is the gate's message, or the result or reason that comes with the milestone.
	Text string `json:"text,omitempty"`
}

// Notice is what the webhook is told: the job's metadata and the static message of the gate it
// waits at. It never tells the job's prompt, the gate's details or the agent's output.
type Notice struct {
	Reason      jobs.NotifyReason `json:"reason"`
	JobID       string            `json:"job_id"`
	Title       string            `json:"title"`
	Repo        string            `json:"repo"`
	State       jobs.State        `json:"state"`
	CreatedBy   string            `json:"created_by"`
	GateMessage string            `json:"gate_message,omitempty"`
}

type Delivery struct {
	ID    int64
	JobID string
	Kind  string
	// Key is the same on every write of the same effect, and is the idempotency key
	// a target that takes one is sent.
	Key     string
	Payload json.RawMessage
	// Attempts counts the failures so far, and LastError is the newest.
	Attempts      int
	LastError     string
	CreatedAt     time.Time
	NextAttemptAt time.Time
	// DeliveredAt is when the message was delivered, or dropped as undeliverable.
	DeliveredAt *time.Time
}

func (d Delivery) Decode(into any) error {
	if err := json.Unmarshal(d.Payload, into); err != nil {
		return fmt.Errorf("outbox %d (%s): %w", d.ID, d.Kind, err)
	}
	return nil
}

// outbound is a message a job's effects owe, before the event that causes it is numbered.
// key is its idempotency key, or empty when the effect's own place in the log gives it one.
type outbound struct {
	effect  int
	kind    string
	key     string
	payload any
}

// writeOutbox adds the rows a job's effects owe, in the transaction that appended the
// event. A row's key comes from its job, the event's seq, its kind and the effect's place
// in the event's effects, unless it names its own. So the same effect always has the same
// key. The outbox is not a projection, so it needs no snapshot of the event.
func writeOutbox(ctx context.Context, tx transaction, jobID string, rows []outbound, now time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	seq, err := tx.LastJobEventSeq(ctx, jobID)
	if err != nil {
		return err
	}
	stamped := database.Stamp(now)
	for _, row := range rows {
		payload, err := json.Marshal(row.payload)
		if err != nil {
			return fmt.Errorf("encode %s message: %w", row.kind, err)
		}
		key := row.key
		if key == "" {
			key = fmt.Sprintf("%s:%d:%s:%d", jobID, seq, row.kind, row.effect)
		}
		if err := tx.InsertOutbox(ctx, sqlitedb.InsertOutboxParams{
			JobID: jobID, Kind: row.kind, Key: key, Payload: string(payload), CreatedAt: stamped,
		}); err != nil {
			return err
		}
	}
	return nil
}

func notice(job Job, next jobs.Job, reason jobs.NotifyReason) Notice {
	notice := Notice{Reason: reason, JobID: job.ID, Title: job.Title, Repo: job.Repo, State: next.State, CreatedBy: job.CreatedBy}
	if next.State == jobs.Waiting && next.Gate != nil {
		notice.GateMessage = next.Gate.Message
	}
	return notice
}

// trackerMessage is the row a milestone owes the issue tracker of a job that came from one,
// or nil for a job that did not. A tracker's job has the tracker's name for its source and
// origin, and the request key "<source>:<issue>" that the poller gave it.
func trackerMessage(ctx context.Context, q queries, job Job, milestone jobs.Milestone, pr int, text string) (*TrackerMessage, error) {
	if !fromTracker(job.Origin) || job.Origin != job.Source {
		return nil, nil
	}
	key, err := q.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: job.ID, Kind: EntryRequest})
	if err != nil {
		return nil, fmt.Errorf("find the issue of job %s: %w", job.ID, err)
	}
	issue, ok := strings.CutPrefix(key.String, job.Source+":")
	if !ok || issue == "" {
		return nil, nil
	}
	return &TrackerMessage{Source: job.Source, Issue: issue, Milestone: milestone, Repo: job.Repo, PR: pr, Text: text}, nil
}

// ClaimDeliveries takes up to limit due rows of a kind, oldest first, for one worker. A row
// it takes is not due again before now+hold, the claim's deadline, which each row carries as
// its NextAttemptAt. A worker that dies holding rows leaves them to the next claim after hold.
func (s *Store) ClaimDeliveries(ctx context.Context, kind string, now time.Time, hold time.Duration, limit int) ([]Delivery, error) {
	var inOrder int64
	if slices.Contains(orderedKinds, kind) {
		inOrder = 1
	}
	rows, err := s.pool.ClaimOutbox(ctx, sqlitedb.ClaimOutboxParams{
		ClaimedUntil: database.Stamp(now.Add(hold)), Kind: kind, Now: database.Stamp(now), Page: int64(limit),
		InOrder: inOrder,
	})
	if err != nil {
		return nil, err
	}
	deliveries := toDeliveries(rows)
	slices.SortFunc(deliveries, func(a, b Delivery) int { return int(a.ID - b.ID) })
	return deliveries, nil
}

func (s *Store) MarkDelivered(ctx context.Context, row Delivery) error {
	return s.settled(row, s.pool.MarkOutboxDelivered(ctx, sqlitedb.MarkOutboxDeliveredParams{DeliveredAt: some(database.Stamp(s.now())), ID: row.ID}))
}

// DropDelivery ends a row that can never be delivered, and keeps the reason. Like
// RetryDelivery, it writes nothing once another worker claimed the row.
func (s *Store) DropDelivery(ctx context.Context, row Delivery, reason string) error {
	return s.settled(row, s.pool.DropOutbox(ctx, sqlitedb.DropOutboxParams{
		DroppedAt: some(database.Stamp(s.now())), LastError: reason, ID: row.ID, ClaimedUntil: database.Stamp(row.NextAttemptAt),
	}))
}

// RetryDelivery records a failed attempt and the time of the next one. It writes nothing once
// another worker claimed the row, so a worker whose claim ran out cannot cut the next claim short.
func (s *Store) RetryDelivery(ctx context.Context, row Delivery, failure string, next time.Time) error {
	return s.settled(row, s.pool.RetryOutbox(ctx, sqlitedb.RetryOutboxParams{
		LastError: failure, NextAttemptAt: database.Stamp(next), ID: row.ID, ClaimedUntil: database.Stamp(row.NextAttemptAt),
	}))
}

// settled reports a row's new delivery state to OnChange as a change to its job. Then a
// page that shows the job's deliveries reads them again. err is the write's own result.
func (s *Store) settled(row Delivery, err error) error {
	if err == nil && s.onChange != nil {
		s.onChange(row.JobID, "")
	}
	return err
}

func (s *Store) Deliveries(ctx context.Context, jobID string) ([]Delivery, error) {
	rows, err := s.pool.ListJobOutbox(ctx, jobID)
	if err != nil {
		return nil, err
	}
	return toDeliveries(rows), nil
}

func toDeliveries(rows []sqlitedb.Outbox) []Delivery {
	deliveries := make([]Delivery, len(rows))
	for i, row := range rows {
		deliveries[i] = Delivery{
			ID: row.ID, JobID: row.JobID, Kind: row.Kind, Key: row.Key, Payload: json.RawMessage(row.Payload),
			Attempts: int(row.Attempts), LastError: row.LastError,
			CreatedAt: *database.ParseTime(some(row.CreatedAt)), NextAttemptAt: *database.ParseTime(some(row.NextAttemptAt)),
			DeliveredAt: database.ParseTime(row.DeliveredAt),
		}
	}
	return deliveries
}

// Backlog is the outbox rows of a kind not yet delivered.
type Backlog struct {
	Kind        string
	Undelivered int
	// OldestDue is when the row of the kind that waited longest for a worker became due. That
	// is its next attempt, or its creation if it had none. It is nil when no row is due.
	OldestDue *time.Time
}

// OutboxBacklog reads the backlog of each kind that has an undelivered row, by kind. A row a
// worker holds is not due until its claim runs out, and one that failed not until its retry.
func (s *Store) OutboxBacklog(ctx context.Context, now time.Time) ([]Backlog, error) {
	rows, err := s.pool.GetOutboxBacklog(ctx, database.Stamp(now))
	if err != nil {
		return nil, err
	}
	backlog := make([]Backlog, len(rows))
	for i, row := range rows {
		backlog[i] = Backlog{Kind: row.Kind, Undelivered: int(row.Undelivered)}
		if row.OldestDue != "" {
			backlog[i].OldestDue = database.ParseTime(some(row.OldestDue))
		}
	}
	return backlog, nil
}
