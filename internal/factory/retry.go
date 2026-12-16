package factory

import (
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
)

// MaxRetries is the most retries a pipeline allows after one kind of failure,
// the most github.steward_retries allows.
const MaxRetries = config.MaxStewardRetries

// MaxBackoff is the longest wait a pipeline allows before a retry.
const MaxBackoff = time.Hour

// Retry is how a pipeline's jobs retry after each kind of failure, as its
// retry: block says after extends. What the block leaves out is nil, and the
// engine fills it with its default.
type Retry struct {
	// RunnerLost is a run whose runner was lost.
	RunnerLost RetryPolicy
	// RunFailed is a run that failed or timed out.
	RunFailed RetryPolicy
	// ChecksFailed is a pull request whose checks failed or that conflicts with
	// its base branch, which PR Steward runs the job again to fix. Its retries
	// default to github.steward_retries.
	ChecksFailed RetryPolicy
	// ReviewRequested is an allowed review bot asking for changes on the pull
	// request, which PR Steward runs the job again to make.
	ReviewRequested RetryPolicy
}

// RetryPolicy is how often, and after how long, a job retries after one kind
// of failure.
type RetryPolicy struct {
	// Retries is how many times a job runs again after its first try.
	Retries *int
	// Backoff is the wait before the first retry. It doubles for each retry
	// after that, up to an hour.
	Backoff *time.Duration
}

// over is r with what it leaves out taken from base, as a pipeline that
// extends base inherits it.
func (r Retry) over(base Retry) Retry {
	return Retry{
		RunnerLost:      r.RunnerLost.over(base.RunnerLost),
		RunFailed:       r.RunFailed.over(base.RunFailed),
		ChecksFailed:    r.ChecksFailed.over(base.ChecksFailed),
		ReviewRequested: r.ReviewRequested.over(base.ReviewRequested),
	}
}

func (p RetryPolicy) over(base RetryPolicy) RetryPolicy {
	if p.Retries == nil {
		p.Retries = base.Retries
	}
	if p.Backoff == nil {
		p.Backoff = base.Backoff
	}
	return p
}

// retryYAML is a pipeline's retry: block as it is written.
type retryYAML struct {
	RunnerLost      retryPolicyYAML `yaml:"runner_lost"`
	RunFailed       retryPolicyYAML `yaml:"run_failed"`
	ChecksFailed    retryPolicyYAML `yaml:"checks_failed"`
	ReviewRequested retryPolicyYAML `yaml:"review_requested"`
}

type retryPolicyYAML struct {
	Retries *int    `yaml:"retries"`
	Backoff *string `yaml:"backoff"`
}

func parseRetry(written retryYAML) (Retry, error) {
	var retry Retry
	for _, kind := range []struct {
		name    string
		written retryPolicyYAML
		policy  *RetryPolicy
	}{
		{"runner_lost", written.RunnerLost, &retry.RunnerLost},
		{"run_failed", written.RunFailed, &retry.RunFailed},
		{"checks_failed", written.ChecksFailed, &retry.ChecksFailed},
		{"review_requested", written.ReviewRequested, &retry.ReviewRequested},
	} {
		field := "retry." + kind.name
		if retries := kind.written.Retries; retries != nil {
			if *retries < 0 || *retries > MaxRetries {
				return Retry{}, fmt.Errorf("%s.retries must be from 0 to %d, not %d", field, MaxRetries, *retries)
			}
			kind.policy.Retries = retries
		}
		if written := kind.written.Backoff; written != nil {
			backoff, err := time.ParseDuration(*written)
			if err != nil || backoff < 0 || backoff > MaxBackoff {
				return Retry{}, fmt.Errorf("%s.backoff must be a duration from 0s to 1h, such as 30s, not %q", field, *written)
			}
			kind.policy.Backoff = &backoff
		}
	}
	return retry, nil
}
