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

// runNeeds is what a runner needs to take run, a run of job, as the factory of
// cfg says. It holds these:
//   - the labels of the job and its pipeline
//   - the pipeline's isolation
//   - the harnesses of the part of the pipeline the run carries out
//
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

// candidateUnread says whether a run of job waits for its eval candidate.
// resolveConfig could not read the candidate for the reason fallback gives, and
// a later read may.
func candidateUnread(job jobstore.Job, fallback error) bool {
	return job.Eval && fallback != nil && candidateLost(fallback) == ""
}

// Wait is why a job that shows as queued has no runner yet, as a claim would
// decide it now.
type Wait struct {
	// Reasons hold the job back, what lasts longest first. There is at most one
	// about the runners, the eval candidate or the retry. The project's cap
	// comes too when that holds. Busy runners free up by themselves, so a cap
	// comes before them. It is empty when nothing holds the job back, and a
	// runner takes it within seconds.
	Reasons []WaitReason
	// FailsAt is when the job fails if no runner took its run by then. It is
	// nil when the run waits without limit, or no run is queued yet.
	FailsAt *time.Time
}

// String says why the job waits, for the sentence it fails with when its run
// waits past its queue timeout: the first reason.
func (w Wait) String() string {
	if len(w.Reasons) == 0 {
		return "no runner that could take it asked for it"
	}
	return w.Reasons[0].String()
}

// WaitReason is one thing that holds a queued job back: NoRunnerOnline,
// RunnerLacks, ProjectCap, RunnersBusy, RetryBackoff, UsageLimit or
// CandidateUnread.
type WaitReason interface {
	String() string
	waitReason()
}

type NoRunnerOnline struct{}

// RunnerLacks is a job no online runner can take: what the closest one lacks
// of what its run needs.
type RunnerLacks struct{ fleet.Needs }

// ProjectCap is a job that holds none of its project's places while the
// project's jobs hold every one its cap allows.
type ProjectCap struct{ jobstore.PlaceWait }

// RunnersBusy names the online runners that could take the job once one has a free slot.
type RunnersBusy struct{ Runners []string }

// RetryBackoff is a job that runs again by itself at At.
type RetryBackoff struct{ At time.Time }

// UsageLimit is a job that waits for a harness's usage limit to reset, and
// runs again by itself at At. Harness is empty when a step named none.
type UsageLimit struct {
	Harness string
	At      time.Time
}

// CandidateUnread is an eval job whose candidate factory could not be read
// yet, so no runner is given its run until it can.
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

// Wait is why job, which shows as queued, has no runner yet. It is what Assign
// checks against the runners online now, the factory its run was queued with
// and its project's cap.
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

// runnerReason is what keeps the runners online now from run, the queued run of
// job. Assign decides it with the factory the run was queued with. It is nil
// when one of them would take the run when it next asks.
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

// Blocked is what the closest of online lacks of each queued run that none of
// them can take. Assign decides it with the factory the run was queued with. It
// is empty when no runner is online, since then any runner would do.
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
