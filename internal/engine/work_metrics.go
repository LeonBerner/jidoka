package engine

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/metrics"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// The most values each label from a factory file or a runner's report takes in
// one process. A value past them is reported as metrics.Other.
const (
	maxPipelines    = 100
	maxStepNames    = 200
	maxHarnesses    = 20
	maxModels       = 50
	maxRepositories = 200
)

// runBuckets reach from a run that fails at once to the longest run timeout.
var runBuckets = []float64{10, 30, 60, 120, 300, 600, 1200, 1800, 3600, 2 * 3600, 4 * 3600, 8 * 3600}

// stepBuckets reach from a shell step that takes a second to an agent's hours.
var stepBuckets = []float64{1, 5, 10, 30, 60, 120, 300, 600, 1200, 1800, 3600, 2 * 3600}

// gateBuckets reach from a gate a person approves at once to one that waits
// for days.
var gateBuckets = []float64{60, 300, 900, 3600, 4 * 3600, 12 * 3600, 24 * 3600, 3 * 24 * 3600, 7 * 24 * 3600}

// Reasons a run was retried, the reason label of jidoka_run_retries_total.
var retryReasons = map[jobs.Failure]string{
	jobs.RunnerLost: "runner_lost",
	jobs.RunFailed:  "run_failed",
	jobs.UsageLimit: "usage_limit",
}

// Reasons PR Steward sent a job to work again, the reason label of
// jidoka_steward_runs_total.
const (
	stewardFailedCheck = "failed_check"
	stewardConflict    = "conflict"
	stewardReview      = "review"
)

// Outcomes of a gate a job stopped waiting at that no decision ended.
const (
	gateCancelled = "cancelled"
	gateOther     = "other"
)

// workMetrics is what the engine records about the work as the jobs store
// commits it:
//   - each run that a runner held and that ended
//   - its steps and the tokens its agents used
//   - each retry
//   - each run PR Steward sends to fix a pull request
//   - each gate a job stops waiting at
//
// It is the store's jobstore.Observer, so it counts what any process commits.
// That includes a gate that a person approves through the API. It never counts
// a report the store refuses.
type workMetrics struct {
	runs      metrics.Histogram
	ended     metrics.Counter
	steps     metrics.Histogram
	tokens    metrics.Counter
	retries   metrics.Counter
	steward   metrics.Counter
	gates     metrics.Histogram
	pipelines *metrics.Bound
	stepNames *metrics.Bound
	harnesses *metrics.Bound
	models    *metrics.Bound
	repos     *metrics.Bound
}

var _ jobstore.Observer = (*workMetrics)(nil)

func measureWork(meter metrics.Meter) *workMetrics {
	return &workMetrics{
		runs: meter.Histogram("jidoka_run_duration_seconds",
			"Seconds from a runner's claim of a run to the commit of its end, by its pipeline and how it ended.",
			runBuckets, "pipeline", "outcome"),
		ended: meter.Counter("jidoka_runs_ended_total",
			"Runs a runner held that ended, by their pipeline, repository and how they ended.",
			"pipeline", "repository", "outcome"),
		steps: meter.Histogram("jidoka_step_duration_seconds",
			"Seconds each step that ran took, as its runner reported when its run ended, by pipeline, step and how it ended.",
			stepBuckets, "pipeline", "step", "outcome"),
		tokens: meter.Counter("jidoka_tokens_total",
			"Tokens the agents of the runs that ended used, as their runners reported, by harness, model and kind: input, cached input included, or output.",
			"harness", "model", "kind"),
		retries: meter.Counter("jidoka_run_retries_total",
			"Times a job ran again after a run of it ended, by its pipeline and why: the runner was lost, the run failed, or a usage limit stopped it.",
			"pipeline", "reason"),
		steward: meter.Counter("jidoka_steward_runs_total",
			"Times PR Steward sent a job to work on its pull request again, by its pipeline and why: a check failed, it conflicts with its base, or a review bot asked for changes.",
			"pipeline", "reason"),
		gates: meter.Histogram("jidoka_gate_wait_seconds",
			"Seconds a job waited at a gate, by its pipeline and how the wait ended: approved, denied, timed_out, cancelled or other.",
			gateBuckets, "pipeline", "outcome"),
		pipelines: metrics.NewBound(maxPipelines),
		stepNames: metrics.NewBound(maxStepNames),
		harnesses: metrics.NewBound(maxHarnesses),
		models:    metrics.NewBound(maxModels),
		repos:     metrics.NewBound(maxRepositories),
	}
}

