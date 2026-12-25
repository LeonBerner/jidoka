package engine

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// PR Steward's retries after a failed check come from github.steward_retries,
// which is live, so they are not in defaultRetry.
var defaultRetry = jobs.RetryPolicies{
	jobs.RunnerLost:      {Retries: 2, Backoff: 10 * time.Second},
	jobs.RunFailed:       {Retries: 0, Backoff: time.Minute},
	jobs.ReviewRequested: {Retries: 2},
	jobs.UsageLimit:      {Retries: 3, MaxWait: 24 * time.Hour},
}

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

func limitOf(reported runnerv1.UsageLimit) *jobs.Limit {
	limit := &jobs.Limit{ResetsAt: reported.ResetsAt.UTC()}
	if reported.Harness != "" {
		limit.Harness = contract.HarnessTitle(reported.Harness)
	}
	return limit
}

func (e *Engine) retryPolicies(fac *factory.Factory, pipeline string) jobs.RetryPolicies {
	return retryPolicies(fac, pipeline, e.Live.Settings().StewardRetries)
}

func (e *Engine) waitsToRetry(job jobstore.Job) (time.Duration, bool) {
	if job.RetryAt == nil {
		return 0, false
	}
	left := job.RetryAt.Sub(e.now())
	return left, left > 0
}
