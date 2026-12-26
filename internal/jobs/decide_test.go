package jobs

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runs"
)

var update = flag.Bool("update", false, "rewrite testdata/decide.golden from Decide")

var (
	t0  = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	now = t0.Add(2 * time.Hour)
)

func at(t time.Time) *time.Time { return &t }

func millis(n int64) *int64 { return &n }

var jobIn = []struct {
	name string
	job  Job
}{
	{"working", Job{State: Working, UpdatedAt: t0}},
	{"working (automation)", Job{State: Working, Automation: true, UpdatedAt: t0}},
	{"working (retries used up)", Job{
		State: Working, Retried: Retries{RunnerLost: 2, RunFailed: 2}, RetryAt: at(t0.Add(time.Hour)), HoldsPlace: true, UpdatedAt: t0,
	}},
	{"working (replied)", Job{State: Working, Replied: true, Retried: Retries{RunnerLost: 2, RunFailed: 2}, HoldsPlace: true, UpdatedAt: t0}},
	{"working (replied, merge gate run next)", Job{
		State: Working, Replied: true, MergeGateHead: "abc123", PRNumber: 7, PROpenedAt: at(t0), HoldsPlace: true, UpdatedAt: t0,
	}},
	{"waiting", Job{
		State:                  Waiting,
		Gate:                   &Gate{Run: "run_1", Step: "approve", Message: "Check the plan.", WaitingSince: at(t0), TimeoutAt: at(t0.Add(time.Hour))},
		RemainingTimeoutMillis: millis(600_000),
		ResumeCheckpointRun:    "",
		HoldsPlace:             true,
		UpdatedAt:              t0,
	}},
	{"pr_ready", Job{
		State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0),
		Shipping: "watch-1", MergeGateDecision: "approve", MergeGateRisk: "low", MergeGateReason: "small",
		Retried:   Retries{ChecksFailed: 1},
		UpdatedAt: t0,
	}},
	{"pr_ready (verdict allows)", Job{
		State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), Shipping: "watch-1",
		MergeGateDecision: "approve", MergeGateRisk: "low", MergeGateReason: "small", MergeGateAt: at(t0), UpdatedAt: t0,
	}},
	{"pr_ready (verdict holds)", Job{
		State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), Shipping: "watch-1",
		MergeGateDecision: "human_review", MergeGateRisk: "high", MergeGateReason: "migration", MergeGateAt: at(t0), UpdatedAt: t0,
	}},
	{"pr_ready (merge awaits another job)", Job{
		State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), Shipping: "watch-1",
		MergeGateDecision: "approve", MergeGateRisk: "low", MergeGateReason: "small", AwaitsMerge: "j_parent", UpdatedAt: t0,
	}},
	{"pr_ready (merge sent)", Job{
		State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0),
		MergeGateDecision: "human_review", MergeGateRisk: "high", MergeGateReason: "migration", MergeGateAt: at(t0),
		SentMerge: &SentMerge{By: "ana", User: "u-ana", Head: "abc123"}, UpdatedAt: t0,
	}},
	{"done", Job{State: Done, PRNumber: 7, PRState: PRMerged, PRStateAt: at(t0), PROpenedAt: at(t0), MergedAt: at(t0), UpdatedAt: t0}},
	{"failed", Job{State: Failed, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), UpdatedAt: t0}},
	{"failed (over budget)", Job{
		State: Failed, Spent: runs.Spend{Tokens: 2_100_000, USD: 3}, Budget: &runnerv1.Budget{Tokens: new(int64(2_000_000))},
		OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 2_000_000, Spent: 2_100_000, Step: "implement"},
		UpdatedAt:  t0,
	}},
	{"failed (push held)", Job{State: Failed, PushHeld: &PushHeld{Step: "publish", Findings: []string{"changes protected path go.mod"}}, UpdatedAt: t0}},
	{"working (push allowed)", Job{State: Working, ResumeFromStep: "publish", ResumeCheckpointRun: "run_1", PushAllowedBy: "ana", PushAllowed: []string{"changes protected path go.mod"}, UpdatedAt: t0}},
	{"cancelled", Job{State: Cancelled, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), UpdatedAt: t0}},
	// A traced job owes spans (ADR 0011). The rows above, which have no trace ID, owe none.
	{"working (traced)", Job{State: Working, TraceID: traceID, UpdatedAt: t0}},
	{"pr_ready (traced)", Job{
		State: PRReady, TraceID: traceID, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), Shipping: "watch-1", UpdatedAt: t0,
	}},
	{"failed (traced)", Job{State: Failed, TraceID: traceID, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), PROpenedAt: at(t0), UpdatedAt: t0}},
}

