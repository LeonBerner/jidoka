package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

var failedTestCheck = forge.Check{Name: "test", State: forge.CheckFail, Link: "https://github.com/owner/repo/actions/runs/5/job/1"}

// fixing hands a pull request over, fails its test check and lets PR Steward
// send the job's fix run to a runner, which it returns.
func fixing(t *testing.T) (*Engine, *forgetest.Pull, jobstore.Job, *runnerv1.RunRequest) {
	t.Helper()
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	e.StewardRetries = 2
	pull.Checks = []forge.Check{failedTestCheck}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.FixingCheck == nil || got.FixingCheck.Check != "test" {
		t.Fatalf("job = %+v", got)
	}
	fix := assignRun(t, e)
	if fix.FailedCheck != "test" || fix.HeadSHA != "" || !strings.Contains(fix.Prompt, runnerv1.CheckCauseFile) {
		t.Fatalf("the fix run's request names check %q at head %q", fix.FailedCheck, fix.HeadSHA)
	}
	return e, pull, job, fix
}

func diagnosed(cause, evidence string, paths ...string) runnerv1.Completion {
	completion := succeed(runnerv1.OutcomeNoChange, "Nothing was pushed.")
	completion.CheckCause = &runnerv1.CheckCause{Cause: cause, Evidence: evidence, Paths: paths}
	return completion
}

// A check the fix run's agent calls flaky runs again at the head the merge gate
// judged, with no merge gate run, and the pull request merges only once the
// check passes there.
func TestAFlakyCheckRunsAgainAndMergesOnlyOnceItPasses(t *testing.T) {
	e, pull, job, fix := fixing(t)
	var reran []forge.Check
	fakeForge(e).RerunCheckFunc = func(_ context.Context, _ forge.RepoRef, number int, check forge.Check) error {
		if number != 42 {
			t.Errorf("ran a check of #%d again", number)
		}
		reran = append(reran, check)
		return nil
	}
	complete(t, e, fix.RunID, diagnosed(runnerv1.CauseFlaky, "TestDial timed out on a port the base branch also fails to bind."))
	got := jobOf(t, e, job.ID)
	if got.State != jobs.PRReady || got.Shipping == "" || got.MergeGateHead != "" || got.FixingCheck != nil {
		t.Fatalf("job after the diagnosis = %+v", got)
	}
	if run := assign(t, e); run != nil {
		t.Fatalf("a run went out after the diagnosis: %+v", run)
	}

	checkPRs(t, e)
	if !slices.Equal(reran, []forge.Check{{Name: "test", Link: failedTestCheck.Link}}) || len(pull.Merged) != 0 {
		t.Fatalf("reran %v, merged %v", reran, pull.Merged)
	}
	// The old failure still shows, then the new run fails: no merge.
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || len(pull.Merged) != 0 {
		t.Fatalf("a look at the old failure: job %+v, merged %v", got, pull.Merged)
	}
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass, Link: "https://github.com/owner/repo/actions/runs/5/job/2"}}
	checkPRs(t, e)
	if !slices.Equal(pull.Merged, []string{"sha1"}) || len(reran) != 1 {
		t.Fatalf("merged %v, reran %v; want sha1 merged once the check passed again", pull.Merged, reran)
	}
}

func TestACheckThatFailsAgainGoesBackToPRSteward(t *testing.T) {
	e, pull, job, fix := fixing(t)
	fakeForge(e).RerunCheckFunc = func(context.Context, forge.RepoRef, int, forge.Check) error { return nil }
	complete(t, e, fix.RunID, diagnosed(runnerv1.CauseFlaky, "A timeout."))
	checkPRs(t, e)
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://github.com/owner/repo/actions/runs/5/job/2"}}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.ChecksFailed] != 2 || got.FixingCheck == nil {
		t.Fatalf("job = %+v, want PR Steward's second fix run", got)
	}
	if len(pull.Merged) != 0 {
		t.Fatalf("merged %v", pull.Merged)
	}
}

func TestAFlakyCheckTheForgeCannotRunAgainIsLeftForAPerson(t *testing.T) {
	e, pull, job, fix := fixing(t)
	complete(t, e, fix.RunID, diagnosed(runnerv1.CauseFlaky, "A timeout."))
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.PRReady || got.Shipping != "" || len(pull.Merged) != 0 {
		t.Fatalf("job = %+v, merged %v", got, pull.Merged)
	}
}

func TestAFailureInATestTheChangeEditsIsNotRunAgain(t *testing.T) {
	e, pull, job, fix := fixing(t)
	pull.Diff = "diff --git a/net/dial_test.go b/net/dial_test.go\n--- a/net/dial_test.go\n+++ b/net/dial_test.go\n@@ -1 +1 @@\n-a\n+b\n"
	fakeForge(e).RerunCheckFunc = func(context.Context, forge.RepoRef, int, forge.Check) error {
		t.Error("ran again a check that failed in a test the change edits")
		return nil
	}
	complete(t, e, fix.RunID, diagnosed(runnerv1.CauseFlaky, "A timeout.", "net/dial_test.go"))
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.Shipping != "" || len(pull.Merged) != 0 {
		t.Fatalf("job = %+v, merged %v", got, pull.Merged)
	}
}

func TestACheckThatFailsOnTheBaseBranchIsLeftForAPerson(t *testing.T) {
	for cause, says := range map[string]string{
		runnerv1.CauseFailsOnBase: `check "test" fails on the base branch too`,
		runnerv1.CauseUnknown:     `PR Steward could not tell why check "test" failed`,
	} {
		t.Run(cause, func(t *testing.T) {
			e, pull, job, fix := fixing(t)
			complete(t, e, fix.RunID, diagnosed(cause, "TestDial fails on main since #12."))
			got := jobOf(t, e, job.ID)
			if got.State != jobs.PRReady || got.Shipping != "" || got.MergeGateHead != "" || len(pull.Merged) != 0 {
				t.Fatalf("job = %+v", got)
			}
			entries, err := e.Store.Entries(t.Context(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(entries, func(entry jobstore.Entry) bool {
				return strings.Contains(entry.Body, says) && strings.Contains(entry.Body, "TestDial fails on main since #12.")
			}) {
				t.Fatalf("no entry says %q: %+v", says, entries)
			}
		})
	}
}

// Only a run PR Steward sent to fix a check is diagnosed: any other run's cause
// counts for nothing, and its pull request goes on to the merge gate run.
func TestACauseFromARunNotSentToFixACheckCountsForNothing(t *testing.T) {
	e := newMergingEngine(t)
	e.AutoMerges = autoMerging(true)
	withPR(e)
	fakeForge(e).SetPull("owner/repo", &forgetest.Pull{PR: forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})
	job := newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	if run.FailedCheck != "" {
		t.Fatalf("a first run names check %q", run.FailedCheck)
	}
	complete(t, e, run.RunID, diagnosed(runnerv1.CauseFlaky, "A timeout."))
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.MergeGateHead == "" || got.Shipping != "" {
		t.Fatalf("job = %+v, want its merge gate run next", got)
	}
}
