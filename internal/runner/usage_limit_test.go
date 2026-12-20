package runner

import (
	"fmt"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// A step asks to wait for a usage limit by exiting 75. jidoka agent gives the
// limit its agent put in usage.json, and any other step gives retry-at. The
// run keeps a checkpoint at that step, so the job resumes there.
func TestAStepThatHitAUsageLimitSaysWhenToTryAgain(t *testing.T) {
	resets := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for _, test := range []struct {
		name, step string
		want       *runnerv1.UsageLimit
	}{
		{"an agent's limit", fmt.Sprintf(`printf '{"usage_limit":{"harness":"claude","kind":"five_hour","resets_at":%q,"source":"event"}}' > "$JIDOKA_DIR/usage.json"; exit 75`, resets.Format(time.RFC3339)),
			&runnerv1.UsageLimit{Harness: "claude", Kind: "five_hour", ResetsAt: resets, Source: runnerv1.LimitFromEvent}},
		{"a step's retry-at", fmt.Sprintf(`echo %s > "$JIDOKA_DIR/retry-at"; exit 75`, resets.Format(time.RFC3339)),
			&runnerv1.UsageLimit{ResetsAt: resets, Source: runnerv1.LimitFromStep}},
		{"no time", `exit 75`, nil},
		{"a time that is not one", `echo soon > "$JIDOKA_DIR/retry-at"; exit 75`, nil},
		{"a time that has passed", fmt.Sprintf(`echo %s > "$JIDOKA_DIR/retry-at"; exit 75`, past), nil},
		{"another exit", fmt.Sprintf(`echo %s > "$JIDOKA_DIR/retry-at"; exit 1`, resets.Format(time.RFC3339)), nil},
		{"a harness that is no word", fmt.Sprintf(`printf '{"usage_limit":{"harness":"$(rm -rf)","resets_at":%q}}' > "$JIDOKA_DIR/usage.json"; exit 75`, resets.Format(time.RFC3339)), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			bare := initBareRemote(t)
			req := stepsRequest(
				runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)},
				runnerv1.Step{Name: "implement", Run: `echo work > work.txt`},
				runnerv1.Step{Name: "review", Run: test.step},
				runnerv1.Step{Name: "open-pr", Run: `true`},
			)
			res, _ := run(t, req)
			if res.State != StateFailed || res.FailedStep != "review" {
				t.Fatalf("res = %+v", res)
			}
			if res.Checkpoint == nil || res.Checkpoint.FailedStep != "review" {
				t.Fatalf("checkpoint = %+v, want one at review", res.Checkpoint)
			}
			if got, want := res.UsageLimit, test.want; (got == nil) != (want == nil) || got != nil && !(got.ResetsAt.Equal(want.ResetsAt) && got.Harness == want.Harness && got.Kind == want.Kind && got.Source == want.Source) {
				t.Fatalf("limit = %+v, want %+v", got, want)
			}
		})
	}
}
