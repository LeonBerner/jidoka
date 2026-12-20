package engine

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// defaultRetry is how a job retries after each kind of failure its pipeline's
// retry: block leaves out:
//   - twice after a lost runner, so it runs three times in all, 10 s and then
//     20 s apart
//   - never after a failed run
//   - twice for a review bot
//   - three times for a usage limit that resets within a day
//
// PR Steward's retries after a failed check come from github.steward_retries,
// which is live, so they are not here.
var defaultRetry = jobs.RetryPolicies{
	jobs.RunnerLost:      {Retries: 2, Backoff: 10 * time.Second},
	jobs.RunFailed:       {Retries: 0, Backoff: time.Minute},
	jobs.ReviewRequested: {Retries: 2},
	jobs.UsageLimit:      {Retries: 3, MaxWait: 24 * time.Hour},
}

// retryPolicies is how a job of pipeline retries in fac. It retries as the
// pipeline's retry: block says, and otherwise as defaultRetry does. It uses
// stewardRetries for checks that fail.
func retryPolicies(fac *factory.Factory, pipeline string, stewardRetries int) jobs.RetryPolicies {
	policies := defaultRetry
	policies[jobs.ChecksFailed].Retries = stewardRetries
	if fac == nil {
		return policies
	}
	found, ok := fac.Pipeline(pipeline)
	if !ok {
		return policies
	}
	for failure, set := range map[jobs.Failure]factory.RetryPolicy{
		jobs.RunnerLost:      found.Retry.RunnerLost,
		jobs.RunFailed:       found.Retry.RunFailed,
		jobs.ChecksFailed:    found.Retry.ChecksFailed,
		jobs.ReviewRequested: found.Retry.ReviewRequested,
		jobs.UsageLimit:      found.Retry.UsageLimit,
	} {
		if set.Retries != nil {
			policies[failure].Retries = *set.Retries
		}
		if set.Backoff != nil {
			policies[failure].Backoff = *set.Backoff
		}
		if set.MaxWait != nil {
			policies[failure].MaxWait = *set.MaxWait
		}
	}
	return policies
}

// limitOf is the usage limit a run reported, with its harness named as people
// read it.
func limitOf(reported runnerv1.UsageLimit) *jobs.Limit {
	limit := &jobs.Limit{ResetsAt: reported.ResetsAt.UTC()}
	if reported.Harness != "" {
		limit.Harness = harness.Title(reported.Harness)
	}
	return limit
}

func (e *Engine) retryPolicies(fac *factory.Factory, pipeline string) jobs.RetryPolicies {
	return retryPolicies(fac, pipeline, e.stewardRetries())
}

func (e *Engine) waitsToRetry(job jobstore.Job) (time.Duration, bool) {
	if job.RetryAt == nil {
		return 0, false
	}
	left := job.RetryAt.Sub(e.now())
	return left, left > 0
}
