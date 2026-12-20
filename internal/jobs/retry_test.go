package jobs

import (
	"errors"
	"slices"
	"testing"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// decide returns the effects without the log's append.
func decide(t *testing.T, job Job, event Event, at time.Time) (Job, []Effect) {
	t.Helper()
	next, effects, err := Decide(job, event, at)
	if err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	return next, slices.DeleteFunc(effects, func(effect Effect) bool { _, ok := effect.(Append); return ok })
}

func posts(effects []Effect) []string {
	var bodies []string
	for _, effect := range effects {
		if post, ok := effect.(Post); ok {
			bodies = append(bodies, post.Body)
		}
	}
	return bodies
}

func TestALostRunnerIsRetriedWithBackoffThenTheJobFails(t *testing.T) {
	policy := RetryPolicies{RunnerLost: {Retries: 2, Backoff: 10 * time.Second}}
	lost := RunEnded{Run: "run_1", Status: runs.Interrupted, Retry: policy}
	job := Job{State: Working, ResumeFromStep: "work", ResumeCheckpointRun: "run_0", UpdatedAt: t0}
	for retry, wait := range []time.Duration{10 * time.Second, 20 * time.Second} {
		var effects []Effect
		job, effects = decide(t, job, lost, now)
		if job.State != Working || job.Retried[RunnerLost] != retry+1 || job.RetryAt == nil || !job.RetryAt.Equal(now.Add(wait)) {
			t.Fatalf("after lost runner %d: job = %+v, want working, retry at %s", retry+1, job, now.Add(wait))
		}
		if job.ResumeFromStep != "work" || job.ResumeCheckpointRun != "run_0" {
			t.Fatalf("after lost runner %d: the next run resumes from %q of %q, want work of run_0", retry+1, job.ResumeFromStep, job.ResumeCheckpointRun)
		}
		if len(effects) != 0 {
			t.Fatalf("after lost runner %d: effects = %v, want none: nobody needs to hear of it", retry+1, effects)
		}
	}
	job, effects := decide(t, job, lost, now)
	if job.State != Failed || job.RetryAt != nil {
		t.Fatalf("after the third lost runner: job = %+v, want failed", job)
	}
	if got := posts(effects); !slices.Equal(got, []string{"Stopped after 3 attempts, because the runner was lost each time."}) {
		t.Fatalf("posts = %q", got)
	}
}

func TestAJobWhoseRunnerIsLostWithNoRetriesStopsAtOnce(t *testing.T) {
	_, effects := decide(t, Job{State: Working, UpdatedAt: t0}, RunEnded{Run: "run_1", Status: runs.Interrupted}, now)
	if got := posts(effects); !slices.Equal(got, []string{"Stopped, because the runner was lost."}) {
		t.Fatalf("posts = %q", got)
	}
}

func TestAFailedRunIsRetriedWithBackoffThenTheJobFails(t *testing.T) {
	policy := RetryPolicies{RunFailed: {Retries: 2, Backoff: time.Minute}}
	failed := RunEnded{Run: "run_1", Status: runs.Failed, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Lint failed."}, Retry: policy}
	job := Job{State: Working, UpdatedAt: t0}
	for retry, want := range []struct {
		wait time.Duration
		post string
	}{
		{time.Minute, "Lint failed. Retry 1 of 2 starts in 1m."},
		{2 * time.Minute, "Lint failed. Retry 2 of 2 starts in 2m."},
	} {
		var effects []Effect
		job, effects = decide(t, job, failed, now)
		if job.State != Working || job.Retried[RunFailed] != retry+1 || job.RetryAt == nil || !job.RetryAt.Equal(now.Add(want.wait)) {
			t.Fatalf("after failure %d: job = %+v, want working, retry at %s", retry+1, job, now.Add(want.wait))
		}
		if got := posts(effects); !slices.Equal(got, []string{want.post}) {
			t.Fatalf("after failure %d: posts = %q, want %q", retry+1, got, want.post)
		}
		for _, effect := range effects {
			switch effect.(type) {
			case Notify, Tell, DropCheckpoints:
				t.Fatalf("after failure %d: effects = %v; a retrying job needs nobody and keeps its checkpoints", retry+1, effects)
			}
		}
	}
	job, effects := decide(t, job, failed, now)
	if job.State != Failed || job.RetryAt != nil {
		t.Fatalf("after the third failure: job = %+v, want failed", job)
	}
	if got := posts(effects); !slices.Equal(got, []string{"Lint failed."}) {
		t.Fatalf("posts = %q", got)
	}
	if !slices.Contains(effects, Effect(DropCheckpoints{KeepRun: true})) || !slices.Contains(effects, Effect(Notify{NotifyFailed})) {
		t.Fatalf("effects = %v, want the failed run's checkpoint kept and a person told", effects)
	}
}

// A retry runs the same run again: one that resumed after a gate resumes there
// again, from the same checkpoint, with the same timeout left.
func TestARetryStartsWhereTheFailedRunStarted(t *testing.T) {
	job := Job{State: Working, ResumeFromStep: "implement", ResumeCheckpointRun: "run_1", RemainingTimeoutMillis: millis(60_000), UpdatedAt: t0}
	failed := RunEnded{Run: "run_2", Status: runs.Failed, Reason: "exit status 1", Retry: RetryPolicies{RunFailed: {Retries: 1}}}
	next, effects := decide(t, job, failed, now)
	if next.State != Working || next.ResumeFromStep != "implement" || next.ResumeCheckpointRun != "run_1" || next.RemainingTimeoutMillis == nil || *next.RemainingTimeoutMillis != 60_000 {
		t.Fatalf("job = %+v, want it to resume at implement from run_1 with 60s left", next)
	}
	if got := posts(effects); !slices.Equal(got, []string{"The run ended without a report: exit status 1. Retry 1 of 1 starts now."}) || next.RetryAt != nil {
		t.Fatalf("posts = %q, retry at %v", got, next.RetryAt)
	}
}

func TestATimedOutRunIsRetried(t *testing.T) {
	next, _ := decide(t, Job{State: Working, UpdatedAt: t0}, RunEnded{Run: "run_1", Status: runs.TimedOut, Retry: RetryPolicies{RunFailed: {Retries: 1, Backoff: time.Second}}}, now)
	if next.State != Working || next.Retried[RunFailed] != 1 || next.RetryAt == nil || !next.RetryAt.Equal(now.Add(time.Second)) {
		t.Fatalf("job = %+v", next)
	}
}

// Only a run that failed or timed out retries. These do not retry: a run the
// control plane refused, one that reported a failure, or an automation's at a gate.
func TestOnlyARunThatFailedRetries(t *testing.T) {
	policy := RetryPolicies{RunFailed: {Retries: 2}}
	for name, test := range map[string]struct {
		job   Job
		ended RunEnded
	}{
		"refused": {Job{State: Working}, RunEnded{Status: runs.Failed, Refused: "Jidoka could not load the saved checkpoint for this run.", Retry: policy}},
		"reported failed": {Job{State: Working}, RunEnded{
			Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Cannot do it."}, Retry: policy,
		}},
		"automation at a gate": {Job{State: Working, Automation: true}, RunEnded{Status: runs.Waiting, Gate: &Pause{Step: "approve"}, Retry: policy}},
	} {
		next, _ := decide(t, test.job, test.ended, now)
		if next.State != Failed || next.Retried != (Retries{}) || next.RetryAt != nil {
			t.Errorf("%s: job = %+v, want failed without a retry", name, next)
		}
	}
}

// A person's turn, and PR Steward's, counts lost runners and failed runs from
// zero and starts at once. Only running the job again counts PR Steward's from zero.
func TestAPersonsTurnCountsRetriesFromZero(t *testing.T) {
	retried := Retries{RunnerLost: 2, RunFailed: 1, ChecksFailed: 1}
	waitingToRetry := Job{State: Working, Retried: retried, RetryAt: at(now.Add(time.Minute)), UpdatedAt: t0}
	shipping := Job{State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), Shipping: "watch-1", Retried: retried, UpdatedAt: t0}
	waiting := Job{State: Waiting, Gate: &Gate{Step: "approve"}, Retried: retried, UpdatedAt: t0}
	for _, test := range []struct {
		name   string
		job    Job
		event  Event
		checks int
	}{
		{"reply", waitingToRetry, Reply{By: "ana", Comments: []Comment{{Body: "Try the other API."}}}, 1},
		{"gate approved", waiting, GateApproved{By: "ana", NextStep: "work", CheckpointRun: "run_1"}, 1},
		{"run again", shipping, RunAgain{By: "ana", Touch: TouchRerun}, 0},
		{"steward requeue", shipping, StewardRequeue{Listed: shipping.Generation(), Retry: RetryPolicy{Retries: 2}, Prompt: "Fix it."}, 2},
	} {
		next, _ := decide(t, test.job, test.event, now)
		want := Retries{ChecksFailed: test.checks}
		if next.Retried != want || next.RetryAt != nil {
			t.Errorf("%s: retried = %v, retry at %v; want %v and no wait", test.name, next.Retried, next.RetryAt, want)
		}
	}
}

func TestPRStewardRetriesAfterItsBackoff(t *testing.T) {
	shipping := Job{State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), Shipping: "watch-1", UpdatedAt: t0}
	policy := RetryPolicy{Retries: 2, Backoff: 5 * time.Minute}
	next, _ := decide(t, shipping, StewardRequeue{Listed: shipping.Generation(), Retry: policy, Prompt: "Fix it."}, now)
	if next.State != Working || next.Retried[ChecksFailed] != 1 || next.RetryAt == nil || !next.RetryAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("job = %+v, want working, retry at %s", next, now.Add(5*time.Minute))
	}
	shipping.Retried[ChecksFailed] = 2
	_, _, err := Decide(shipping, StewardRequeue{Listed: shipping.Generation(), Retry: policy, Prompt: "Fix it."}, now)
	if !errors.Is(err, ErrNoChange) {
		t.Fatalf("a third requeue: err = %v, want %v", err, ErrNoChange)
	}
}

