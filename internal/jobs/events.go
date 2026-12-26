package jobs

import (
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runs"
)

// Each Event carries all that Decide needs to know, so Decide reads nothing else.
type Event interface{ String() string }

type RunStarted struct {
	Run string
}

type RunEnded struct {
	Run    string
	Status runs.State
	Ending
}

// Ending has no status, because a cancel can change the one that a runner reports.
type Ending struct {
	Report        *runnerv1.Report
	Reason        string
	Refused       string
	PR            *PR
	PRLink        string
	Gate          *Pause
	TimeoutLeft   *int64
	PatchSaved    bool
	PushHeld      *PushHeld
	Handover      *Handover
	Reviews       *Reviews
	StepTriggers  bool
	MergeTriggers bool
	MergeGateHead string
	Retry         RetryPolicies
	Spent         runs.Spend
	OverBudget    *runnerv1.OverBudget
	UsageLimit    *Limit
	FailedStep    string
	Checkpoint    bool
	Diagnosis     *Diagnosis
}

// With Watch, Tsune watches the pull request again, which runs the check
// again. With no Watch, it leaves the pull request for a person.
type Diagnosis struct {
	Cause   string
	Watch   string
	Message string
}

type Limit struct {
	Harness  string    `json:"harness,omitempty"`
	ResetsAt time.Time `json:"resets_at"`
}

type PR struct {
	Number int
	// Closed means closed without merging.
	Closed    bool
	Merged    bool
	OpenedAt  time.Time
	ChangedAt time.Time
}

type Pause struct {
	Step    string
	Message string
	Details string
	// Timeout is how long the gate waits. Zero waits until a person decides.
	Timeout time.Duration
}

type Handover struct {
	Watch     string
	MergeGate *MergeGate
}

type CannotRun struct{ Reason string }

// After QueueTimedOut the job fails and does not retry: a run that no runner
// could take would only wait again.
type QueueTimedOut struct {
	Run     string
	Timeout time.Duration
	Reason  string
}

type Reply struct {
	By       string
	ActsFor  ActsFor
	Comments []Comment
	Busy     bool
}

type GateApproved struct {
	By, Reason              string
	NextStep, CheckpointRun string
	// ReadRun is the run whose gate the person read, or empty when they named none.
	ReadRun string
	// A push after Head cancels the approval.
	Head string
}

type GateDenied struct{ By, Reason, ReadRun string }

// GateSentBack resumes the job from the gate's checkpoint at ToStep, a step
// before the gate. So the agent fixes the change that the person read.
type GateSentBack struct {
	By, Message           string
	Comments              []LineComment
	ToStep, CheckpointRun string
}

type GateTimedOut struct{}

type Cancel struct{ By string }

type RunAgain struct {
	By            string
	ActsFor       ActsFor
	Touch         Touch
	Comments      []Comment
	FromStep      string
	CheckpointRun string
	AllowHeldPush bool
	Budget        *Budget
	Busy          bool
}

// Key, when set, keeps a comment from being added twice.
type Comment struct {
	Body string
	Key  string
}

type Touch string

const (
	TouchReply Touch = "reply"
	TouchRerun Touch = "rerun"
)

type PRSeen struct {
	Listed        Generation
	Number        int
	State         PRState
	At            time.Time
	OpenedAt      time.Time
	Reviews       *Reviews
	PeopleCommits *int
	MergeTriggers bool
}

type ChecksSeen struct {
	Listed Generation
	// Watch is what to keep for the next look. Empty ends the wait.
	Watch         string
	Merged        bool
	Failed        bool
	At            time.Time
	Message       string
	Reviews       *Reviews
	MergeTriggers bool
	// Awaits, with the Watch the job has, says the checks passed and the
	// merge waits for that job to merge. Empty ends such a wait.
	Awaits string
}

type PRAct string

const (
	PRFix   PRAct = "fix"
	PRStop  PRAct = "stop"
	PRRetry PRAct = "retry"
)

type PRComments struct {
	Listed Generation
	Busy   bool
	CommentBatch
}

type CommentBatch struct {
	Through time.Time
	Act     PRAct
	// Only a PRFix may come from a bot.
	By       string
	Bot      bool
	ActsFor  ActsFor
	Notes    []Note
	Findings string
	Answer   string
	Retry    RetryPolicy
}

func PRCommentKey(host, id string) string { return prCommentPrefix + host + ":" + id }

const prCommentPrefix = "pr-comment:"

// The forge already merged the pull request in Merged, so the job takes it in
// any state. The job moves only when Tsune sees the merge (PRSeen).
type Merged struct {
	By     string
	User   string
	Login  string
	Number int
	Head   string
}

// MergeSent goes before a person's merge from Tsune goes to the forge. The
// job then keeps the merge (Job.SentMerge) until a Merged event.
type MergeSent struct {
	By     string
	User   string
	Login  string
	Number int
	Head   string
}

type StewardRequeue struct {
	Listed Generation
	Retry  RetryPolicy
	Prompt string
	Check  *FixingCheck
	Busy   bool
}

func (RunStarted) String() string     { return "run started" }
func (RunEnded) String() string       { return "run ended" }
func (CannotRun) String() string      { return "cannot run" }
func (QueueTimedOut) String() string  { return "queue timed out" }
func (Reply) String() string          { return "reply" }
func (GateApproved) String() string   { return "gate approved" }
func (GateDenied) String() string     { return "gate denied" }
func (GateSentBack) String() string   { return "gate sent back" }
func (GateTimedOut) String() string   { return "gate timed out" }
func (Cancel) String() string         { return "cancel" }
func (RunAgain) String() string       { return "run again" }
func (PRSeen) String() string         { return "pull request seen" }
func (ChecksSeen) String() string     { return "checks seen" }
func (PRComments) String() string     { return "pull request comments" }
func (Merged) String() string         { return "merged by a person" }
func (StewardRequeue) String() string { return "steward requeue" }
func (MergeSent) String() string      { return "merge sent" }
