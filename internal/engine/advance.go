package engine

import (
	"context"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type awaited int

const (
	awaitNothing awaited = iota
	awaitRun
	awaitPerson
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

var steps = map[awaited]func(*Engine, context.Context, jobstore.Job) (time.Duration, error){
	awaitRun:    (*Engine).queueRun,
	awaitPerson: (*Engine).expireGate,
	awaitPR:     (*Engine).checkPullRequest,
}

type Next struct {
	Ended  bool          `json:"ended,omitempty"`
	Wait   time.Duration `json:"wait,omitempty"`
	Failed bool          `json:"failed,omitempty"`
}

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

func (e *Engine) checkPullRequest(ctx context.Context, job jobstore.Job) (time.Duration, error) {
	interval := e.prInterval()
	if e.forges() == nil {
		return interval, nil
	}
	return interval, e.checkPR(ctx, job)
}
