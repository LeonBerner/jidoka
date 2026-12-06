package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// The kinds of message the outbox holds.
const (
	// DeliverTrigger starts a linked job. Its payload is a PendingTrigger.
	DeliverTrigger = "trigger"
	// DeliverMessage is Jidoka's message on a job's issue. Its payload is an IssueMessage.
	DeliverMessage = "message"
	// DeliverWebhook tells notify.webhook that a job needs a person. Its payload is a Notice.
	DeliverWebhook = "webhook"
)

// IssueMessage is a message to comment on a job's issue.
type IssueMessage struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Body   string `json:"body"`
}

// Notice is what the webhook is told: the job's metadata and the static message of the gate it
// waits at, never its prompt, the gate's details or the agent's output.
type Notice struct {
	Reason      jobs.NotifyReason `json:"reason"`
	JobID       string            `json:"job_id"`
	Title       string            `json:"title"`
	Repo        string            `json:"repo"`
	State       jobs.State        `json:"state"`
	CreatedBy   string            `json:"created_by"`
	GateMessage string            `json:"gate_message,omitempty"`
}

// Delivery is one row of the outbox: a message Jidoka sends outside itself.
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

// Decode reads the payload into the shape of the delivery's kind.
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
// in the event's effects, unless it names its own, so the same effect always has the same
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

// notice is what the webhook hears of a job that needs a person.
func notice(job Job, next jobs.Job, reason jobs.NotifyReason) Notice {
	notice := Notice{Reason: reason, JobID: job.ID, Title: job.Title, Repo: job.Repo, State: next.State, CreatedBy: job.CreatedBy}
	if next.State == jobs.Waiting && next.Gate != nil {
		notice.GateMessage = next.Gate.Message
	}
	return notice
}

// ClaimDeliveries takes up to limit due rows of a kind, oldest first, for one worker. A row
// it takes is not due again before now+hold, so two workers never deliver one row at once. A
// worker that dies holding rows leaves them to the next claim after hold.
func (s *Store) ClaimDeliveries(ctx context.Context, kind string, now time.Time, hold time.Duration, limit int) ([]Delivery, error) {
	rows, err := s.pool.ClaimOutbox(ctx, sqlitedb.ClaimOutboxParams{
		ClaimedUntil: database.Stamp(now.Add(hold)), Kind: kind, Now: database.Stamp(now), Page: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	deliveries := toDeliveries(rows)
	slices.SortFunc(deliveries, func(a, b Delivery) int { return int(a.ID - b.ID) })
	return deliveries, nil
}

// MarkDelivered records that a row's message reached its target.
func (s *Store) MarkDelivered(ctx context.Context, id int64) error {
	return s.pool.MarkOutboxDelivered(ctx, sqlitedb.MarkOutboxDeliveredParams{DeliveredAt: some(database.Stamp(s.now())), ID: id})
}

// DropDelivery ends a row that can never be delivered, and keeps the reason.
func (s *Store) DropDelivery(ctx context.Context, id int64, reason string) error {
	return s.pool.DropOutbox(ctx, sqlitedb.DropOutboxParams{DroppedAt: some(database.Stamp(s.now())), LastError: reason, ID: id})
}

// RetryDelivery records a failed attempt and the time of the next one.
func (s *Store) RetryDelivery(ctx context.Context, id int64, failure string, next time.Time) error {
	return s.pool.RetryOutbox(ctx, sqlitedb.RetryOutboxParams{LastError: failure, NextAttemptAt: database.Stamp(next), ID: id})
}

// Deliveries lists a job's outbox rows, oldest first: what Jidoka sent for it, and what is
// waiting or failing.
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
