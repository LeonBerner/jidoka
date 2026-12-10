package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// WaitingFor is what keeps every online runner from taking a job of this
// pipeline and job-level overrides. It is empty when an online runner can take
// one, when no runner is online, or when the pipeline is gone, since such a
// job is claimed only to fail.
func WaitingFor(loaded *factory.Factory, online []fleet.Runner, pipelineName, harnessName, model string, jobRunsOn []string) fleet.Needs {
	if loaded == nil {
		return fleet.Needs{}
	}
	pipeline, ok := loaded.Pipeline(pipelineName)
	if !ok {
		return fleet.Needs{}
	}
	return fleet.Lacking(online, fleet.Needs{
		Harnesses: loaded.Needs(pipeline.WithOverride(harnessName, model)),
		Labels:    EffectiveRunsOn(pipeline, jobRunsOn),
		Isolation: pipeline.Isolation,
	})
}

// wait is why no runner takes a queued run: no runner is online, or the
// closest online runner lacks what the run needs, or the run's project runs as
// many jobs as its cap allows, or, when none of these holds, every runner that
// could take it is busy. A job whose run waits past its queue timeout fails
// with it.
type wait struct {
	online int
	lacks  fleet.Needs
	// repo is the run's project, and cap its cap when its jobs hold every
	// place, or 0.
	repo string
	cap  int
}

func (w wait) String() string {
	switch {
	case w.online == 0:
		return "no runner was online"
	case w.lacks.Count() > 0:
		return "no online runner has " + w.lacks.String()
	case w.cap == 1:
		return w.repo + " was at its cap of 1 running job"
	case w.cap > 1:
		return fmt.Sprintf("%s was at its cap of %d running jobs", w.repo, w.cap)
	}
	return "every online runner that could take it was busy"
}

// queueTimeout is how long a run of pipeline may wait for a runner: the
// pipeline's queue_timeout, or else server.queue_timeout. Zero waits without
// limit.
func (e *Engine) queueTimeout(pipeline factory.Pipeline) time.Duration {
	if pipeline.QueueTimeout > 0 {
		return pipeline.QueueTimeout
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.QueueTimeout
}

// expireQueue fails the job whose queued run waited past its queue timeout,
// and otherwise waits until then. A runner that claims the run first keeps it.
func (e *Engine) expireQueue(ctx context.Context, jobID string) (time.Duration, error) {
	run, queued, err := e.Runs.QueuedFor(ctx, jobID)
	if err != nil {
		return tickInterval, err
	}
	if !queued || run.QueueTimeoutAt == nil {
		return e.recheck, nil
	}
	now := e.now()
	if left := run.QueueTimeoutAt.Sub(now); left > 0 {
		return min(left, e.recheck), nil
	}
	reason, err := e.waitedFor(ctx, run)
	if err != nil {
		return tickInterval, err
	}
	timedOut := jobs.QueueTimedOut{Reason: reason}
	if run.QueuedAt != nil {
		timedOut.Timeout = run.QueueTimeoutAt.Sub(*run.QueuedAt)
	}
	_, err = e.Store.TimeOutQueue(ctx, run.ID, timedOut, now)
	if err != nil && !errors.Is(err, runstore.ErrNotQueued) {
		return tickInterval, err
	}
	return e.recheck, nil
}

// waitedFor says why no runner took a queued run, as the Runners page and the
// job page do, with the factory the run was queued with.
func (e *Engine) waitedFor(ctx context.Context, run runstore.Run) (string, error) {
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return "", err
	}
	runners, err := e.Fleet.Runners(ctx)
	if err != nil {
		return "", err
	}
	online := fleet.Online(runners, e.now())
	lacks := WaitingFor(e.FactoryForRun(ctx, run), online, job.Agent, job.Harness, job.Model, job.RunsOn)
	caps, err := e.projectCaps(ctx)
	if err != nil {
		return "", err
	}
	held, err := e.Store.Places(ctx)
	if err != nil {
		return "", err
	}
	return wait{online: len(online), lacks: lacks, repo: job.Repo, cap: caps.WaitsFor(job, held)}.String(), nil
}
