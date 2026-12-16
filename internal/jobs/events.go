package jobs

import (
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// Event is something that happens to a job. Each carries what Decide needs
// to know about it, so Decide reads nothing else.
type Event interface{ String() string }

// RunStarted is a runner taking one of a working job's queued runs.
type RunStarted struct {
	// Run is the run that started, for the job's event log.
	Run string
}

// RunEnded is the end of a run that was its job's turn.
type RunEnded struct {
	// Run is the run that ended, for the job's event log.
	Run string
	// Status is the run's state as runs.Decide recorded it.
	Status runs.State
	// Report is what the run reported, or nil when it reported nothing valid.
	Report *runnerv1.Report
	// Reason says why there is no report.
	Reason string
	// Refused, when set, says why the control plane would not start the run.
	Refused string
	// PR is the job branch's pull request, if it has one.
	PR *PR
	// PRLink is the pull request's address, posted the first time the job has
	// one. It is empty when the job has no issue to post it on.
	PRLink string
	// Gate is the gate a waiting run stopped at.
	Gate *Pause
	// Budget is the run timeout left for the run that resumes after the gate.
	Budget *int64
	// PatchSaved says the run saved its change as a patch it could not push.
	PatchSaved bool
	// PushHeld is set when the run failed because the push guard held its push.
	PushHeld *PushHeld
	// Handover is set when the run handed its pull request to the control
	// plane to wait for checks and merge.
	Handover *Handover
	// Reviews are the people's reviews of a pull request the run merged.
	Reviews *Reviews
	// StepTriggers and MergeTriggers say the run has linked jobs to start: from
	// trigger steps, and from on_merge rules for a pull request it merged.
	StepTriggers  bool
	MergeTriggers bool
	// MergeGateHead is the head of the pull request the run left open, when
	// the job's pipeline has a merge gate run and the run that ended was not
	// one. The job's next run is then the merge gate run, which judges it.
	MergeGateHead string
	// Retry is how the job retries after a lost runner or a failed run: as the
	// pipeline the run was queued with says.
	Retry RetryPolicies
}

// PR is a pull request as the forge last reported it.
type PR struct {
	Number int
	// Closed means closed without merging.
	Closed    bool
	Merged    bool
	OpenedAt  time.Time
	ChangedAt time.Time
}

// Pause is the gate a run stopped at, as the pipeline declares it.
type Pause struct {
	Step    string
	Message string
	Details string
	// Timeout is how long the gate waits. Zero waits until a person decides.
	Timeout time.Duration
}

// Handover is a pull request handed to the control plane to ship.
type Handover struct {
	// Watch is what the control plane keeps while it waits for checks.
	Watch     string
	MergeGate *MergeGate
}

// CannotRun is the control plane finding it cannot run a working job at all.
type CannotRun struct{ Reason string }

// QueueTimedOut is the queue timeout of a working job's queued run passing
// before any runner claimed it. The job fails, and does not retry: a run that no
// runner could take would only wait again.
type QueueTimedOut struct {
	// Run is the run that waited, for the job's event log.
	Run string
	// Timeout is how long the run waited.
	Timeout time.Duration
	// Reason says what kept every online runner from taking the run, such as a
	// label none has.
	Reason string
}

// Reply is a person replying to a job, with comments for its log. A job with no
// run going runs again at once. A job whose run is queued, running or paused at
// a gate keeps the reply for the run that reads it, and that run goes on.
type Reply struct {
	By string
	// ActsFor is who By is. The job acts for them when the reply runs it again.
	ActsFor  ActsFor
	Comments []Comment
	// Busy says a run of the job, or another job of its automation, is going.
	Busy bool
}

// GateApproved is a person approving the gate a job waits at. The next run
// resumes at NextStep from the checkpoint CheckpointRun saved.
type GateApproved struct {
	By, Reason              string
	NextStep, CheckpointRun string
	// Head is the commit the job's branch has on the forge, or empty when the
	// branch is not there. A push after it cancels the approval.
	Head string
}

// GateDenied is a person denying the gate a job waits at.
type GateDenied struct{ By, Reason string }

// GateTimedOut is the clock passing a waiting gate's timeout.
type GateTimedOut struct{}

// Cancel is a person cancelling the job.
type Cancel struct{ By string }

// RunAgain is a person running the job again, with comments for its log.
// With FromStep set, the run resumes there from the checkpoint CheckpointRun saved.
type RunAgain struct {
	By string
	// ActsFor is who By is, whom the job acts for from now on. Empty leaves who
	// it acts for as it is.
	ActsFor  ActsFor
	Touch    Touch
	Comments []Comment
	FromStep string
	// CheckpointRun is the run whose checkpoint a resumed run starts from.
	CheckpointRun string
	// AllowHeldPush lets the push through that the guard held at FromStep.
	AllowHeldPush bool
	// Busy says a run of the job, or another job of its automation, is going.
	Busy bool
}

// Comment is one comment for a job's log. Key, when set, keeps it from being
// added twice.
type Comment struct {
	Body string
	Key  string
}

// Touch is the kind of time a person had to step in.
type Touch string

const (
	TouchReply Touch = "reply"
	TouchRerun Touch = "rerun"
)

// PRSeen is the forge's word on the pull request of a job listed in Listed.
type PRSeen struct {
	Listed Generation
	Number int
	State  PRState
	// At is when the pull request merged or closed, or now while it is open.
	At time.Time
	// OpenedAt is when it opened. Zero means the forge did not say.
	OpenedAt time.Time
	Reviews  *Reviews
	// MergeTriggers says on_merge rules start linked jobs when it merged.
	MergeTriggers bool
}

// ChecksSeen is one look at the checks of a pull request whose job waits to
// ship it, listed in Listed.
type ChecksSeen struct {
	Listed Generation
	// Watch is what to keep for the next look. Empty ends the wait.
	Watch string
	// Merged ends the job done, with its pull request merged at At.
	Merged bool
	// Failed ends the job failed, because a check failed.
	Failed  bool
	At      time.Time
	Message string
	Reviews *Reviews
	// MergeTriggers says on_merge rules start linked jobs when it merged.
	MergeTriggers bool
}

// PRAct is what comments on a pull request ask of its job.
type PRAct string

const (
	// PRFix runs the job again to make the changes the comments ask for.
	PRFix PRAct = "fix"
	// PRStop cancels the job.
	PRStop PRAct = "stop"
	// PRRetry runs the job again.
	PRRetry PRAct = "retry"
)

// PRComments is comments on the pull request of a job listed in Listed, posted
// up to Through, that ask for Act.
type PRComments struct {
	Listed  Generation
	Through time.Time
	Act     PRAct
	// By is the person who asked, or the review bot when Bot is set. Only a
	// PRFix may come from a bot.
	By  string
	Bot bool
	// ActsFor is who By is, whom the job acts for from now on when they run it
	// again. A bot leaves who it acts for.
	ActsFor ActsFor
	// Notes are people's comments and Findings what review bots wrote, for the
	// job's log.
	Notes    []Note
	Findings string
	// Answer is posted on the pull request when the job does what was asked.
	Answer string
	// Retry is how often, and after how long, a bot may run the job again.
	Retry RetryPolicy
	// Busy says a run of the job, or another job of its automation, is going.
	Busy bool
}

// PRCommentKey is the Comment.Key of a comment on a pull request, by its ID on
// the forge at host.
func PRCommentKey(host, id string) string { return prCommentPrefix + host + ":" + id }

// IsPRComment reports whether key is a PRCommentKey.
func IsPRComment(key string) bool { return strings.HasPrefix(key, prCommentPrefix) }

const prCommentPrefix = "pr-comment:"

// Merged is a person merging the job's pull request, Number, from Jidoka, at
// Head, the commit the merge gate judged. The forge has merged it already, so
// a job that has that pull request takes it whatever it is doing, and moves
// only when Jidoka sees the merge (PRSeen), as after a merge on the forge.
type Merged struct {
	By string
	// User is the ID of the team member By acts for, or empty for a token that
	// acts for no one.
	User   string
	Number int
	Head   string
}

// StewardRequeue is PR Steward running a shipping job again to fix a failed
// check or a merge conflict, with Prompt saying what to fix.
type StewardRequeue struct {
	Listed Generation
	// Retry is how often, and after how long, PR Steward runs the job again.
	Retry  RetryPolicy
	Prompt string
	// Busy says a run of the job, or another job of its automation, is going.
	Busy bool
}

func (RunStarted) String() string     { return "run started" }
func (RunEnded) String() string       { return "run ended" }
func (CannotRun) String() string      { return "cannot run" }
func (QueueTimedOut) String() string  { return "queue timed out" }
func (Reply) String() string          { return "reply" }
func (GateApproved) String() string   { return "gate approved" }
func (GateDenied) String() string     { return "gate denied" }
func (GateTimedOut) String() string   { return "gate timed out" }
func (Cancel) String() string         { return "cancel" }
func (RunAgain) String() string       { return "run again" }
func (PRSeen) String() string         { return "pull request seen" }
func (ChecksSeen) String() string     { return "checks seen" }
func (PRComments) String() string     { return "pull request comments" }
func (Merged) String() string         { return "merged by a person" }
func (StewardRequeue) String() string { return "steward requeue" }