const traceID = "0102030405060708090a0b0c0d0e0f10"

var policies = RetryPolicies{
	RunnerLost: {Retries: 2, Backoff: 10 * time.Second},
	RunFailed:  {Retries: 2, Backoff: time.Minute},
	UsageLimit: {Retries: 3, MaxWait: 24 * time.Hour},
}

func succeeded(outcome, summary string) RunEnded {
	return RunEnded{Run: "run_2", Status: runs.Succeeded, Ending: Ending{Report: &runnerv1.Report{Outcome: outcome, Summary: summary}, Retry: policies}}
}

func with(e RunEnded, change func(*RunEnded)) RunEnded {
	change(&e)
	return e
}

var openPR = &PR{Number: 7, OpenedAt: t0}

var events = []struct {
	name  string
	event func(Job) Event
}{
	{"run started", func(Job) Event { return RunStarted{Run: "run_1"} }},
	{"run ended: runner lost", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Interrupted, Ending: Ending{Retry: policies}}
	}},
	{"run ended: waiting at a gate with a timeout", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Waiting, Ending: Ending{Gate: &Pause{Step: "approve", Message: "Check the plan.", Details: "plan.md", Timeout: time.Hour}, TimeoutLeft: millis(300_000)}}
	}},
	{"run ended: waiting at a gate without a timeout", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Waiting, Ending: Ending{Gate: &Pause{Step: "approve"}}}
	}},
	{"run ended: pull request ready and open", func(Job) Event {
		return with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.PRLink = openPR, "https://forge.test/pr/7"
			e.Handover = &Handover{Watch: "watch-2", MergeGate: &MergeGate{Decision: "approve", Risk: "low", Reason: "small"}}
		})
	}},
	{"run ended: pull request for the merge gate run", func(Job) Event {
		return with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.PRLink, e.MergeGateHead = openPR, "https://forge.test/pr/7", "abc123"
		})
	}},
	{"run ended: pull request ready but none open", func(Job) Event {
		return succeeded(runnerv1.OutcomePRReady, "Opened a fix.")
	}},
	{"run ended: no change", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeNoChange, "Nothing to do."), func(e *RunEnded) { e.Spent = runs.Spend{Tokens: 1000, USD: 0.25} })
	}},
	{"run ended: no change, pull request left open", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeNoChange, "Left it for review."), func(e *RunEnded) { e.PR = openPR })
	}},
	{"run ended: no change, pull request merged", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeNoChange, "Merged it."), func(e *RunEnded) {
			e.PR = &PR{Number: 7, Merged: true, OpenedAt: t0, ChangedAt: t0.Add(time.Hour)}
			e.Reviews = &Reviews{Count: 1, First: at(t0.Add(30 * time.Minute))}
			e.StepTriggers, e.MergeTriggers = true, true
		})
	}},
	{"run ended: reported failed, patch saved", func(Job) Event {
		return with(succeeded(runnerv1.OutcomeFailed, "Tests fail"), func(e *RunEnded) { e.PatchSaved = true })
	}},
	{"run ended: no report", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Succeeded, Ending: Ending{Reason: "result.json is missing", Retry: policies}}
	}},
	{"run ended: step failed", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Lint failed."}, Retry: policies}}
	}},
	{"run ended: push held, patch saved", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Reason: "step publish: exit status 1", PatchSaved: true, Retry: policies, PushHeld: &PushHeld{Step: "publish", Findings: []string{"changes protected path go.mod"}}}}
	}},
	{"run ended: usage limit", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Reason: "step review: exit status 75", Retry: policies, TimeoutLeft: millis(300_000), UsageLimit: &Limit{Harness: "Claude Code", ResetsAt: now.Add(3 * time.Hour)}, FailedStep: "review", Checkpoint: true}}
	}},
	{"run ended: timed out", func(Job) Event { return RunEnded{Run: "run_2", Status: runs.TimedOut, Ending: Ending{Retry: policies}} }},
	{"run ended: over its step's budget", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Reason: "step implement: over budget", Retry: policies, Spent: runs.Spend{Tokens: 600_000, USD: 1.5}, OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeStep, Unit: runnerv1.UnitTokens, Limit: 500_000, Spent: 600_000, Step: "implement"}}}
	}},
	{"run ended: over the job's budget", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Reason: "step implement: over budget", Retry: policies, Spent: runs.Spend{Tokens: 900, USD: 2.5}, OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitUSD, Limit: 2, Spent: 2.5, Step: "implement"}}}
	}},
	{"run ended: refused, budget spent", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Refused: "Over budget.", Retry: policies, OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 2_000_000, Spent: 2_100_000}}}
	}},
	{"run ended: refused", func(Job) Event {
		return RunEnded{Run: "run_2", Status: runs.Failed, Ending: Ending{Refused: "Tsune could not load the saved checkpoint for this run.", Retry: policies}}
	}},
	{"cannot run", func(Job) Event { return CannotRun{Reason: `Pipeline "fix" is not in the factory.`} }},
	{"queue timed out", func(Job) Event {
		return QueueTimedOut{Run: "run_2", Timeout: 30 * time.Minute, Reason: "no online runner has label gpu"}
	}},
	{"reply", func(Job) Event {
		return Reply{By: "ana", Comments: []Comment{{Body: "Also fix the docs."}}}
	}},
	{"reply, still busy", func(Job) Event {
		return Reply{By: "ana", Comments: []Comment{{Body: "Also fix the docs."}}, Busy: true}
	}},
	{"gate approved", func(Job) Event {
		return GateApproved{By: "ana", Reason: "looks right", NextStep: "implement", CheckpointRun: "run_1"}
	}},
	{"gate approved, no checkpoint", func(Job) Event {
		return GateApproved{By: "ana", NextStep: "implement"}
	}},
	{"gate approved, by someone who read it", func(Job) Event {
		return GateApproved{By: "ana", Reason: "looks right", NextStep: "implement", CheckpointRun: "run_1", ReadRun: "run_1"}
	}},
	{"gate approved, by someone who read another run's gate", func(Job) Event {
		return GateApproved{By: "ana", Reason: "looks right", NextStep: "implement", CheckpointRun: "run_1", ReadRun: "run_0"}
	}},
	{"gate denied", func(Job) Event { return GateDenied{By: "ana", Reason: "wrong plan"} }},
	{"gate denied, by someone who read it", func(Job) Event {
		return GateDenied{By: "ana", Reason: "wrong plan", ReadRun: "run_1"}
	}},
	{"gate denied, by someone who read another run's gate", func(Job) Event {
		return GateDenied{By: "ana", Reason: "wrong plan", ReadRun: "run_0"}
	}},
	{"gate sent back", func(Job) Event {
		return GateSentBack{By: "ana", Message: "Use the helper.", ToStep: "implement", CheckpointRun: "run_1", Comments: []LineComment{
			{Commit: "1a2b3c4d5e6f7a8b9c0d", Path: "app/main.go", Line: 12, Code: "\treturn err", Body: "Wrap the error."},
			{Path: "app/util.go", Line: 3, Old: true, Code: "func old() {}", Body: "Keep this."},
		}}
	}},
	{"gate sent back, no message", func(Job) Event {
		return GateSentBack{By: "ana", ToStep: "implement", CheckpointRun: "run_1", Comments: []LineComment{{Path: "main.go", Line: 1, Code: "x", Body: "Rename it."}}}
	}},
	{"gate sent back, no checkpoint", func(Job) Event {
		return GateSentBack{By: "ana", Message: "Use the helper.", ToStep: "implement"}
	}},
	{"gate timed out", func(Job) Event { return GateTimedOut{} }},
	{"cancel", func(Job) Event { return Cancel{By: "ana"} }},
	{"run again", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, Comments: []Comment{{Body: "Run the job again."}}}
	}},
	{"run again from a step", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, Comments: []Comment{{Body: "Retry from step test."}}, FromStep: "test", CheckpointRun: "run_1"}
	}},
	{"run again from a step, no checkpoint", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, FromStep: "test"}
	}},
	{"run again from a step, allowing the held push", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, FromStep: "publish", CheckpointRun: "run_1", AllowHeldPush: true}
	}},
	{"run again from another step, allowing the held push", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, FromStep: "test", CheckpointRun: "run_1", AllowHeldPush: true}
	}},
	{"run again from a step with a higher budget", func(Job) Event {
		return RunAgain{By: "ana", Touch: TouchRerun, FromStep: "implement", CheckpointRun: "run_1", Budget: &runnerv1.Budget{Tokens: new(int64(4_000_000))}}
	}},
	{"run again, still busy", func(Job) Event { return RunAgain{By: "ana", Touch: TouchRerun, Busy: true} }},
	{"pull request seen open", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 8, State: PROpen, At: now, OpenedAt: t0.Add(time.Minute)}
	}},
	{"pull request seen merged", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 7, State: PRMerged, At: now, Reviews: &Reviews{Count: 2}, MergeTriggers: true}
	}},
	{"pull request seen merged, with no person's commit", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 7, State: PRMerged, At: now, PeopleCommits: new(0)}
	}},
	{"pull request seen merged, with a person's commit", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 7, State: PRMerged, At: now, PeopleCommits: new(1)}
	}},
	{"pull request seen closed", func(j Job) Event {
		return PRSeen{Listed: j.Generation(), Number: 7, State: PRClosed, At: now}
	}},
	{"pull request seen, job changed since listed", func(j Job) Event {
		return PRSeen{Listed: Generation{State: j.State, PRStateAt: at(t0.Add(time.Minute))}, Number: 7, State: PRMerged, At: now}
	}},
	{"checks seen merged", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Merged: true, At: now, Message: "Merged.", MergeTriggers: true}
	}},
	{"checks seen failed", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Failed: true, At: now, Message: "Check test failed."}
	}},
	{"checks seen still running", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Watch: "watch-2"}
	}},
	{"checks seen unchanged", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Watch: j.Shipping, Awaits: j.AwaitsMerge}
	}},
	{"checks seen passed, merge awaits another job", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Watch: j.Shipping, Awaits: "j_parent", Message: "Checks passed. The merge waits for job j_parent."}
	}},
	{"checks seen, the awaited job merged", func(j Job) Event {
		return ChecksSeen{Listed: j.Generation(), Watch: j.Shipping}
	}},
	{"steward requeue", func(j Job) Event {
		return StewardRequeue{Listed: j.Generation(), Retry: RetryPolicy{Retries: 2, Backoff: 5 * time.Minute}, Prompt: "Fix the failing check."}
	}},
	{"steward requeue, retries used up", func(j Job) Event {
		return StewardRequeue{Listed: j.Generation(), Retry: RetryPolicy{Retries: 1}, Prompt: "Fix the failing check."}
	}},
	{"pull request comments, a person's fix", func(j Job) Event {
		return PRComments{Listed: j.Generation(), CommentBatch: CommentBatch{Through: now, Act: PRFix, By: "ana", Notes: []Note{{By: "ana", Comment: Comment{Body: "Rename it.", Key: "pr-comment:c1"}}}, Findings: "A bot found this.", Answer: "Working on it."}}
	}},
	{"pull request comments, a person's stop", func(j Job) Event {
		return PRComments{Listed: j.Generation(), CommentBatch: CommentBatch{Through: now, Act: PRStop, By: "ana", Notes: []Note{{By: "ana", Comment: Comment{Body: "/tsune stop"}}}, Answer: "Stopped."}}
	}},
	{"pull request comments, a person's retry", func(j Job) Event {
		return PRComments{Listed: j.Generation(), CommentBatch: CommentBatch{Through: now, Act: PRRetry, By: "ana", Answer: "Running again."}}
	}},
	{"pull request comments, a person's retry while a run is going", func(j Job) Event {
		return PRComments{Listed: j.Generation(), Busy: true, CommentBatch: CommentBatch{Through: now, Act: PRRetry, By: "ana"}}
	}},
	{"pull request comments, a bot's fix", func(j Job) Event {
		return PRComments{Listed: j.Generation(), CommentBatch: CommentBatch{Through: now, Act: PRFix, By: "lint[bot]", Bot: true, Findings: "A bot found this.", Answer: "Working on it.", Retry: RetryPolicy{Retries: 2, Backoff: time.Minute}}}
	}},
	{"pull request comments, a bot's fix with its retries used up", func(j Job) Event {
		return PRComments{Listed: j.Generation(), CommentBatch: CommentBatch{Through: now, Act: PRFix, By: "lint[bot]", Bot: true, Findings: "A bot found this.", Answer: "Working on it."}}
	}},
	{"merged by a person", func(Job) Event { return Merged{By: "ana", User: "u-ana", Number: 7, Head: "abc123"} }},
	{"merged by a person, another pull request", func(Job) Event { return Merged{By: "ana", User: "u-ana", Number: 8, Head: "abc123"} }},
	{"merge sent", func(Job) Event { return MergeSent{By: "ana", User: "u-ana", Number: 7, Head: "abc123"} }},
	{"merge sent, another pull request", func(Job) Event { return MergeSent{By: "ana", User: "u-ana", Number: 8, Head: "abc123"} }},
}

