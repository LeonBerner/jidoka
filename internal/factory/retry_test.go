package factory

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// policy is a retry policy as a test writes it: nil for a field left out.
func policy(retries *int, backoff *time.Duration) RetryPolicy {
	return RetryPolicy{Retries: retries, Backoff: backoff}
}

func retries(n int) *int { return &n }

func duration(d time.Duration) *time.Duration { return &d }

func samePolicy(a, b RetryPolicy) bool {
	sameRetries := a.Retries == nil && b.Retries == nil || a.Retries != nil && b.Retries != nil && *a.Retries == *b.Retries
	sameBackoff := a.Backoff == nil && b.Backoff == nil || a.Backoff != nil && b.Backoff != nil && *a.Backoff == *b.Backoff
	sameWait := a.MaxWait == nil && b.MaxWait == nil || a.MaxWait != nil && b.MaxWait != nil && *a.MaxWait == *b.MaxWait
	return sameRetries && sameBackoff && sameWait
}

func show(p RetryPolicy) string {
	var parts []string
	if p.Retries != nil {
		parts = append(parts, fmt.Sprintf("retries %d", *p.Retries))
	}
	if p.Backoff != nil {
		parts = append(parts, "backoff "+p.Backoff.String())
	}
	if p.MaxWait != nil {
		parts = append(parts, "max_wait "+p.MaxWait.String())
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func checkRetry(t *testing.T, name string, got, want Retry) {
	t.Helper()
	for _, kind := range []struct {
		name      string
		got, want RetryPolicy
	}{
		{"runner_lost", got.RunnerLost, want.RunnerLost},
		{"run_failed", got.RunFailed, want.RunFailed},
		{"checks_failed", got.ChecksFailed, want.ChecksFailed},
		{"review_requested", got.ReviewRequested, want.ReviewRequested},
		{"usage_limit", got.UsageLimit, want.UsageLimit},
	} {
		if !samePolicy(kind.got, kind.want) {
			t.Errorf("%s: retry.%s = %s, want %s", name, kind.name, show(kind.got), show(kind.want))
		}
	}
}

func TestAPipelineSaysHowItsJobsRetry(t *testing.T) {
	files := validFactory()
	files["pipelines/default.yaml"] = defaultPipeline + `retry:
  runner_lost: { retries: 1, backoff: 30s }
  run_failed: { retries: 2, backoff: 1m }
  checks_failed: { retries: 0, backoff: 0s }
  review_requested: { retries: 4, backoff: 5m }
  usage_limit: { retries: 2, max_wait: 72h }
`
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	checkRetry(t, "default", loaded.Pipelines["default"].Retry, Retry{
		RunnerLost:      policy(retries(1), duration(30*time.Second)),
		RunFailed:       policy(retries(2), duration(time.Minute)),
		ChecksFailed:    policy(retries(0), duration(0)),
		ReviewRequested: policy(retries(4), duration(5*time.Minute)),
		UsageLimit:      RetryPolicy{Retries: retries(2), MaxWait: duration(72 * time.Hour)},
	})
}

// What a pipeline leaves out is nil, so the engine uses its default.
func TestWhatAPipelineLeavesOutTakesTheDefault(t *testing.T) {
	files := validFactory()
	files["pipelines/quiet.yaml"] = "description: Quiet.\nsteps:\n  - name: only\n    run: \"true\"\n"
	files["pipelines/partial.yaml"] = "description: Partial.\nretry:\n  run_failed:\n    retries: 1\nsteps:\n  - name: only\n    run: \"true\"\n"
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	checkRetry(t, "quiet", loaded.Pipelines["quiet"].Retry, Retry{})
	checkRetry(t, "partial", loaded.Pipelines["partial"].Retry, Retry{RunFailed: policy(retries(1), nil)})
}

func TestAPipelineInheritsHowItsBaseRetries(t *testing.T) {
	files := validFactory()
	files["pipelines/default.yaml"] = defaultPipeline + `retry:
  runner_lost: { retries: 1, backoff: 30s }
  run_failed: { retries: 2, backoff: 1m }
  usage_limit: { retries: 1, max_wait: 12h }
`
	files["pipelines/patient.yaml"] = `extends: default
retry:
  run_failed: { backoff: 10m }
  checks_failed: { retries: 3 }
  usage_limit: { max_wait: 168h }
`
	files["pipelines/same.yaml"] = "extends: default\n"
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	checkRetry(t, "patient", loaded.Pipelines["patient"].Retry, Retry{
		RunnerLost:   policy(retries(1), duration(30*time.Second)),
		RunFailed:    policy(retries(2), duration(10*time.Minute)),
		ChecksFailed: policy(retries(3), nil),
		UsageLimit:   RetryPolicy{Retries: retries(1), MaxWait: duration(168 * time.Hour)},
	})
	checkRetry(t, "same", loaded.Pipelines["same"].Retry, loaded.Pipelines["default"].Retry)
}