func TestARetryWaitsLongerEachTimeUpToAnHour(t *testing.T) {
	for _, test := range []struct {
		policy RetryPolicy
		retry  int
		want   time.Duration
	}{
		{RetryPolicy{Backoff: 10 * time.Second}, 1, 10 * time.Second},
		{RetryPolicy{Backoff: 10 * time.Second}, 2, 20 * time.Second},
		{RetryPolicy{Backoff: 10 * time.Second}, 4, 80 * time.Second},
		{RetryPolicy{Backoff: 40 * time.Minute}, 2, time.Hour},
		{RetryPolicy{Backoff: time.Hour}, 5, time.Hour},
		{RetryPolicy{}, 3, 0},
	} {
		if got := test.policy.Delay(test.retry); got != test.want {
			t.Errorf("%s backoff, retry %d: delay = %s, want %s", test.policy.Backoff, test.retry, got, test.want)
		}
	}
}

// The same change would be held again, so a held push goes to a person at once
// even where failed runs retry. The test records the person who lets it through.
func TestAHeldPushIsNeverRetriedAndAPersonAllowsIt(t *testing.T) {
	policy := RetryPolicies{RunFailed: {Retries: 2, Backoff: time.Minute}}
	held := &PushHeld{Step: "publish", Findings: []string{"a", "b", "c", "d", "e", "f", "g"}}
	job, effects := decide(t, Job{State: Working, UpdatedAt: t0}, RunEnded{Run: "run_1", Status: runs.Failed, PushHeld: held, PatchSaved: true, Retry: policy}, now)
	if job.State != Failed || job.PushHeld != held || job.Retried[RunFailed] != 0 || job.RetryAt != nil {
		t.Fatalf("job = %+v, want failed with the held push and no retry", job)
	}
	if got := posts(effects); !slices.Equal(got, []string{"Push held: a; b; c; d; e; and 2 more. " + PatchSaved}) {
		t.Fatalf("posts = %q", got)
	}

	allow := RunAgain{By: "ana", Touch: TouchRerun, FromStep: "publish", CheckpointRun: "run_1", AllowHeldPush: true}
	for name, refuse := range map[string]struct {
		job  Job
		step string
	}{
		"a job whose push was not held": {Job{State: Failed}, "publish"},
		"another step":                  {job, "review"},
		"the first step":                {job, ""},
	} {
		event := allow
		event.FromStep = refuse.step
		if _, _, err := Decide(refuse.job, event, now); !errors.Is(err, ErrNoHeldPush) {
			t.Errorf("allowing the push of %s: err = %v", name, err)
		}
	}

	allowed, effects, err := Decide(job, allow, now)
	if err != nil || allowed.State != Working || allowed.PushAllowedBy != "ana" || allowed.PushHeld != nil {
		t.Fatalf("job = %+v, %v", allowed, err)
	}
	if body, ok := effects[0].(Append).Body.(eventsv1.RunAgain); !ok || !body.AllowedPush || effects[0].(Append).Actor != "ana" {
		t.Fatalf("log = %+v", effects[0])
	}
	// The forge can still refuse the push. The retry makes the same one.
	retried, _ := decide(t, allowed, RunEnded{Run: "run_2", Status: runs.Failed, Retry: policy}, now)
	if retried.State != Working || retried.PushAllowedBy != "ana" {
		t.Fatalf("after a retry: job = %+v", retried)
	}
	// A run again without a word about the push has it checked again.
	if fresh, _ := decide(t, job, RunAgain{By: "ana", Touch: TouchRerun, FromStep: "publish", CheckpointRun: "run_1"}, now); fresh.PushAllowedBy != "" {
		t.Fatalf("job = %+v", fresh)
	}
}

