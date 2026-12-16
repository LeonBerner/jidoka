package jobs

import (
	"fmt"
	"time"
)

// Failure is a kind of failure a job can retry after.
type Failure int

const (
	// RunnerLost is a run whose runner was lost: its lease ran out, or the runner
	// stopped the run by itself.
	RunnerLost Failure = iota
	// RunFailed is a run that failed or timed out.
	RunFailed
	// ChecksFailed is a pull request whose checks failed or that conflicts with
	// its base branch, which PR Steward runs the job again to fix.
	ChecksFailed
	// ReviewRequested is a review bot asking for changes, which PR Steward runs
	// the job again to make. It counts one past the policy's retries once the job
	// has said that they are used up.
	ReviewRequested
	failures
)

// MaxBackoff is the longest a job waits before a retry.
const MaxBackoff = time.Hour

// RetryPolicy is how often, and after how long, a job retries after one kind
// of failure.
type RetryPolicy struct {
	// Retries is how many times the job runs again after its first try. Zero
	// never retries.
	Retries int
	// Backoff is the wait before the first retry. It doubles for each retry
	// after that, up to MaxBackoff.
	Backoff time.Duration
}

// Delay is the wait before retry number retry, counted from 1.
func (p RetryPolicy) Delay(retry int) time.Duration {
	delay := p.Backoff
	for i := 1; i < retry && delay < MaxBackoff; i++ {
		delay *= 2
	}
	return min(delay, MaxBackoff)
}

// RetryPolicies is a pipeline's retry policy for each kind of failure.
type RetryPolicies [failures]RetryPolicy

// Retries counts a job's retries after each kind of failure.
type Retries [failures]int

// retry is the job running again after failure, as policy allows, from now. It
// returns false when the job has retried as often as policy allows.
func (j Job) retry(failure Failure, policy RetryPolicy, now time.Time) (Job, bool) {
	if j.Retried[failure] >= policy.Retries {
		return j, false
	}
	j.Retried[failure]++
	j.RetryAt = nil
	if delay := policy.Delay(j.Retried[failure]); delay > 0 {
		at := now.Add(delay)
		j.RetryAt = &at
	}
	return j, true
}

// newTurn is the job set to work again by a person, or by PR Steward: it
// counts lost runners and failed runs from zero again, and nothing waits to
// retry.
func (j Job) newTurn() Job {
	j.Retried[RunnerLost], j.Retried[RunFailed] = 0, 0
	j.RetryAt = nil
	return j
}

// retrying says when a job's retry starts, for a person reading its log.
func retrying(job Job, failure Failure, policy RetryPolicy, now time.Time) string {
	starts := "now"
	if job.RetryAt != nil {
		starts = "in " + formatDuration(job.RetryAt.Sub(now))
	}
	return fmt.Sprintf("Retry %d of %d starts %s.", job.Retried[failure], policy.Retries, starts)
}

// runnerLost is why a job whose runner was lost on each of its runs stopped.
func runnerLost(runs int) string {
	if runs == 1 {
		return "Stopped, because the runner was lost."
	}
	return fmt.Sprintf("Stopped after %d attempts, because the runner was lost each time.", runs)
}
