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

func backoff(d time.Duration) *time.Duration { return &d }

func samePolicy(a, b RetryPolicy) bool {
	sameRetries := a.Retries == nil && b.Retries == nil || a.Retries != nil && b.Retries != nil && *a.Retries == *b.Retries
	sameBackoff := a.Backoff == nil && b.Backoff == nil || a.Backoff != nil && b.Backoff != nil && *a.Backoff == *b.Backoff
	return sameRetries && sameBackoff
}

func show(p RetryPolicy) string {
	var parts []string
	if p.Retries != nil {
		parts = append(parts, fmt.Sprintf("retries %d", *p.Retries))
	}
	if p.Backoff != nil {
		parts = append(parts, "backoff "+p.Backoff.String())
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
`
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	checkRetry(t, "default", loaded.Pipelines["default"].Retry, Retry{
		RunnerLost:   policy(retries(1), backoff(30*time.Second)),
		RunFailed:    policy(retries(2), backoff(time.Minute)),
		ChecksFailed: policy(retries(0), backoff(0)),
	})
}

// What a pipeline leaves out is nil, so the engine uses its default: two
// retries after a lost runner, none after a failed run, and
// github.steward_retries for checks that fail.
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

// A pipeline that extends another inherits each field of its retry: block it
// leaves out, and replaces each it sets.
func TestAPipelineInheritsHowItsBaseRetries(t *testing.T) {
	files := validFactory()
	files["pipelines/default.yaml"] = defaultPipeline + `retry:
  runner_lost: { retries: 1, backoff: 30s }
  run_failed: { retries: 2, backoff: 1m }
`
	files["pipelines/patient.yaml"] = `extends: default
retry:
  run_failed: { backoff: 10m }
  checks_failed: { retries: 3 }
`
	files["pipelines/same.yaml"] = "extends: default\n"
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	checkRetry(t, "patient", loaded.Pipelines["patient"].Retry, Retry{
		RunnerLost:   policy(retries(1), backoff(30*time.Second)),
		RunFailed:    policy(retries(2), backoff(10*time.Minute)),
		ChecksFailed: policy(retries(3), nil),
	})
	checkRetry(t, "same", loaded.Pipelines["same"].Retry, loaded.Pipelines["default"].Retry)
}

func TestARetryBlockOutOfBoundsFailsTheLoad(t *testing.T) {
	for _, test := range []struct{ retry, want string }{
		{"run_failed: { retries: 6 }", "retry.run_failed.retries must be from 0 to 5, not 6"},
		{"runner_lost: { retries: -1 }", "retry.runner_lost.retries must be from 0 to 5, not -1"},
		{"checks_failed: { backoff: 2h }", `retry.checks_failed.backoff must be a duration from 0s to 1h, such as 30s, not "2h"`},
		{"run_failed: { backoff: -1s }", `retry.run_failed.backoff must be a duration from 0s to 1h, such as 30s, not "-1s"`},
		{"run_failed: { backoff: soon }", `retry.run_failed.backoff must be a duration from 0s to 1h, such as 30s, not "soon"`},
		{"run_failed: { attempts: 2 }", "attempts"},
		{"timed_out: { retries: 1 }", "timed_out"},
	} {
		files := validFactory()
		files["pipelines/default.yaml"] = defaultPipeline + "retry:\n  " + test.retry + "\n"
		_, err := Load(writeFiles(t, files))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: err = %v, want one that says %q", test.retry, err, test.want)
		}
		if _, sourced := FromSources(files); sourced == nil || sourced.Error() != err.Error() {
			t.Errorf("%s: FromSources says %v, Load says %v", test.retry, sourced, err)
		}
	}
}
