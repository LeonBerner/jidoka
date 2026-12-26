// Package jobs is a job's lifecycle as one state machine. Decide does no I/O.
package jobs

import (
	"errors"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runs"
)

type State string

const (
	Working State = "working"
	Waiting State = "waiting"
	PRReady State = "pr_ready"
	Done    State = "done"
	Failed  State = "failed"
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
	MergedByTsune  MergedBy = "tsune"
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
	SentBack GateDecision = "sent_back"
)

// Gate is the gate a waiting job is paused at, or, once it is resolved, how
// it was resolved.
type Gate struct {
	// Run is the run that paused at the gate, and empty once the gate is resolved.
	Run          string       `json:"run,omitempty"`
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

// Reviews leaves out the reviews of bots.
type Reviews struct {
	Count int
	First *time.Time
}

type FixingCheck struct {
	Check string `json:"check"`
	Link  string `json:"link,omitempty"`
	Watch string `json:"watch"`
}

type PushHeld struct {
	Step     string   `json:"step"`
	Findings []string `json:"findings"`
}

type Budget = runnerv1.Budget

type Job struct {
	State State `json:"state"`
	// Automation says the job came from a schedule, so it never waits for a person.
	Automation bool `json:"-"`
	// Eval says the job replays another job with a candidate factory. So it
	// reaches nothing outside Tsune, and the engine never merges it.
	Eval bool `json:"-"`
	// A job with no TraceID is never traced (ADR 0011).
	TraceID string `json:"-"`
	// ActsFor is who the job acts for: who started it, or who last ran it
	// again. The forge says what they may do, when a run starts and again
	// before Tsune pushes or merges.
	ActsFor ActsFor `json:"-"`

	PRNumber int `json:"pr_number,omitempty"`
	// PreviousPRNumber is the highest pull request number that merged or closed
	// before the job ran again. Later runs on the same branch do not attach it.
	PreviousPRNumber int        `json:"-"`
	PRState          PRState    `json:"pr_state,omitempty"`
	PRStateAt        *time.Time `json:"pr_state_at,omitempty"`
	PROpenedAt       *time.Time `json:"-"`
	MergedAt         *time.Time `json:"merged_at,omitempty"`
	PRReadThrough    *time.Time `json:"-"`
	// MergedBy is empty for a merge on the forge, and while the pull request
	// is not merged.
	MergedBy MergedBy `json:"-"`
	// MergedByUser is an ID, not a name, so it still names the person after
	// they change their login, name or email.
	MergedByUser string   `json:"-"`
	Reviews      *Reviews `json:"-"`

	Shipping          string     `json:"shipping,omitempty"`
	MergeGateDecision string     `json:"merge_gate_decision,omitempty"`
	MergeGateRisk     string     `json:"merge_gate_risk,omitempty"`
	MergeGateReason   string     `json:"merge_gate_reason,omitempty"`
	MergeGateAt       *time.Time `json:"-"`
	Agreement         Agreement  `json:"-"`
	// Retried counts the times the job ran again after each kind of failure.
	// A person's turn, or PR Steward's, counts lost runners and failed runs
	// from zero again. Only a person running the job again counts PR Steward's
	// from zero.
	Retried    Retries    `json:"-"`
	RetryAt    *time.Time `json:"-"`
	UsageLimit *Limit     `json:"-"`

	Gate                   *Gate     `json:"gate,omitempty"`
	RemainingTimeoutMillis *int64    `json:"-"`
	ResumeFromStep         string    `json:"-"`
	ResumeCheckpointRun    string    `json:"-"`
	PushHeld               *PushHeld `json:"push_held,omitempty"`
	// Spent is what the job's runs spent since it was created. A person resets
	// it when they reply, run it again or ask for a fix on its pull request.
	// Retries and PR Steward's runs add to it. The job's budget caps it.
	Spent       runs.Spend           `json:"-"`
	Budget      *Budget              `json:"-"`
	OverBudget  *runnerv1.OverBudget `json:"-"`
	FixingCheck *FixingCheck         `json:"-"`
	// PushAllowedBy is who let that push through, for the run that resumes from
	// the step that held it and each retry of that run. Empty otherwise.
	PushAllowedBy string `json:"-"`
	// PushAllowed is what that person saw: the findings of the held push.
	PushAllowed []string `json:"-"`
	// MergeGateHead, when set, makes the next run the merge gate run, which
	// starts in a fresh workspace at this head of the job's pull request.
	// It is never set together with ResumeFromStep or PushAllowedBy.
	MergeGateHead string `json:"-"`
	// Replied says a person replied during the job's turn, and no run read the
	// reply yet. A run that ends while it is set runs the job again from its
	// first step, so that the reply is read.
	Replied bool `json:"-"`
	// AwaitsMerge is the job that started this one on_pr, while this job's
	// checks passed and that job did not merge yet. Only a job in review that
	// waits to merge has it, so the wait holds no runner.
	AwaitsMerge string `json:"-"`
	// SentMerge is a merge that a person sent from Tsune, until Tsune knows
	// it landed. The forge can merge and lose its answer, so the merge still
	// counts as theirs. Only a job in review or done keeps it.
	SentMerge *SentMerge `json:"-"`
	// A job that HoldsPlace keeps its place until it stops working or waiting
	// at a gate. Its later runs never wait for a place.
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

func (j Job) resume(step, checkpointRun string) Job {
	j.ResumeFromStep, j.ResumeCheckpointRun, j.MergeGateHead = step, checkpointRun, ""
	j.PushAllowedBy, j.PushAllowed = "", nil
	return j
}

func (j Job) judge(head string) Job {
	j = j.resume("", "")
	j.MergeGateHead = head
	return j
}

func (g *Gate) readBy(readRun string) bool {
	return readRun == "" || g != nil && g.Run == readRun
}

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

// A job no longer in the same Generation changed after the caller listed it.
type SentMerge struct {
	By    string `json:"by"`
	User  string `json:"user,omitempty"`
	Login string `json:"login,omitempty"`
	// Head is the commit that the merge named. Only a merge at Head counts as
	// the merge that was sent.
	Head string `json:"head"`
}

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
	ErrEnded        = errors.New("the job has ended")
	ErrNotWorking   = errors.New("the job is not working")
	ErrNotWaiting   = errors.New("the job is not waiting at a gate")
	ErrStillWorking = errors.New("the job is still running")
	// ErrIssueTaken comes as an *IssueTakenError that names the other job.
	ErrIssueTaken   = errors.New("another job is working on the issue")
	ErrNoCheckpoint = errors.New("no saved checkpoint is available to resume from")
	//lint:ignore ST1005 A person reads the second sentence, so it ends with a full stop.
	ErrNoGateChange = fmt.Errorf("%w. Cancel the job and run it again.", ErrNoCheckpoint)
	ErrNoHeldPush   = errors.New("no push was held at that step, so there is none to allow")
	ErrStale        = errors.New("the job changed since it was listed")
	ErrNoChange     = errors.New("nothing changes")
	ErrNotItsPR     = errors.New("the pull request is not the job's")
	ErrNotInReview  = errors.New("the job is not in review")
)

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