func TestDecideMatchesTheGoldenTable(t *testing.T) {
	got := table()
	path := "testdata/decide.golden"
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/jobs -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Decide no longer matches %s. If the change is intended, run go test ./internal/jobs -update and review the diff.\n%s", path, firstDifference(got, want))
	}
}

func TestEveryAcceptedEventAppendsExactlyOneLogEntryFirst(t *testing.T) {
	for _, in := range jobIn {
		for _, e := range events {
			_, effects, err := Decide(in.job, e.event(in.job), now)
			appends := 0
			for _, effect := range effects {
				if _, ok := effect.(Append); ok {
					appends++
				}
			}
			if err != nil {
				if appends != 0 {
					t.Errorf("%s | %s is illegal but returned %d appends", in.name, e.name, appends)
				}
				continue
			}
			if _, first := effects[0].(Append); !first || appends != 1 {
				t.Errorf("%s | %s returned %d appends, first = %v, want exactly one, first", in.name, e.name, appends, first)
			}
		}
	}
}

func TestOnlyATracedJobOwesSpans(t *testing.T) {
	for _, in := range jobIn {
		for _, e := range events {
			event := e.event(in.job)
			next, effects, err := Decide(in.job, event, now)
			if err != nil {
				continue
			}
			var wantRun, wantJob bool
			if ended, ok := event.(RunEnded); ok && in.job.TraceID != "" {
				wantRun = ended.Run != ""
			}
			wantJob = in.job.TraceID != "" && next.State != in.job.State && (next.State == Done || next.State == Failed || next.State == Cancelled)
			var gotRun, gotJob int
			for _, effect := range effects {
				if trace, ok := effect.(Trace); ok {
					if trace.Run != "" {
						gotRun++
					} else {
						gotJob++
					}
				}
			}
			if gotRun != btoi(wantRun) || gotJob != btoi(wantJob) {
				t.Errorf("%s | %s: %d run traces and %d job traces, want %d and %d", in.name, e.name, gotRun, gotJob, btoi(wantRun), btoi(wantJob))
			}
		}
	}
}

