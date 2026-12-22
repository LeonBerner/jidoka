// Package eventsv1 is the job event log: one durable record for every change to a
// job. The jobs store writes a record in the same transaction as the change, and
// readers get it back as a Record.
//
// A record is an envelope (sequence, type, version, actor, time) around a body, one
// struct per event type. Each body says what the job columns overwrite, so the
// history of a gate, a merge gate or a pull request outlives the next change.
// Text that already lives in the job's log (reports, comments, input) stays there.
//
// The versioning rules:
//
//   - A record is never updated or deleted, except when its whole job is deleted.
//   - Adding an optional field keeps the version. Removing, renaming or changing the
//     meaning of a field bumps the version, and a reader must decode every version it
//     may meet. While ADR 0002 holds (no users), a database may start fresh instead.
//   - A type name is never reused for a different event.
//
// The package is plain Go with JSON tags, like api/runner/v1. docs/adr/0007-job-event-log.md
// says why it is not protobuf, and why a run's activity is a separate stream.
package eventsv1

import (
	"encoding/json"
	"time"
)

type Type string

const (
	JobCreated      Type = "job.created"
	RunStarted      Type = "run.started"
	RunEnded        Type = "run.ended"
	JobCannotRun    Type = "job.cannot_run"
	QueueTimedOut   Type = "queue.timed_out"
	InputAdded      Type = "input.added"
	GateApproved    Type = "gate.approved"
	GateDenied      Type = "gate.denied"
	GateSentBack    Type = "gate.sent_back"
	GateTimedOut    Type = "gate.timed_out"
	JobCancelled    Type = "job.cancelled"
	JobRunAgain     Type = "job.run_again"
	PRSeen          Type = "pr.seen"
	PRMerged        Type = "pr.merged"
	PRMergeSent     Type = "pr.merge_sent"
	ChecksSeen      Type = "checks.seen"
	StewardRequeued Type = "steward.requeued"
	PRCommented     Type = "pr.commented"
)

// Version is the body's current version, which is stored beside it.
type Body interface {
	Type() Type
	Version() int
}

// Body holds the JSON the writer stored at Version.
type Record struct {
	// Seq numbers the job's events 1, 2, 3 and so on, with no gap.
	Seq     int64
	Type    Type
	Version int
	// Actor is the person who caused the event, or "jidoka".
	Actor string
	At    time.Time
	Body  json.RawMessage
}

// From is empty for the event that creates a job.
type Move struct {
	From string `json:"from,omitempty"`
	To   string `json:"to"`
}

type Created struct {
	Move
	Source      string `json:"source"`
	Origin      string `json:"origin"`
	Repo        string `json:"repo"`
	BaseBranch  string `json:"base_branch"`
	IssueNumber int    `json:"issue_number,omitempty"`
	ParentJobID string `json:"parent_job_id,omitempty"`
	// ActsFor is who started the job, as jobs.ActsFor writes it. Who the job acts
	// for can change later, and who started it cannot.
	ActsFor string `json:"acts_for,omitempty"`
	// FactorySnapshot is the hash of the candidate factory's snapshot, which an
	// eval job keeps for every run. BaseSHA is the commit that an eval job or a
	// forked job starts from.
	FactorySnapshot string `json:"factory_snapshot,omitempty"`
	BaseSHA         string `json:"base_sha,omitempty"`
	// ReplayOf is the job an eval job replays, and Trial which of its eval's
	// replays of that job it is, from 1.
	ReplayOf string `json:"replay_of,omitempty"`
	Trial    int    `json:"trial,omitempty"`
	// ForkOf is the job that a forked job tries again another way.
	ForkOf string `json:"fork_of,omitempty"`
	// Budget is the job's budget in place of its pipeline's, such as its
	// automation's. Nil leaves the pipeline's.
	Budget *Budget `json:"budget,omitempty"`
}

// Started is a runner taking one of the job's queued runs.
type Started struct {
	Move
	Run string `json:"run"`
}

type Gate struct {
	Step      string     `json:"step,omitempty"`
	Message   string     `json:"message,omitempty"`
	TimeoutAt *time.Time `json:"timeout_at,omitempty"`
}

