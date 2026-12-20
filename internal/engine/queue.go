package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// A run whose pipeline, or whose merge gate run, is gone needs nothing, because
// it is claimed only to fail.
func runNeeds(cfg *runConfig, job jobstore.Job, run runstore.Run) fleet.Needs {
	if cfg.factory == nil {
		return fleet.Needs{Labels: job.RunsOn}
	}
	pipeline, ok := cfg.factory.Pipeline(job.Agent)
	if !ok {
		return fleet.Needs{}
	}
	part, ok := runPart(pipeline.WithOverride(job.Override), run)
	if !ok {
		return fleet.Needs{}
	}
	return fleet.Needs{
		Harnesses: cfg.factory.Needs(part),
		Labels:    EffectiveRunsOn(pipeline, job.RunsOn),
		Isolation: pipeline.Isolation,
	}
}

func candidateUnread(job jobstore.Job, fallback error) bool {
	return job.Eval && fallback != nil && candidateLost(fallback) == ""
}

type Wait struct {
	// Reasons come in the order of what lasts longest.
	Reasons []WaitReason
	FailsAt *time.Time
}

func (w Wait) String() string {
	if len(w.Reasons) == 0 {
		return "no runner that could take it asked for it"
	}
	return w.Reasons[0].String()
}

type WaitReason interface {
	String() string
	waitReason()
}

type NoRunnerOnline struct{}

type RunnerLacks struct{ fleet.Needs }

type ProjectCap struct{ jobstore.PlaceWait }

type RunnersBusy struct{ Runners []string }

type RetryBackoff struct{ At time.Time }

type UsageLimit struct {
	Harness string
	At      time.Time
}

type CandidateUnread struct{}

func (NoRunnerOnline) waitReason()  {}
func (RunnerLacks) waitReason()     {}
func (ProjectCap) waitReason()      {}
func (RunnersBusy) waitReason()     {}
func (RetryBackoff) waitReason()    {}
func (UsageLimit) waitReason()      {}
func (CandidateUnread) waitReason() {}

func (NoRunnerOnline) String() string { return "no runner was online" }
func (r RunnerLacks) String() string  { return "no online runner has " + r.Needs.String() }
func (RunnersBusy) String() string    { return "every online runner that could take it was busy" }
func (CandidateUnread) String() string {
	return "its candidate factory could not be read"
}
func (r RetryBackoff) String() string {
	return "it waits to retry until " + r.At.UTC().Format(time.RFC3339)
}
func (u UsageLimit) String() string {
	limit := "a usage limit"
	if u.Harness != "" {
		limit = u.Harness + "'s usage limit"
	}
	return "it waits for " + limit + " to reset, until " + u.At.UTC().Format(time.RFC3339)
}
func (c ProjectCap) String() string {
	if c.Cap == 1 {
		return c.Repo + " was at its cap of 1 running job"
	}
	return fmt.Sprintf("%s was at its cap of %d running jobs", c.Repo, c.Cap)
}

func (e *Engine) Wait(ctx context.Context, job jobstore.Job) (Wait, error) {
	if _, waits := e.waitsToRetry(job); waits {
		if limit := job.UsageLimit; limit != nil {
			return Wait{Reasons: []WaitReason{UsageLimit{Harness: limit.Harness, At: *job.RetryAt}}}, nil
		}
		return Wait{Reasons: []WaitReason{RetryBackoff{At: *job.RetryAt}}}, nil
	}
	run, queued, err := e.Runs.QueuedFor(ctx, job.ID)
	if err != nil || !queued {
		return Wait{}, err
	}
	return e.waitOf(ctx, job, run)
}

func (e *Engine) waitOf(ctx context.Context, job jobstore.Job, run runstore.Run) (Wait, error) {
	runner, err := e.runnerReason(ctx, job, run)
	if err != nil {
		return Wait{}, err
	}
	caps, err := e.projectCaps(ctx)
	if err != nil {
		return Wait{}, err
	}
	place, err := e.Store.WaitsForPlace(ctx, job, caps)
	if err != nil {
		return Wait{}, err
	}
	wait := Wait{FailsAt: run.QueueTimeoutAt}
	if runner != nil {
		wait.Reasons = append(wait.Reasons, runner)
	}
	if place != nil {
		wait.Reasons = append(wait.Reasons, ProjectCap{*place})
		if _, busy := runner.(RunnersBusy); busy {
			wait.Reasons[0], wait.Reasons[1] = wait.Reasons[1], wait.Reasons[0]
		}
	}
	return wait, nil
}

func (e *Engine) runnerReason(ctx context.Context, job jobstore.Job, run runstore.Run) (WaitReason, error) {
	runners, err := e.Fleet.Runners(ctx)
	if err != nil {
		return nil, err
	}
	online := fleet.Online(runners, e.now())
	if len(online) == 0 {
		return NoRunnerOnline{}, nil
	}
	cfg, fallback := e.resolveConfig(ctx, run)
	if candidateUnread(job, fallback) {
		return CandidateUnread{}, nil
	}
	needs := runNeeds(cfg, job, run)
	if lacks := fleet.Lacking(online, needs); lacks.Count() > 0 {
		return RunnerLacks{lacks}, nil
	}
	running, err := e.Runs.Running(ctx)
	if err != nil {
		return nil, err
	}
	taken := map[string]int{}
	for _, held := range running {
		taken[held.Runner]++
	}
	var busy RunnersBusy
	for _, runner := range online {
		if needs.LackedBy(runner).Count() > 0 {
			continue
		}
		if taken[runner.Name] < runner.Slots {
			return nil, nil
		}
		busy.Runners = append(busy.Runners, runner.Name)
	}
	return busy, nil
}

func (e *Engine) Blocked(ctx context.Context, online []fleet.Runner) ([]fleet.Needs, error) {
	if len(online) == 0 {
		return nil, nil
	}
	queue, err := e.Store.Queue(ctx, []string{runnerv1.StepsHarness})
	if err != nil {
		return nil, err
	}
	var blocked []fleet.Needs
	for _, queued := range queue {
		cfg, fallback := e.resolveConfig(ctx, queued.Run)
		if candidateUnread(queued.Job, fallback) {
			continue
		}
		if lacks := fleet.Lacking(online, runNeeds(cfg, queued.Job, queued.Run)); lacks.Count() > 0 {
			blocked = append(blocked, lacks)
		}
	}
	return blocked, nil
}

func (e *Engine) queueTimeout(pipeline factory.Pipeline) time.Duration {
	if pipeline.QueueTimeout > 0 {
		return pipeline.QueueTimeout
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.QueueTimeout
}

// A runner that claims the run before expireQueue fails the job keeps it.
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
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return tickInterval, err
	}
	wait, err := e.waitOf(ctx, job, run)
	if err != nil {
		return tickInterval, err
	}
	timedOut := jobs.QueueTimedOut{Reason: wait.String()}
	if run.QueuedAt != nil {
		timedOut.Timeout = run.QueueTimeoutAt.Sub(*run.QueuedAt)
	}
	_, err = e.Store.TimeOutQueue(ctx, run.ID, timedOut, now)
	if err != nil && !errors.Is(err, runstore.ErrNotQueued) {
		return tickInterval, err
	}
	return e.recheck, nil
}