func TestAnEvalJobMovesAlikeAndReachesNothingOutside(t *testing.T) {
	outsideEffect := func(effect Effect) bool {
		switch effect.(type) {
		case StartLinked, Notify, Tell, PRComment:
			return true
		}
		return false
	}
	withoutAppend := func(effects []Effect) []Effect {
		return slices.DeleteFunc(slices.Clone(effects), func(effect Effect) bool { _, ok := effect.(Append); return ok })
	}
	outside, handedOver := 0, 0
	for _, in := range jobIn {
		eval := in.job
		eval.Eval = true
		for _, e := range events {
			want, wantEffects, wantErr := Decide(in.job, e.event(in.job), now)
			got, gotEffects, gotErr := Decide(eval, e.event(eval), now)
			if (wantErr == nil) != (gotErr == nil) {
				t.Errorf("%s | %s: eval error = %v, job error = %v", in.name, e.name, gotErr, wantErr)
				continue
			}
			if wantErr != nil {
				continue
			}
			got.Eval = false
			// An eval job never starts waiting to merge, so only a job with no wait yet says
			// something about it.
			if in.job.Shipping == "" {
				if got.Shipping != "" {
					t.Errorf("%s | %s: eval job waits to merge: %q", in.name, e.name, got.Shipping)
				}
				if want.Shipping != "" {
					handedOver++
				}
			}
			got.Shipping = want.Shipping
			// Nor does its verdict wait for an answer, since no person gives one.
			if in.job.MergeGateAt == nil && got.MergeGateAt != nil {
				t.Errorf("%s | %s: an eval job's verdict waits for an answer", in.name, e.name)
			}
			got.MergeGateAt = want.MergeGateAt
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s | %s: eval job became %+v, job became %+v", in.name, e.name, got, want)
			}
			kept := slices.DeleteFunc(withoutAppend(wantEffects), outsideEffect)
			outside += len(withoutAppend(wantEffects)) - len(kept)
			if !reflect.DeepEqual(withoutAppend(gotEffects), kept) {
				t.Errorf("%s | %s: eval effects = %v, want %v", in.name, e.name, gotEffects, kept)
			}
		}
	}
	if outside == 0 || handedOver == 0 {
		t.Fatal("no move in the table reaches outside or waits to merge, so the test proves nothing")
	}
}

