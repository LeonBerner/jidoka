// Package orchestrator is the port that starts jobs, signals them and cancels them.
// The engine's durable orchestrator, which runs each job as a DBOS workflow, is its
// adapter, and the modules that call it never see the workflows.
package orchestrator

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// Orchestrator moves jobs through their pipelines. Every module outside the
// adapter starts, signals and cancels a job through it, never through the jobs
// store. What the adapter learns for itself, a run's result, a pull request's
// checks and merge, and a gate's timeout, does not pass through the port.
type Orchestrator interface {
	// Start creates the job and starts it, once per source key. It returns false
	// and the existing job when the key already has one.
	// Like Signal, it refuses with an *access.Refusal when the forge does not let
	// whoever the job acts for write to its repository.
	Start(ctx context.Context, job jobstore.NewJob) (jobstore.Job, bool, error)
	Signal(ctx context.Context, jobID string, signal Signal) (jobstore.Job, error)
	// Cancel ends a job and stops its run.
	Cancel(ctx context.Context, jobID, by string) (jobstore.Job, error)
}

// Signal is one of ApproveGate, DenyGate, Rerun, Reply and Merged.
type Signal interface{ signal() }

// ApproveGate lets a job waiting at a gate go on, from NextStep.
type ApproveGate struct {
	By, Reason, NextStep string
	// ActsFor is who By is, whom the forge must let write to the repository.
	ActsFor jobs.ActsFor
}

type DenyGate struct {
	By, Reason string
	// ActsFor is as in ApproveGate.
	ActsFor jobs.ActsFor
}

// Rerun runs a job again on its branch: from the first step, or from FromStep
// with the checkpoint its last failed run saved. AllowHeldPush lets the push
// through that the push guard held at FromStep. Budget, when set, is the
// job's budget from then on, in place of its pipeline's.
type Rerun struct {
	By, FromStep string
	// ActsFor is as in ApproveGate. The job acts for them from then on.
	ActsFor       jobs.ActsFor
	AllowHeldPush bool
	Budget        *jobs.Budget
}

// Reply adds a person's comments to a job for its next run, which sees them. A
// job with no run going runs again at once. A run that is going goes on, and
// when it ends the job runs again instead of ending.
type Reply struct {
	By string
	// ActsFor is as in ApproveGate. The job acts for them when the reply runs it
	// again.
	ActsFor  jobs.ActsFor
	Comments []jobs.Comment
}

// Merged tells a job that a person merged its pull request, Number, from
// Jidoka, at Head. The job's workflow then sees the merge and ends the job, as
// it would after a merge on the forge. The merge has happened, so nothing about
// who merged it is checked: the caller does that before it merges.
type Merged struct {
	By string
	// User is the ID of the team member By acts for, or empty for a token that
	// acts for no one.
	User string
	// Login is that member's login on the pull request's forge, or empty when
	// they have no linked account there.
	Login  string
	Number int
	Head   string
}

func (ApproveGate) signal() {}
func (DenyGate) signal()    {}
func (Rerun) signal()       {}
func (Reply) signal()       {}
func (Merged) signal()      {}
