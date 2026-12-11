package jobs

import (
	"encoding/json"
	"fmt"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
)

// Effect is something storage does besides saving the job Decide returned,
// in the same transaction.
type Effect interface{ String() string }

// Append writes an event to the job's event log. Decide returns one first for
// every event it takes.
type Append struct {
	Actor string
	Body  eventsv1.Body
}

// Post is a message from Jidoka on the job, posted to its issue if it has one.
type Post struct{ Body string }

// Report is the agent's report, added to the job's log.
type Report struct{ Body string }

// Log adds the event's input to the job's log.
type Log struct{ Input Input }

// Note adds a person's comment to the job's log.
type Note struct {
	By      string
	Comment Comment
}

// Prompt adds what PR Steward asks the next run to fix to the job's log.
type Prompt struct{ Body string }

// StopRuns cancels the job's queued runs and asks its running run to stop.
type StopRuns struct{}

// DropCheckpoints deletes the job's saved checkpoints, except the one the
// run that just ended saved when KeepRun is set.
type DropCheckpoints struct{ KeepRun bool }

// FailRun records the run that just ended as failed at Step, without its checkpoint.
type FailRun struct{ Step string }

// StartLinked starts the linked jobs the run's trigger steps asked for, or
// with OnMerge, the ones on_merge rules start.
type StartLinked struct{ OnMerge bool }

// RecordTouch records a time a person stepped in.
type RecordTouch struct {
	Touch Touch
	By    string
}

// ForgetTouches drops the touches counted against a finished pull request.
type ForgetTouches struct{}

// Tell asks for a message to the job's issue tracker about a milestone the job reached.
// PR is the job's pull request, and Text what the milestone says: the gate's message, the
// result of a job that finished without a pull request, or the reason a job failed.
type Tell struct {
	Milestone Milestone
	PR        int
	Text      string
}

// Trace asks for spans of the job's trace to be sent (ADR 0011). With Run set it is the
// subtree of that run, which has just ended. Without, it is the job's own span, which ends at
// this move into done, failed or cancelled. Decide returns it only for a job with a trace ID.
type Trace struct{ Run string }

// DropScreenshots asks for the branch that holds the job's screenshots to be deleted from its
// forge. Decide returns it when the job is finished with them: it has ended, and no open pull
// request of its own shows them.
type DropScreenshots struct{}

// Notify asks for a webhook message: the job started waiting at a gate, needs a
// person for its pull request, or failed.
type Notify struct{ Reason NotifyReason }

// NotifyReason is why a job needs a person.
type NotifyReason string

const (
	NotifyGate   NotifyReason = "gate"
	NotifyPR     NotifyReason = "pr_ready"
	NotifyFailed NotifyReason = "failed"
)

// Milestone is one thing an issue tracker is told about a job.
type Milestone string

const (
	MilestoneStarted  Milestone = "started"
	MilestoneGate     Milestone = "gate"
	MilestonePR       Milestone = "pr"
	MilestoneFailed   Milestone = "failed"
	MilestoneMerged   Milestone = "merged"
	MilestoneClosed   Milestone = "closed"
	MilestoneFinished Milestone = "finished"
)

func (e Append) String() string {
	body, err := json.Marshal(e.Body)
	if err != nil {
		return fmt.Sprintf("append %s by %s: %v", e.Body.Type(), e.Actor, err)
	}
	return fmt.Sprintf("append %s by %s %s", e.Body.Type(), e.Actor, body)
}
func (e Post) String() string   { return fmt.Sprintf("post %q", e.Body) }
func (e Notify) String() string { return "notify " + string(e.Reason) }
func (e Trace) String() string {
	if e.Run == "" {
		return "trace the job"
	}
	return "trace run " + e.Run
}
func (DropScreenshots) String() string { return "drop screenshots" }
func (e Tell) String() string {
	if e.Text == "" {
		return "tell " + string(e.Milestone)
	}
	return fmt.Sprintf("tell %s %q", e.Milestone, e.Text)
}
func (e Report) String() string { return fmt.Sprintf("report %q", e.Body) }
func (e Log) String() string {
	return fmt.Sprintf("log %s from %s %q", e.Input.Kind, e.Input.By, e.Input.Body)
}
func (e Note) String() string    { return fmt.Sprintf("note from %s %q", e.By, e.Comment.Body) }
func (e Prompt) String() string  { return fmt.Sprintf("prompt %q", e.Body) }
func (StopRuns) String() string  { return "stop runs" }
func (e FailRun) String() string { return fmt.Sprintf("fail the run at %q", e.Step) }
func (e DropCheckpoints) String() string {
	if e.KeepRun {
		return "drop checkpoints but this run's"
	}
	return "drop checkpoints"
}
func (e StartLinked) String() string {
	if e.OnMerge {
		return "start on_merge jobs"
	}
	return "start triggered jobs"
}
func (e RecordTouch) String() string { return fmt.Sprintf("record %s by %s", e.Touch, e.By) }
func (ForgetTouches) String() string { return "forget touches" }
