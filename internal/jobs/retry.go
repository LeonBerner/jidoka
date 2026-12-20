package jobs

import (
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

type Failure int

const (
	// RunnerLost is a run whose runner was lost: its lease ran out, or the runner
	// stopped the run by itself.
	RunnerLost Failure = iota
	RunFailed
	// ChecksFailed is also a merge conflict with the base branch.
	ChecksFailed
	// ReviewRequested counts one past the policy's retries once the job said
	// that they are used up.
	ReviewRequested
	UsageLimit
	// OverBudget never retries: a retry would spend the budget again. Its
	// policy is always zero.
	OverBudget
	failures
)

const MaxBackoff = time.Hour

type RetryPolicy struct {
	Retries int
	Backoff time.Duration
	// MaxWait is set only on a UsageLimit policy. A limit that resets later
	// fails the job.
	MaxWait time.Duration
}

// The first retry is number 1.
func (p RetryPolicy) Delay(retry int) time.Duration {
	delay := p.Backoff
	for i := 1; i < retry && delay < MaxBackoff; i++ {
		delay *= 2
	}
	return min(delay, MaxBackoff)
}

type RetryPolicies [failures]RetryPolicy

type Retries [failures]int

func (j Job) retry(failure Failure, policy RetryPolicy, now time.Time) (Job, bool) {
	if j.Retried[failure] >= policy.Retries {
		return j, false
	}
	j.Retried[failure]++
	j.RetryAt, j.UsageLimit = nil, nil
	if delay := policy.Delay(j.Retried[failure]); delay > 0 {
		at := now.Add(delay)
		j.RetryAt = &at
	}
	return j, true
}

// newTurn keeps a wait for a usage limit, because no turn resets the limit.
func (j Job) newTurn() Job {
	j.Retried[RunnerLost], j.Retried[RunFailed], j.Retried[UsageLimit] = 0, 0, 0
	if j.UsageLimit == nil {
		j.RetryAt = nil
	}
	return j
}

func retrying(job Job, failure Failure, policy RetryPolicy, now time.Time) string {
	starts := "now"
	if job.RetryAt != nil {
		starts = "in " + formatDuration(job.RetryAt.Sub(now))
	}
	return fmt.Sprintf("Retry %d of %d starts %s.", job.Retried[failure], policy.Retries, starts)
}

func runnerLost(runs int) string {
	if runs == 1 {
		return "Stopped, because the runner was lost."
	}
	return fmt.Sprintf("Stopped after %d attempts, because the runner was lost each time.", runs)
}

func overBudget(over runnerv1.OverBudget) string {
	spent := runnerv1.FormatAmount(over.Unit, over.Spent)
	limit := runnerv1.FormatAmount(over.Unit, over.Limit)
	whose := "the job's"
	if over.Scope == runnerv1.ScopeStep {
		whose = "its own"
	}
	switch over.Scope {
	case runnerv1.ScopeProject, runnerv1.ScopeAutomation:
		return fmt.Sprintf("Over budget: the %s has spent %s of its daily %s today (UTC), so the run did not start. Run again tomorrow, or once someone raises the daily budget.", over.Scope, spent, limit)
	}
	if over.Step == "" {
		return fmt.Sprintf("Over budget: the job has spent %s of its %s, so the run did not start. Run again with a higher budget to carry on.", spent, limit)
	}
	return fmt.Sprintf("Over budget: %s spent %s of %s %s. Run again with a higher budget to carry on.", over.Step, spent, whose, limit)
}
