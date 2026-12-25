package record

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

const (
	// DeliverTrigger carries a Trigger.
	DeliverTrigger = "trigger"
	// DeliverMessage carries an IssueMessage.
	DeliverMessage = "message"
	// DeliverWebhook carries a Notice.
	DeliverWebhook = "webhook"
	// DeliverTracker carries a TrackerMessage.
	DeliverTracker = "tracker"
	// DeliverTrace carries a TraceMessage.
	DeliverTrace = "trace"
)

// DeliverWork carries a WorkMerged.
const DeliverWork = "work"

var DeliveryKinds = []string{DeliverTrigger, DeliverMessage, DeliverWebhook, DeliverTracker, DeliverTrace}

type Delivery struct {
	ID    int64
	JobID string
	Kind  string
	// Key is the same on every write of the same effect, and is the idempotency key
	// a target that takes one is sent.
	Key           string
	Payload       json.RawMessage
	Attempts      int
	LastError     string
	CreatedAt     time.Time
	NextAttemptAt time.Time
	// DeliveredAt is also set when the message was dropped as undeliverable.
	DeliveredAt *time.Time
}

func (d Delivery) Decode(into any) error {
	if err := json.Unmarshal(d.Payload, into); err != nil {
		return fmt.Errorf("outbox %d (%s): %w", d.ID, d.Kind, err)
	}
	return nil
}

type IssueMessage struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Body   string `json:"body"`
}

// Notice never tells the job's prompt, the gate's details or the agent's output.
type Notice struct {
	Reason      jobs.NotifyReason `json:"reason"`
	JobID       string            `json:"job_id"`
	Title       string            `json:"title"`
	Repo        string            `json:"repo"`
	State       jobs.State        `json:"state"`
	CreatedBy   string            `json:"created_by"`
	GateMessage string            `json:"gate_message,omitempty"`
}

// TrackerMessage leaves out what the delivery can read live, such as the forge's link to the
// pull request.
type TrackerMessage struct {
	Source    string         `json:"source"`
	Issue     string         `json:"issue"`
	Milestone jobs.Milestone `json:"milestone"`
	Repo      string         `json:"repo,omitempty"`
	PR        int            `json:"pr,omitempty"`
	Text      string         `json:"text,omitempty"`
}

// The spans of a TraceMessage are built from facts read when the row is sent (ADR 0011). Only
// the facts that change later, the state the job moved to and when, are in the message.
type TraceMessage struct {
	TraceID string `json:"trace_id"`
	// An empty Run sends the job's own span.
	Run   string     `json:"run,omitempty"`
	State jobs.State `json:"state,omitempty"`
	At    time.Time  `json:"at,omitzero"`
}

type WorkMerged struct {
	Job string `json:"job"`
}

type Backlog struct {
	Kind        string
	Undelivered int
	OldestDue   *time.Time
}