func TestARunOutOfTurnOwesOnlyItsSubtree(t *testing.T) {
	for _, in := range jobIn {
		var want []Effect
		if in.job.TraceID != "" {
			want = []Effect{Trace{Run: "run_9"}}
		}
		if got := OutOfTurn(in.job, "run_9"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: effects = %v, want %v", in.name, got, want)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestTheRunSubtreeIsSentBeforeTheJobSpan(t *testing.T) {
	_, effects, err := Decide(Job{State: Working, TraceID: traceID, UpdatedAt: t0}, RunEnded{Run: "run_9", Status: runs.Failed}, now)
	if err != nil {
		t.Fatal(err)
	}
	var traced []Effect
	for _, effect := range effects {
		if trace, ok := effect.(Trace); ok {
			traced = append(traced, trace)
		}
	}
	if len(traced) != 2 || traced[0] != (Trace{Run: "run_9"}) || traced[1] != (Trace{}) {
		t.Errorf("traces = %v, want the run, then the job", traced)
	}
}

func table() []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "# Every job state against every event, from Decide. Rewrite with -update.\n")
	fmt.Fprintf(&out, "# now = %s\n", now.Format(time.RFC3339))
	for _, in := range jobIn {
		fmt.Fprintf(&out, "\n## %s\n", in.name)
		for _, e := range events {
			next, effects, err := Decide(in.job, e.event(in.job), now)
			fmt.Fprintf(&out, "%s | %s | ", in.name, e.name)
			var illegal *IllegalError
			if errors.As(err, &illegal) {
				fmt.Fprintf(&out, "illegal: %v\n", illegal.Reason)
				continue
			}
			fmt.Fprintf(&out, "-> %s\n", next.State)
			for _, line := range diff(in.job, next) {
				fmt.Fprintf(&out, "    set %s\n", line)
			}
			for _, effect := range effects {
				fmt.Fprintf(&out, "    do  %s\n", effect)
			}
		}
	}
	return out.Bytes()
}