type MergeGate struct {
	Decision string `json:"decision,omitempty"`
	Risk     string `json:"risk,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Ended is the end of a run that was its job's turn.
type Ended struct {
	Move
	Run       string     `json:"run,omitempty"`
	Status    string     `json:"status"`
	Outcome   string     `json:"outcome,omitempty"`
	Refused   string     `json:"refused,omitempty"`
	PRNumber  int        `json:"pr_number,omitempty"`
	Gate      *Gate      `json:"gate,omitempty"`
	MergeGate *MergeGate `json:"merge_gate,omitempty"`
	// MergeGateHead is the pull request head that the job's next run, its
	// merge gate run, judges. It is empty when the next run is any other.
	MergeGateHead string    `json:"merge_gate_head,omitempty"`
	PushHeld      *PushHeld `json:"push_held,omitempty"`
	// Cause is why the failed check that a PR Steward run had to fix failed,
	// as its agent said. It is set when that cause ended the run:
	// fails_on_base, flaky or unknown. It is empty for any other end.
	Cause string `json:"cause,omitempty"`
	// Retry is the retry that the job runs next, counted from 1. The job retries
	// because the run's runner was lost or the run failed. RetryAt is the time
	// the retry may start. Both are empty when the job does not retry, and
	// RetryAt is empty when the retry starts at once.
	Retry   int        `json:"retry,omitempty"`
	RetryAt *time.Time `json:"retry_at,omitempty"`
	// SpentTokens and SpentUSD are what the run spent, which counts against
	// the job's budget. SpentUSD leaves out agents whose cost is unknown.
	SpentTokens int64   `json:"spent_tokens,omitempty"`
	SpentUSD    float64 `json:"spent_usd,omitempty"`
	// OverBudget is the cap the run went past, or that was spent before it
	// started, which failed the job.
	OverBudget *OverBudget `json:"over_budget,omitempty"`
	// UsageLimit is the usage limit the job waits out before that retry, which
	// resumes at ResumeFromStep when it is set. Nil when the retry waits for no
	// usage limit.
	UsageLimit     *UsageLimit `json:"usage_limit,omitempty"`
	ResumeFromStep string      `json:"resume_from_step,omitempty"`
}

// OverBudget is a cap that a run went past. It holds the scope (step or job),
// the unit (tokens or usd), the cap and what was spent in that unit. It also
// holds the step that went past the cap, empty when the run never started.
type OverBudget struct {
	Scope string  `json:"scope"`
	Unit  string  `json:"unit"`
	Limit float64 `json:"limit"`
	Spent float64 `json:"spent"`
	Step  string  `json:"step,omitempty"`
}

// Budget is what a job may spend over its runs, in tokens, US dollars or both.
type Budget struct {
	Tokens *int64   `json:"tokens,omitempty"`
	USD    *float64 `json:"usd,omitempty"`
}

// UsageLimit is a harness's usage limit, named as people read it, such as
// Claude Code. Harness is empty for a step that named none.
type UsageLimit struct {
	Harness  string    `json:"harness,omitempty"`
	ResetsAt time.Time `json:"resets_at"`
}

type PushHeld struct {
	Step     string   `json:"step"`
	Findings []string `json:"findings"`
}

// CannotRun is the control plane finding it cannot run a working job.
type CannotRun struct {
	Move
	Reason string `json:"reason"`
}

// Unclaimed is a queued run that no runner claimed within its queue timeout,
// which fails the job. Reason says what kept every online runner from taking it.
type Unclaimed struct {
	Move
	Run    string `json:"run"`
	Reason string `json:"reason,omitempty"`
}

// Input is new input for a job whose run is queued, running or paused at a gate,
// which the job's next run reads. Its text is in the job's log.
type Input struct {
	Move
	// Kind is what the input is: a reply.
	Kind string `json:"kind"`
}

type Approved struct {
	Move
	Step     string `json:"step,omitempty"`
	Reason   string `json:"reason,omitempty"`
	NextStep string `json:"next_step,omitempty"`
	// Head is the commit the job's branch had on the forge, which is what the
	// approval covers. It is empty when the branch was not there.
	Head string `json:"head,omitempty"`
}

type Denied struct {
	Move
	Step   string `json:"step,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// SentBack is a person sending the job from its gate back to work. The text of
// the message and of each comment is in the job's log too.
type SentBack struct {
	Move
	Step    string `json:"step,omitempty"`
	Message string `json:"message,omitempty"`
	// ToStep is the step before the gate that the job resumes at.
	ToStep string `json:"to_step,omitempty"`
	// Comments is how many lines of the change the person commented on.
	Comments int `json:"comments,omitempty"`
}

// TimedOut is a gate passing its timeout.
type TimedOut struct {
	Move
	Step      string     `json:"step,omitempty"`
	TimeoutAt *time.Time `json:"timeout_at,omitempty"`
}

type Cancelled struct{ Move }

type RunAgain struct {
	Move
	Touch    string `json:"touch"`
	FromStep string `json:"from_step,omitempty"`
	// AllowedPush says the person let the push through that was held at FromStep.
	AllowedPush bool `json:"allowed_push,omitempty"`
	// ReleasedPR is the number of the finished pull request the job lets go.
	ReleasedPR int `json:"released_pr,omitempty"`
	// Budget is the job's budget from now on, when the person raised it.
	Budget *Budget `json:"budget,omitempty"`
}

// PullRequest is the forge's word on the job's pull request.
type PullRequest struct {
	Move
	Number int    `json:"number"`
	State  string `json:"state"`
}

// Merged is a person merging the job's pull request from Jidoka, with Jidoka's
// token, at the head the merge gate judged. The actor is the person. The job
// moves when Jidoka sees the merge, in the pr.seen event that follows.
type Merged struct {
	Move
	Number int    `json:"number"`
	Head   string `json:"head"`
}

// MergeSent is a person's merge from Jidoka just before it goes to the forge.
// The actor is the person. A pr.merged event follows once Jidoka knows that the
// merge landed, even when the forge lost its answer.
type MergeSent struct {
	Move
	Number int    `json:"number"`
	Head   string `json:"head"`
}

// Checks is one look at the checks of a pull request the job waits to ship.
type Checks struct {
	Move
	// Result is merged, failed or pending.
	Result string `json:"result"`
	// Awaits is the job whose merge the pull request waits for, after its
	// checks passed. It is empty when the merge waits for no other job.
	Awaits string `json:"awaits,omitempty"`
}

// Requeued is PR Steward running the job again.
type Requeued struct {
	Move
	// Retry is the retry count after this one.
	Retry int `json:"retry"`
	// RetryAt is when the retry may start. Empty starts it at once.
	RetryAt *time.Time `json:"retry_at,omitempty"`
}

// Commented is comments on the job's pull request that asked for something. The
// actor is the person who asked, or Jidoka when a review bot did. Their text is
// in the job's log.
type Commented struct {
	Move
	// Act is fix, stop or retry.
	Act string `json:"act"`
	// Through is when the last comment read was posted.
	Through time.Time `json:"through"`
	// Comments is how many people's comments went in the job's log.
	Comments int `json:"comments,omitempty"`
	// Bot is the login of the review bot that asked, when no person did.
	Bot string `json:"bot,omitempty"`
	// Retry is the bot's retry that the job runs next, counted from 1, and
	// RetryAt when it may start. Retry is 0 when the bot's retries are used up.
	Retry   int        `json:"retry,omitempty"`
	RetryAt *time.Time `json:"retry_at,omitempty"`
}

func (Commented) Type() Type   { return PRCommented }
func (Commented) Version() int { return 1 }

func (Created) Type() Type     { return JobCreated }
func (Started) Type() Type     { return RunStarted }
func (Ended) Type() Type       { return RunEnded }
func (CannotRun) Type() Type   { return JobCannotRun }
func (Unclaimed) Type() Type   { return QueueTimedOut }
func (Input) Type() Type       { return InputAdded }
func (Approved) Type() Type    { return GateApproved }
func (Denied) Type() Type      { return GateDenied }
func (SentBack) Type() Type    { return GateSentBack }
func (TimedOut) Type() Type    { return GateTimedOut }
func (Cancelled) Type() Type   { return JobCancelled }
func (RunAgain) Type() Type    { return JobRunAgain }
func (PullRequest) Type() Type { return PRSeen }
func (Merged) Type() Type      { return PRMerged }
func (MergeSent) Type() Type   { return PRMergeSent }
func (Checks) Type() Type      { return ChecksSeen }
func (Requeued) Type() Type    { return StewardRequeued }

func (Created) Version() int     { return 1 }
func (Started) Version() int     { return 1 }
func (Ended) Version() int       { return 1 }
func (CannotRun) Version() int   { return 1 }
func (Unclaimed) Version() int   { return 1 }
func (Input) Version() int       { return 1 }
func (Approved) Version() int    { return 1 }
func (Denied) Version() int      { return 1 }
func (SentBack) Version() int    { return 1 }
func (TimedOut) Version() int    { return 1 }
func (Cancelled) Version() int   { return 1 }
func (RunAgain) Version() int    { return 1 }
func (PullRequest) Version() int { return 1 }
func (Merged) Version() int      { return 1 }
func (MergeSent) Version() int   { return 1 }
func (Checks) Version() int      { return 1 }
func (Requeued) Version() int    { return 1 }
