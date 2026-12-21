package factory

import (
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
)

const MaxRetries = config.MaxStewardRetries

const MaxBackoff = time.Hour

const MaxUsageLimitWait = 7 * 24 * time.Hour

// A nil field in Retry takes the engine's default.
type Retry struct {
	RunnerLost RetryPolicy
	RunFailed  RetryPolicy
	// ChecksFailed covers a conflict with the base branch too. Its retries
	// default to github.steward_retries.
	ChecksFailed    RetryPolicy
	ReviewRequested RetryPolicy
	// UsageLimit has a MaxWait, not a Backoff.
	UsageLimit RetryPolicy
}

type RetryPolicy struct {
	Retries *int
	Backoff *time.Duration
	MaxWait *time.Duration
}

func (r Retry) over(base Retry) Retry {
	return Retry{
		RunnerLost:      r.RunnerLost.over(base.RunnerLost),
		RunFailed:       r.RunFailed.over(base.RunFailed),
		ChecksFailed:    r.ChecksFailed.over(base.ChecksFailed),
		ReviewRequested: r.ReviewRequested.over(base.ReviewRequested),
		UsageLimit:      r.UsageLimit.over(base.UsageLimit),
	}
}

func (p RetryPolicy) over(base RetryPolicy) RetryPolicy {
	if p.Retries == nil {
		p.Retries = base.Retries
	}
	if p.Backoff == nil {
		p.Backoff = base.Backoff
	}
	if p.MaxWait == nil {
		p.MaxWait = base.MaxWait
	}
	return p
}

type retryYAML struct {
	RunnerLost      retryPolicyYAML `yaml:"runner_lost"`
	RunFailed       retryPolicyYAML `yaml:"run_failed"`
	ChecksFailed    retryPolicyYAML `yaml:"checks_failed"`
	ReviewRequested retryPolicyYAML `yaml:"review_requested"`
	UsageLimit      usageLimitYAML  `yaml:"usage_limit"`
}

type retryPolicyYAML struct {
	Retries *int    `yaml:"retries"`
	Backoff *string `yaml:"backoff"`
}

type usageLimitYAML struct {
	Retries *int    `yaml:"retries"`
	MaxWait *string `yaml:"max_wait"`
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
	if retries := written.UsageLimit.Retries; retries != nil {
		if *retries < 0 || *retries > MaxRetries {
			return Retry{}, fmt.Errorf("retry.usage_limit.retries must be from 0 to %d, not %d", MaxRetries, *retries)
		}
		retry.UsageLimit.Retries = retries
	}
	if written := written.UsageLimit.MaxWait; written != nil {
		wait, err := time.ParseDuration(*written)
		if err != nil || wait <= 0 || wait > MaxUsageLimitWait {
			return Retry{}, fmt.Errorf("retry.usage_limit.max_wait must be a duration from 1s to 168h, such as 24h, not %q", *written)
		}
		retry.UsageLimit.MaxWait = &wait
	}
	return retry, nil
}
