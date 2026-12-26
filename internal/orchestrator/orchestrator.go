// Package orchestrator is the port that starts jobs, signals them and cancels them.
package orchestrator

import (
	"context"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

// Orchestrator is the only way that modules outside the adapter start, signal
// and cancel a job. They never go through the jobs store.
type Orchestrator interface {
	// Start creates the job and starts it, once per source key. It returns false
	// and the existing job when the key already has one.
	// Like Signal, it refuses with an *access.Refusal when the forge does not let
	// whoever the job acts for write to its repository.
	Start(ctx context.Context, job record.NewJob) (record.Job, bool, error)
	Signal(ctx context.Context, jobID string, signal Signal) (record.Job, error)
	// Cancel refuses nobody, so the caller checks that by may read the repository.
	Cancel(ctx context.Context, jobID, by string) (record.Job, error)
}

type Signal interface{ signal() }

type ApproveGate struct {
	By, Reason string
	// ReadRun is the run whose gate the person read, or empty when they named none.
	ReadRun string
	// ActsFor is who By is, whom the forge must let write to the repository.
	ActsFor jobs.ActsFor
}

type DenyGate struct {
	By, Reason, ReadRun string
	ActsFor             jobs.ActsFor
}

// SendBackGate resumes a job at the step that its gate names, with the change
// that the gate showed. CheckpointRun is the run whose change the comments are
// about, or empty when there are none.
type SendBackGate struct {
	By, Message, CheckpointRun string
	Comments                   []jobs.LineComment
	ActsFor                    jobs.ActsFor
}

// Rerun runs a job again on its branch: from the first step, or from FromStep
// with the checkpoint its last failed run saved. AllowHeldPush lets the push
// through that the push guard held at FromStep. Budget, when set, is the
// job's budget from then on, in place of its pipeline's.
type Rerun struct {
	By, FromStep  string
	ActsFor       jobs.ActsFor
	AllowHeldPush bool
	Budget        *jobs.Budget
}

// Reply adds a person's comments to a job for its next run, which sees them. A
// job with no active run runs again at once. An active run goes on, and when it
// ends the job runs again instead of ending.
type Reply struct {
	By       string
	ActsFor  jobs.ActsFor
	Comments []jobs.Comment
}

// Merged tells a job that a person merged its pull request from Tsune. Signal
// checks neither Merged nor MergeSent: the caller does that before it merges.
// MergeSent goes before a person's merge from Tsune goes to the forge, so the
// merge counts as theirs even when the forge loses its answer.
type MergeSent struct {
	By     string
	User   string
	Login  string
	Number int
	Head   string
}

type Merged struct {
	By     string
	User   string
	Login  string
	Number int
	Head   string
}

func (ApproveGate) signal()  {}
func (DenyGate) signal()     {}
func (SendBackGate) signal() {}
func (Rerun) signal()        {}
func (Reply) signal()        {}
func (Merged) signal()       {}
func (MergeSent) signal()    {}