// A run over budget fails its job, whatever retries its pipeline allows, and
// leaves the retries it counted as they were.
func TestARunOverBudgetIsNeverRetried(t *testing.T) {
	job := Job{State: Working, UpdatedAt: t0}
	over := &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 2_000_000, Spent: 2_100_000, Step: "implement"}
	next, effects := decide(t, job, RunEnded{Run: "run_1", Status: runs.Failed, Retry: policies, OverBudget: over}, now)
	if next.State != Failed || next.OverBudget != over || next.Retried != job.Retried || next.RetryAt != nil {
		t.Fatalf("job = %+v", next)
	}
	want := "Over budget: implement spent 2.1M tokens of the job's 2M tokens. Run again with a higher budget to carry on."
	if got := posts(effects); !slices.Equal(got, []string{want}) {
		t.Fatalf("posts = %q", got)
	}
}

// What a job spends adds up over its retries and PR Steward's runs, and a
// person's turn starts it afresh. A run that ends after a reply keeps the spend
// counted since the reply.
func TestAJobsSpendCountsUntilAPersonsTurn(t *testing.T) {
	spent := func(tokens int64) runnerv1.Spend { return runnerv1.Spend{Tokens: tokens, USD: float64(tokens) / 4} }
	job := Job{State: Working, UpdatedAt: t0}
	job, _ = decide(t, job, RunEnded{Run: "run_1", Status: runs.Failed, Retry: policies, Spent: spent(100)}, now)
	if job.State != Working || job.Spent != spent(100) {
		t.Fatalf("after a retry: %+v", job)
	}
	job, _ = decide(t, job, with(succeeded(runnerv1.OutcomePRReady, "Opened."), func(e *RunEnded) {
		e.PR, e.Spent, e.Handover = openPR, spent(200), &Handover{Watch: "watch-1"}
	}), now)
	job, _ = decide(t, job, StewardRequeue{Listed: job.Generation(), Retry: RetryPolicy{Retries: 1}, Prompt: "Fix the check."}, now)
	job, _ = decide(t, job, RunEnded{Run: "run_3", Status: runs.Failed, Retry: policies, Spent: spent(400)}, now)
	if job.Spent != spent(700) {
		t.Fatalf("after PR Steward's run: spent %+v", job.Spent)
	}

	job, _ = decide(t, job, Reply{By: "ana", Comments: []Comment{{Body: "Keep going."}}}, now)
	if job.Spent != (runnerv1.Spend{}) {
		t.Fatalf("a reply kept spent %+v", job.Spent)
	}
	job, _ = decide(t, job, Reply{By: "ana", Comments: []Comment{{Body: "And the docs."}}}, now)
	job, _ = decide(t, job, succeeded(runnerv1.OutcomeNoChange, "Done."), now)
	job.Spent = spent(50)
	job.Replied = true
	ended, _ := decide(t, job, with(succeeded(runnerv1.OutcomeNoChange, "Done."), func(e *RunEnded) { e.Spent = spent(10) }), now)
	if ended.State != Working || ended.Spent != spent(60) {
		t.Fatalf("a run that ended while a reply waited: %+v", ended)
	}

	raised := &runnerv1.Budget{Tokens: new(int64(4_000_000))}
	failed := Job{State: Failed, Spent: spent(900), UpdatedAt: t0}
	again, _ := decide(t, failed, RunAgain{By: "ana", Touch: TouchRerun, Budget: raised}, now)
	if again.Spent != (runnerv1.Spend{}) || again.Budget != raised {
		t.Fatalf("run again: %+v", again)
	}
	again, _ = decide(t, Job{State: Failed, Budget: raised, UpdatedAt: t0}, RunAgain{By: "ana", Touch: TouchRerun}, now)
	if again.Budget != raised {
		t.Fatalf("a run again with no budget dropped the raised one: %+v", again.Budget)
	}
}