func diff(before, after Job) []string {
	var lines []string
	b, a := reflect.ValueOf(before), reflect.ValueOf(after)
	for i := range b.NumField() {
		name := b.Type().Field(i).Name
		if name == "State" {
			continue
		}
		if !reflect.DeepEqual(b.Field(i).Interface(), a.Field(i).Interface()) {
			lines = append(lines, fmt.Sprintf("%s = %s", name, show(a.Field(i))))
		}
	}
	return lines
}

func show(v reflect.Value) string {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "nil"
		}
		v = v.Elem()
	}
	switch value := v.Interface().(type) {
	case time.Time:
		return value.Format(time.RFC3339)
	case Gate:
		var parts []string
		for i := range v.NumField() {
			if field := v.Field(i); !field.IsZero() {
				parts = append(parts, v.Type().Field(i).Name+":"+show(field))
			}
		}
		return "{" + strings.Join(parts, " ") + "}"
	case Retries:
		var parts []string
		for failure, count := range value {
			if count > 0 {
				parts = append(parts, fmt.Sprintf("%s:%d", failureNames[failure], count))
			}
		}
		return "{" + strings.Join(parts, " ") + "}"
	case runnerv1.Budget:
		return fmt.Sprintf("%q", value.String())
	case Reviews:
		first := "nil"
		if value.First != nil {
			first = value.First.Format(time.RFC3339)
		}
		return fmt.Sprintf("{Count:%d First:%s}", value.Count, first)
	}
	return fmt.Sprintf("%q", fmt.Sprint(v.Interface()))
}

var failureNames = [failures]string{RunnerLost: "runner_lost", RunFailed: "run_failed", ChecksFailed: "checks_failed", UsageLimit: "usage_limit"}

func firstDifference(got, want []byte) string {
	gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			return fmt.Sprintf("line %d:\n  got:  %s\n  want: %s", i+1, g, w)
		}
	}
	return ""
}