// RunEnded records a run a runner held that ended, its steps and its agents'
// tokens.
func (w *workMetrics) RunEnded(job jobstore.Job, run runstore.Run, stages []runnerv1.StageResult) {
	pipeline, outcome := w.pipelines.Of(job.Agent), string(run.Status)
	w.ended.Inc(pipeline, w.repos.Of(job.Repo), outcome)
	if run.StartedAt != nil && run.EndedAt != nil {
		w.runs.Observe(max(run.EndedAt.Sub(*run.StartedAt), 0).Seconds(), pipeline, outcome)
	}
	for _, stage := range stages {
		if stage.StartedAt.IsZero() {
			continue
		}
		w.steps.Observe(max(float64(stage.DurationMillis)/1000, 0), pipeline, w.stepNames.Of(stage.Name), stepOutcome(stage.State))
		for _, agent := range stage.Agents {
			// An agent that names no model leaves it to its harness.
			harness, model := w.harnesses.Of(agent.Harness), "default"
			if agent.Model != "" {
				model = w.models.Of(agent.Model)
			}
			if agent.InputTokens != nil && *agent.InputTokens > 0 {
				w.tokens.Add(uint64(*agent.InputTokens), harness, model, "input")
			}
			if agent.OutputTokens != nil && *agent.OutputTokens > 0 {
				w.tokens.Add(uint64(*agent.OutputTokens), harness, model, "output")
			}
		}
	}
}

// stepOutcome is a step's state as its runner reported it, when it is one a
// step ends in, and otherwise metrics.Other.
func stepOutcome(state string) string {
	switch runs.State(state) {
	case runs.Succeeded, runs.Failed, runs.TimedOut, runs.Cancelled, runs.Waiting:
		return state
	}
	return metrics.Other
}

// Moved records what a job's move did: a retry, a run PR Steward sent, or
// the end of a wait at a gate.
func (w *workMetrics) Moved(stored jobstore.Job, next jobs.Job, now time.Time) {
	pipeline, job := w.pipelines.Of(stored.Agent), stored.Job
	for failure, reason := range retryReasons {
		if next.Retried[failure] > job.Retried[failure] {
			w.retries.Inc(pipeline, reason)
		}
	}
	if job.State != jobs.Working && next.State == jobs.Working {
		switch {
		case next.Retried[jobs.ChecksFailed] > job.Retried[jobs.ChecksFailed] && next.FixingCheck != nil:
			w.steward.Inc(pipeline, stewardFailedCheck)
		case next.Retried[jobs.ChecksFailed] > job.Retried[jobs.ChecksFailed]:
			w.steward.Inc(pipeline, stewardConflict)
		case next.Retried[jobs.ReviewRequested] > job.Retried[jobs.ReviewRequested]:
			w.steward.Inc(pipeline, stewardReview)
		}
	}
	if job.State == jobs.Waiting && next.State != jobs.Waiting && job.Gate != nil && job.Gate.WaitingSince != nil {
		w.gates.Observe(max(now.Sub(*job.Gate.WaitingSince), 0).Seconds(), pipeline, gateOutcome(next))
	}
}

// gateOutcome is how a job's wait at a gate ended: the gate's decision, or a
// cancel.
func gateOutcome(next jobs.Job) string {
	switch {
	case next.Gate != nil && next.Gate.Decision != "":
		return string(next.Gate.Decision)
	case next.State == jobs.Cancelled:
		return gateCancelled
	}
	return gateOther
}
