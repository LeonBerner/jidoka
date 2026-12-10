package engine

import (
	"context"
	"errors"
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
var steps = map[awaited]func(*Engine, context.Context, jobstore.Job) (time.Duration, error){
	awaitRun:    (*Engine).queueRun,
	awaitPerson: (*Engine).expireGate,
	awaitPR:     (*Engine).checkPullRequest,
}

// Next is what a step tells its workflow to do.
type Next struct {
	// Ended says the job needs its workflow no more.
	Ended bool `json:"ended,omitempty"`
	// Wait is how long the workflow waits for a wake before its next step.
	// Zero takes the next step at once.
	Wait time.Duration `json:"wait,omitempty"`
	// Failed says the step failed, so the workflow backs off.
	Failed bool `json:"failed,omitempty"`
}

// Advance is the step of a job's workflow: it reads the job, does once what
// the job waits for calls for (queue its run, time out its gate, look at its
// pull request), and tells the workflow what to do next. A step that moves the
// job on to wait for something else is followed by the next at once. After an
// error, Next is the wait the workflow backs off from.
func (e *Engine) Advance(ctx context.Context, jobID string) (Next, error) {
	job, err := e.Store.Job(ctx, jobID)
	if errors.Is(err, jobstore.ErrNotFound) {
		return Next{Ended: true}, nil
	}
	if err != nil {
		return Next{Wait: tickInterval}, err
	}
	waitingFor := awaiting(job)
	step, ok := steps[waitingFor]
	if !ok {
		return Next{Ended: true}, nil
	}
	wait, err := step(e, ctx, job)
	if err != nil {
		return Next{Wait: wait}, err
	}
	moved, err := e.Store.Job(ctx, jobID)
	switch {
	case err != nil:
		return Next{Wait: wait}, err
	case awaiting(moved) != waitingFor:
		return Next{}, nil
	}
	return Next{Wait: wait}, nil
}

// queueRun queues a run for a working job that has none going, once the
// backoff of the retry it waits for has passed, and waits for the run to end.
// A job that waits to retry is looked at again once its backoff has passed,
// and a job whose run waits for a runner once its queue timeout has passed.
func (e *Engine) queueRun(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	awaits, err := e.Store.AwaitsRun(ctx, job.ID)
	if err == nil && awaits {
		err = e.advance(ctx, job)
	}
	if err != nil {
		return tickInterval, err
	}
	if left, waits := e.waitsToRetry(job); waits && awaits {
		return min(left, e.recheck), nil
	}
	return e.expireQueue(ctx, job.ID)
}

// expireGate times the job's gate out once its deadline passed, and otherwise
// waits for a person until the deadline.
func (e *Engine) expireGate(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	if job.Gate == nil || job.Gate.TimeoutAt == nil {
		return e.recheck, nil
	}
	now := e.now()
	if left := job.Gate.TimeoutAt.Sub(now); left > 0 {
		return min(left, e.recheck), nil
	}
	if _, _, err := e.Store.ExpireGate(ctx, job.ID, now); err != nil {
		return tickInterval, err
	}
	return e.recheck, nil
}

// checkPullRequest looks at the job's pull request once: it records a merge or
// close, and merges or fails on the checks of one handed over. It looks again
// after the PR interval.
func (e *Engine) checkPullRequest(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	interval := e.prInterval()
	if e.forges() == nil {
		return interval, nil
	}
	return interval, e.checkPR(ctx, job)
}
