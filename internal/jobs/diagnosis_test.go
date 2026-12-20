package jobs

import (
	"slices"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

var testFixing = &FixingCheck{Check: "ci / test", Link: "https://ci/1", Watch: `{"head":"sha1"}`}

// fixingJob is a job PR Steward sent to fix a failed check, with its fix run going.
func fixingJob(t *testing.T) Job {
	t.Helper()
	shipping := Job{State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), Shipping: "watch-1", UpdatedAt: t0}
	next, effects := decide(t, shipping, StewardRequeue{Listed: shipping.Generation(), Retry: RetryPolicy{Retries: 1}, Prompt: "Fix it.", Check: testFixing}, now)
	if next.State != Working || next.FixingCheck != testFixing || len(effects) == 0 {
		t.Fatalf("job = %+v, effects %v", next, effects)
	}
	return next
}

var fixedPR = &PR{Number: 7}

func TestAFlakyDiagnosisSendsTheJobBackToItsPullRequestWithNothingMerged(t *testing.T) {
	job := fixingJob(t)
	ended := RunEnded{
		Run: "run_2", Status: runs.Succeeded, PR: fixedPR, MergeGateHead: "sha1",
		Report:    &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Check \"ci / test\": flaky."},
		Diagnosis: &Diagnosis{Cause: runnerv1.CauseFlaky, Watch: `{"head":"sha1","rerun":{"check":"ci / test"}}`, Message: "PR Steward: check looks flaky."},
	}
	next, effects := decide(t, job, ended, now)
	if next.State != PRReady || next.Shipping != ended.Diagnosis.Watch || next.MergeGateHead != "" || next.FixingCheck != nil || next.PRState != PROpen {
		t.Fatalf("job = %+v", next)
	}
	if !slices.Contains(posts(effects), "PR Steward: check looks flaky.") {
		t.Fatalf("posts = %q", posts(effects))
	}
}

func TestADiagnosisThatLeavesThePullRequestNeedsAPerson(t *testing.T) {
	job := fixingJob(t)
	ended := RunEnded{
		Run: "run_2", Status: runs.Succeeded, PR: fixedPR,
		Report:    &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "fails on base"},
		Diagnosis: &Diagnosis{Cause: runnerv1.CauseFailsOnBase, Message: "Left open: check fails on the base branch too."},
	}
	next, effects := decide(t, job, ended, now)
	if next.State != PRReady || next.Shipping != "" || next.FixingCheck != nil {
		t.Fatalf("job = %+v", next)
	}
	if !slices.Contains(effects, Effect(Notify{NotifyPR})) || !slices.Contains(posts(effects), "Left open: check fails on the base branch too.") {
		t.Fatalf("effects = %v", effects)
	}
}

// Without a check it was sent to fix, a run's diagnosis counts for nothing: the
// run ends as any other does.
func TestADiagnosisCountsOnlyForARunSentToFixACheck(t *testing.T) {
	job := fixingJob(t)
	job.FixingCheck = nil
	ended := RunEnded{
		Run: "run_2", Status: runs.Succeeded, PR: fixedPR, MergeGateHead: "sha1",
		Report:    &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "flaky"},
		Diagnosis: &Diagnosis{Cause: runnerv1.CauseFlaky, Watch: "watch-2", Message: "flaky"},
	}
	next, _ := decide(t, job, ended, now)
	if next.Shipping == "watch-2" || next.MergeGateHead != "sha1" {
		t.Fatalf("job = %+v, want the merge gate run next", next)
	}
	// A pull request that closed meanwhile is not watched again.
	job = fixingJob(t)
	ended.PR = &PR{Number: 7, Closed: true}
	if next, _ := decide(t, job, ended, now); next.Shipping == "watch-2" {
		t.Fatalf("job = %+v", next)
	}
}

func TestTheCheckAPRStewardRunFixesLastsOnlyItsTurn(t *testing.T) {
	job := fixingJob(t)
	// A person who replies while the fix runs takes the turn: the job runs
	// again for them once the run ends, whatever its agent said.
	replied, _ := decide(t, job, Reply{By: "ana", Comments: []Comment{{Body: "It is not flaky."}}}, now)
	diagnosed := RunEnded{Run: "run_2", Status: runs.Succeeded, PR: fixedPR, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "flaky"},
		Diagnosis: &Diagnosis{Cause: runnerv1.CauseFlaky, Watch: "watch-2", Message: "flaky"}}
	if next, _ := decide(t, replied, diagnosed, now); next.State != Working || next.FixingCheck != nil || next.Shipping != "" {
		t.Fatalf("a reply during the fix run: %+v", next)
	}
	if next, _ := decide(t, job, Cancel{By: "ana"}, now); next.FixingCheck != nil {
		t.Fatalf("a cancel kept %+v", next.FixingCheck)
	}
	failed := RunEnded{Run: "run_2", Status: runs.Failed, Reason: "boom"}
	if next, _ := decide(t, job, failed, now); next.FixingCheck != nil {
		t.Fatalf("a failed run kept %+v", next.FixingCheck)
	}
	// A lost runner's retry is the same turn, which still fixes the check.
	lost := RunEnded{Run: "run_2", Status: runs.Interrupted, Retry: RetryPolicies{RunnerLost: {Retries: 2}}}
	if next, _ := decide(t, job, lost, now); next.State != Working || next.FixingCheck == nil {
		t.Fatalf("a lost runner's retry: %+v", next)
	}
}
