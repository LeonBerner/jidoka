package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// awaited is what a live job waits for. It picks the one step its workflow
// takes on it, from steps.
type awaited int

const (
	// awaitNothing: the job ended, and no pull request of it is open.
	awaitNothing awaited = iota
	// awaitRun: the job is working, so its run is queued, or ends.
	awaitRun
	// awaitPerson: the job waits at a gate for a person, or for its timeout.
	awaitPerson
	// awaitPR: the job's pull request is open, so its checks pass or fail and
	// it merges or closes.
	awaitPR
)

func awaiting(job jobstore.Job) awaited {
	switch {
	case job.State == jobs.Working:
		return awaitRun
	case job.State == jobs.Waiting:
		return awaitPerson
	case job.HasOpenPR():
		return awaitPR
	}
	return awaitNothing
}

// steps says what a workflow's step does to a job for each thing it waits for,
// once, and how long the workflow then waits for a wake. After an error, the
// wait is the one the workflow backs off from.
var steps = map[awaited]func(*Durable, context.Context, jobstore.Job) (time.Duration, error){
	awaitRun:    (*Durable).queueRun,
	awaitPerson: (*Durable).expireGate,
	awaitPR:     (*Durable).checkPullRequest,
}

// next is what a step tells its workflow to do.
type next struct {
	// Ended says the job needs its workflow no more.
	Ended bool `json:"ended,omitempty"`
	// Wait is how long the workflow waits for a wake before its next step.
	// Zero takes the next step at once.
	Wait time.Duration `json:"wait,omitempty"`
	// Failed says the step failed, so the workflow backs off.
	Failed bool `json:"failed,omitempty"`
}

// advanceJob is the step of a job's workflow: it reads the job, does what the
// job waits for calls for, and tells the workflow what to do next. A step that
// moves the job on to wait for something else is followed by the next at once.
func (d *Durable) advanceJob(ctx context.Context, jobID string) next {
	job, err := d.engine.Store.Job(ctx, jobID)
	if errors.Is(err, jobstore.ErrNotFound) {
		return next{Ended: true}
	}
	if err != nil {
		return d.failed(ctx, jobID, tickInterval, err)
	}
	waitingFor := awaiting(job)
	step, ok := steps[waitingFor]
	if !ok {
		return next{Ended: true}
	}
	wait, err := step(d, ctx, job)
	if err != nil {
		return d.failed(ctx, jobID, wait, err)
	}
	moved, err := d.engine.Store.Job(ctx, jobID)
	switch {
	case err != nil:
		return d.failed(ctx, jobID, wait, err)
	case awaiting(moved) != waitingFor:
		return next{}
	}
	return next{Wait: wait}
}

func (d *Durable) failed(ctx context.Context, jobID string, wait time.Duration, err error) next {
	if ctx.Err() == nil {
		fmt.Fprintf(d.engine.Log, "jidoka: job %s: %v\n", jobID, err)
	}
	return next{Wait: wait, Failed: true}
}

// queueRun queues a run for a working job that has none going, as Tick does,
// and waits for the run to end. A job that waits to retry is looked at again
// once its backoff has passed.
func (d *Durable) queueRun(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	awaits, err := d.engine.Store.AwaitsRun(ctx, job.ID)
	if err == nil && awaits {
		err = d.engine.advance(ctx, job)
	}
	if err != nil {
		return tickInterval, err
	}
	if left, waits := d.engine.waitsToRetry(job); waits && awaits {
		return min(left, d.recheck), nil
	}
	return d.recheck, nil
}

// expireGate times the job's gate out once its deadline passed, as Tick does,
// and otherwise waits for a person until the deadline.
func (d *Durable) expireGate(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	if job.Gate == nil || job.Gate.TimeoutAt == nil {
		return d.recheck, nil
	}
	now := d.engine.now()
	if left := job.Gate.TimeoutAt.Sub(now); left > 0 {
		return min(left, d.recheck), nil
	}
	if _, _, err := d.engine.Store.ExpireGate(ctx, job.ID, now); err != nil {
		return tickInterval, err
	}
	return d.recheck, nil
}

// checkPullRequest looks at the job's pull request once, as CheckPRs does: it
// records a merge or close, and merges or fails on the checks of one handed
// over. It looks again after the PR interval.
func (d *Durable) checkPullRequest(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	interval := d.engine.prInterval()
	if d.engine.forges() == nil {
		return interval, nil
	}
	return interval, d.engine.checkPR(ctx, job)
}
