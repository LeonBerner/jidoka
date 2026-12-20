// Package jobs is a job's lifecycle as one state machine. Decide takes a job
// and an event and returns the job it becomes and what else must happen. It
// does no I/O: storage loads the job, asks Decide, and records the answer.
package jobs

import (
	"errors"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

type State string

const (
	// Working has a run queued or running, or about to be queued.
	Working State = "working"
	// Waiting is paused at a gate with a saved checkpoint. No runner is held.
	Waiting State = "waiting"
	// PRReady has an open pull request and no run.
	PRReady State = "pr_ready"
	// Done finished with no open pull request.
	Done State = "done"
	// Failed stopped and needs a person.
	Failed State = "failed"
	// Cancelled was cancelled, denied at a gate, or its gate timed out.
	Cancelled State = "cancelled"
)

var States = []State{Working, Waiting, PRReady, Done, Failed, Cancelled}

// Active reports whether the job can still change without a person running it again.
func (s State) Active() bool { return s == Working || s == Waiting || s == PRReady }

// InTurn reports whether the job's run is queued, running or paused at a gate,
// so it cannot run again yet. A job's turn lasts until it leaves these states.
func (s State) InTurn() bool { return s == Working || s == Waiting }

type MergedBy string

const (
	MergedByJidoka MergedBy = "jidoka"
	MergedByPerson MergedBy = "person"
)

type PRState string

const (
	PROpen   PRState = "open"
	PRMerged PRState = "merged"
	PRClosed PRState = "closed"
)

type GateDecision string

const (
	Approved GateDecision = "approved"
	Denied   GateDecision = "denied"
	TimedOut GateDecision = "timed_out"
)

// Gate is the gate a waiting job is paused at, or, once it is resolved, how
// it was resolved.
type Gate struct {
	Step         string       `json:"step,omitempty"`
	Message      string       `json:"message,omitempty"`
	Details      string       `json:"details,omitempty"`
	WaitingSince *time.Time   `json:"waiting_since,omitempty"`
	TimeoutAt    *time.Time   `json:"timeout_at,omitempty"`
	DecidedBy    string       `json:"decided_by,omitempty"`
	DecidedAt    *time.Time   `json:"decided_at,omitempty"`
	Decision     GateDecision `json:"decision,omitempty"`
	Reason       string       `json:"reason,omitempty"`
	// Head is the commit the job's branch had on the forge when the gate was
	// approved, which is what the approval covers. It is empty when the branch
	// was not there.
	Head string `json:"head,omitempty"`
}

func (g Gate) orNil() *Gate {
	if g == (Gate{}) {
		return nil
	}
	return &g
}

type MergeGate struct {
	Decision string
	Risk     string
	Reason   string
}

// Reviews are the reviews people left on a pull request, without bots'
// reviews.
type Reviews struct {
	Count int
	First *time.Time
}

// FixingCheck is a failed check of a job's pull request that a PR Steward
// run was sent to fix.
type FixingCheck struct {
	Check string `json:"check"`
	Link  string `json:"link,omitempty"`
	// Watch is what the job kept about its pull request when the check
	// failed, which a check run again goes back to.
	Watch string `json:"watch"`
}

// PushHeld is a push that the push guard held, so nothing reached the forge.
type PushHeld struct {
	Step string `json:"step"`
	// Findings are what the guard found, such as "changes protected path go.mod".
	Findings []string `json:"findings"`
}

// Budget is what a job may spend, in tokens, US dollars or both, as the
// runner protocol carries it.
type Budget = runnerv1.Budget

// Job is everything Decide reads and changes: a job's lifecycle, apart from
// what it is (its repository, pipeline and log).
type Job struct {
	State State `json:"state"`
	// Automation says the job came from a schedule, so it never waits for a person.
	Automation bool `json:"-"`
	// Eval says the job replays another job with a candidate factory. So it
	// reaches nothing outside Jidoka: it starts no linked job, notifies nobody
	// and tells no tracker. It has no issue to post on, and the engine never
	// merges it.
	Eval bool `json:"-"`
	// TraceID is the 32 hex digits of the job's trace, set when the job was created while
	// tracing was on. A job with none is never traced (ADR 0011).
	TraceID string `json:"-"`
	// ActsFor is who the job acts for: who started it, or who last ran it
	// again. The forge says what they may do, when a run starts and again
	// before Jidoka pushes or merges.
	ActsFor ActsFor `json:"-"`

	PRNumber int `json:"pr_number,omitempty"`
	// PreviousPRNumber is the highest pull request number that merged or closed
	// before the job ran again. Later runs on the same branch do not attach it.
	PreviousPRNumber int `json:"-"`
	// PRState is what Jidoka last read of the pull request, and PRStateAt
	// when. Both are empty until the job has a pull request.
	PRState    PRState    `json:"pr_state,omitempty"`
	PRStateAt  *time.Time `json:"pr_state_at,omitempty"`
	PROpenedAt *time.Time `json:"-"`
	MergedAt   *time.Time `json:"merged_at,omitempty"`
	// PRReadThrough is when the last comment on a pull request that the job
	// acted on was posted. Nil means it acted on none.
	PRReadThrough *time.Time `json:"-"`
	// MergedBy is who merged the pull request. It is MergedByJidoka for
	// Jidoka's own merge after the merge gate and the checks passed. It is
	// MergedByPerson for a person who merged from the web app. It is empty for
	// any other merge, such as one on the forge, and while the pull request is
	// not merged.
	MergedBy MergedBy `json:"-"`
	// MergedByUser is the ID of the team member who merged the pull request
	// from the web app. That is the one signed in, or the owner of the token
	// used. It is empty unless MergedBy is MergedByPerson, and for a token that
	// acts for no one. An ID, not a name, so it still names them after they
	// change their login, name or email.
	MergedByUser string   `json:"-"`
	Reviews      *Reviews `json:"-"`

	// Shipping is what the control plane keeps while it waits for the pull
	// request's checks, to merge it or report a failed one. Empty when nothing waits.
	Shipping string `json:"shipping,omitempty"`
	// These three are empty when no merge gate ran.
	MergeGateDecision string `json:"merge_gate_decision,omitempty"`
	MergeGateRisk     string `json:"merge_gate_risk,omitempty"`
	MergeGateReason   string `json:"merge_gate_reason,omitempty"`
	// MergeGateAt is when the merge gate's verdict was recorded, while it waits
	// for what a person does with the pull request. Nil when none waits.
	MergeGateAt *time.Time `json:"-"`
	// Agreement counts the verdicts that were answered, over all the job's turns.
	Agreement Agreement `json:"-"`
	// Retried counts the times the job ran again after each kind of failure.
	// A person's turn, or PR Steward's, counts lost runners and failed runs
	// from zero again. Only a person running the job again counts PR Steward's
	// from zero.
	Retried Retries `json:"-"`
	// RetryAt is when the next run of a job that waits to retry may start. Nil
	// starts it at once.
	RetryAt *time.Time `json:"-"`
	// UsageLimit is the usage limit the job waits out until RetryAt. Nil when
	// it waits for nothing, or for a backoff.
	UsageLimit *Limit `json:"-"`

	// Gate is the gate the job waits at, or how its last gate was resolved.
	Gate *Gate `json:"gate,omitempty"`
	// RemainingTimeoutMillis is the run timeout left across a gate pause.
	// Nil means the whole timeout applies.
	RemainingTimeoutMillis *int64 `json:"-"`
	// ResumeFromStep and ResumeCheckpointRun say where the next run starts:
	// at that step, from the checkpoint that run saved. Empty starts afresh.
	ResumeFromStep      string `json:"-"`
	ResumeCheckpointRun string `json:"-"`
	// PushHeld is what held the push of the job's last run, while the job is
	// failed by it. Nil otherwise.
	PushHeld *PushHeld `json:"push_held,omitempty"`
	// Spent is what the job's runs spent since it was created. A person resets
	// it when they reply, run it again or ask for a fix on its pull request.
	// Retries and PR Steward's runs add to it. The job's budget caps it.
	Spent runnerv1.Spend `json:"-"`
	// Budget is the job's budget in place of its pipeline's, which a person
	// set when they ran it again. Nil leaves the pipeline's.
	Budget *Budget `json:"-"`
	// OverBudget is the cap the job's last run went past, while the job is
	// failed by it. Nil otherwise.
	OverBudget *runnerv1.OverBudget `json:"-"`
	// FixingCheck is the failed check PR Steward sent the job's current turn
	// to fix, while that turn lasts. Nil otherwise.
	FixingCheck *FixingCheck `json:"-"`
	// PushAllowedBy is who let that push through, for the run that resumes from
	// the step that held it and each retry of that run. Empty otherwise.
	PushAllowedBy string `json:"-"`
	// MergeGateHead, when set, makes the next run the merge gate run, which
	// starts in a fresh workspace at this head of the job's pull request.
	// It is never set together with the two fields above.
	MergeGateHead string `json:"-"`
	// Replied says a person replied while the job's run was queued, running or
	// paused at a gate, and no run read the reply yet. Every run but the merge
	// gate run reads the job's whole log when a runner takes it. A run can end
	// while it is set, and would end the job, send it to review or leave it to
	// the merge gate run. Then it runs the job again from its first step
	// instead, and that run reads the reply.
	Replied bool `json:"-"`
	// HoldsPlace says the job holds one of its project's places, which a
	// project's cap counts. It holds one from when a runner claims its run until
	// it stops working or waiting at a gate. Its later runs (a retry, a resume
	// after a gate, its merge gate run) never wait for a place.
	HoldsPlace bool `json:"-"`

	UpdatedAt time.Time `json:"updated_at"`
}

func (j Job) mergeGate(gate *MergeGate) Job {
	if gate == nil {
		gate = &MergeGate{}
	}
	j.MergeGateDecision, j.MergeGateRisk, j.MergeGateReason = gate.Decision, gate.Risk, gate.Reason
	return j
}

// resume makes the next run start at step from the checkpoint checkpointRun
// saved, or afresh when both are empty. No push of that run is allowed yet.
func (j Job) resume(step, checkpointRun string) Job {
	j.ResumeFromStep, j.ResumeCheckpointRun, j.MergeGateHead, j.PushAllowedBy = step, checkpointRun, "", ""
	return j
}

func (j Job) judge(head string) Job {
	j = j.resume("", "")
	j.MergeGateHead = head
	return j
}

// leaveGate clears the gate the job waited at and keeps how its last gate was resolved.
func (j Job) leaveGate() Job {
	if j.Gate == nil {
		return j
	}
	j.Gate = Gate{DecidedBy: j.Gate.DecidedBy, DecidedAt: j.Gate.DecidedAt, Decision: j.Gate.Decision, Reason: j.Gate.Reason, Head: j.Gate.Head}.orNil()
	return j
}

func (j Job) decideGate(by string, at time.Time, decision GateDecision, reason string) Job {
	j = j.leaveGate()
	j.Gate = &Gate{DecidedBy: by, DecidedAt: &at, Decision: decision, Reason: reason}
	return j
}

// ApprovedHead is the commit the branch must still have for the run about to
// start. It returns true when a person's approval of a gate starts that run. A
// retry of that run is not asked again, because the run before it perhaps
// pushed by itself.
func (j Job) ApprovedHead() (string, bool) {
	if j.ResumeFromStep == "" || j.Gate == nil || j.Gate.Decision != Approved || j.Retried[RunnerLost]+j.Retried[RunFailed]+j.Retried[UsageLimit] > 0 {
		return "", false
	}
	return j.Gate.Head, true
}

// Generation is a job as a caller listed it, before it looked at the job's
// pull request. A job no longer in the same generation changed meanwhile.
type Generation struct {
	State     State
	PRStateAt *time.Time
}

func (j Job) Generation() Generation { return Generation{State: j.State, PRStateAt: j.PRStateAt} }

func (j Job) in(g Generation) bool {
	same := j.PRStateAt == nil && g.PRStateAt == nil ||
		j.PRStateAt != nil && g.PRStateAt != nil && j.PRStateAt.Equal(*g.PRStateAt)
	return same && j.State == g.State
}

var (
	// ErrEnded means the job ended, so only running it again changes it.
	ErrEnded      = errors.New("the job has ended")
	ErrNotWorking = errors.New("the job is not working")
	ErrNotWaiting = errors.New("the job is not waiting at a gate")
	// ErrStillWorking means the job, or another job of its automation, has a
	// run going or about to, so it cannot run again yet.
	ErrStillWorking = errors.New("the job is still running")
	// ErrIssueTaken means another job holds the job's issue, so the job
	// cannot run again until that one ends. The error is an *IssueTakenError
	// that names the other job.
	ErrIssueTaken   = errors.New("another job is working on the issue")
	ErrNoCheckpoint = errors.New("no saved checkpoint is available to resume from")
	ErrNoHeldPush   = errors.New("no push was held at that step, so there is none to allow")
	ErrStale        = errors.New("the job changed since it was listed")
	ErrNoChange     = errors.New("nothing changes")
	ErrNotItsPR     = errors.New("the pull request is not the job's")
)

// Reason is one of the errors above.
type IllegalError struct {
	From   State
	Event  Event
	Reason error
}

func (e *IllegalError) Error() string {
	return fmt.Sprintf("a %s job cannot take %q: %v", e.From, e.Event, e.Reason)
}

func (e *IllegalError) Unwrap() error { return e.Reason }

type IssueTakenError struct {
	JobID       string
	Repo        string
	IssueNumber int
}

func (e *IssueTakenError) Error() string {
	return fmt.Sprintf("job %s is already working on %s#%d; reply there, or cancel it first", e.JobID, e.Repo, e.IssueNumber)
}

func (e *IssueTakenError) Is(target error) bool { return target == ErrIssueTaken }
