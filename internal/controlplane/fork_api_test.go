package controlplane_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

var forkBase = strings.Repeat("f", 40)

func fork(t *testing.T, p *planetest.Plane, request *jidokav1.ForkJobRequest) (*jidokav1.ForkJobResponse, error) {
	t.Helper()
	return planetest.Call(t, p.Operator.Jobs.ForkJob, request)
}

func comparedIDs(detail *jidokav1.GetJobResponse) string {
	ids := make([]string, len(detail.Compared))
	for i, each := range detail.Compared {
		ids[i] = each.Job.Id
	}
	return strings.Join(ids, " ")
}

func TestAForkAndTheJobItWasForkedFromCompareWithEachOther(t *testing.T) {
	at := newPlace(t, planetest.Repository)
	first := at.changed(t, false).Id
	if alone := at.Job(t, first); alone.StartCommit != forkBase || len(alone.Compared) != 0 {
		t.Fatalf("start commit = %q, compared = %v; want %s and nothing to compare", alone.StartCommit, alone.Compared, forkBase)
	}
	forked, err := fork(t, at.Plane, &jidokav1.ForkJobRequest{Key: "one", JobId: first, Options: &jidokav1.AgentOptions{Harness: new("codex")}, Prompt: "Do it another way"})
	if err != nil || !forked.Created || forked.Job.ForkedFrom != first || forked.Job.ParentId != "" || forked.Job.Options.GetHarness() != "codex" {
		t.Fatalf("forked = %v, err = %v", forked, err)
	}
	at.GitHub.SetBranchPR("jidoka/"+forked.Job.Id, 7, "OPEN", false)
	run := at.runner.Next(t)
	if run.JobID != forked.Job.Id {
		t.Fatalf("run = %+v, want the fork's", run)
	}
	at.runner.Complete(t, run.RunID, runnerv1.Completion{
		State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR #7."}, Tokens: new(int64(700)),
		Change: &runnerv1.Change{BaseSHA: forkBase, Files: 2, Additions: 30, Deletions: 5},
	})
	at.WaitForState(t, forked.Job.Id, jidokav1.JobState_JOB_STATE_PR_READY)
	at.GitHub.SetChecks([]map[string]string{{"name": "test", "state": "SUCCESS", "bucket": "pass"}})
	second, err := fork(t, at.Plane, &jidokav1.ForkJobRequest{Key: "two", JobId: first})
	if err != nil {
		t.Fatal(err)
	}

	detail := at.Job(t, first)
	if got, want := comparedIDs(detail), first+" "+forked.Job.Id+" "+second.Job.Id; got != want {
		t.Fatalf("the first job compares %s, want %s", got, want)
	}
	if len(detail.Children) != 0 {
		t.Errorf("children = %v, want no fork among the linked jobs", detail.Children)
	}
	row := detail.Compared[1]
	if row.Job.GetPullRequest().GetNumber() != 7 || row.Change.GetFiles() != 2 || row.Change.GetAdditions() != 30 || row.Change.GetDeletions() != 5 || row.Figures.GetTokens() != 700 || row.Checks.GetPassed() != 1 {
		t.Errorf("the fork's row = %v", row)
	}
	if waiting := detail.Compared[2]; waiting.Change != nil || waiting.Checks != nil {
		t.Errorf("the row of a job with no run = %v, want no change and no checks", waiting)
	}
	if got, want := comparedIDs(at.Job(t, second.Job.Id)), first+" "+second.Job.Id; got != want {
		t.Errorf("the second fork compares %s, want %s", got, want)
	}

	planetest.Must(t, at.Operator.Jobs.DeleteJob, &jidokav1.DeleteJobRequest{JobId: first})
	if orphan := at.Job(t, forked.Job.Id); len(orphan.Compared) != 0 || orphan.Job.ForkedFrom != first {
		t.Errorf("once the first job is gone, compared = %v, forked from %q", orphan.Compared, orphan.Job.ForkedFrom)
	}
}

func TestForkJobRefusesAJobWithNoStartCommit(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("not-started")).Id
	if detail := p.Job(t, id); detail.StartCommit != "" {
		t.Fatalf("start commit = %q, want none", detail.StartCommit)
	}
	if _, err := fork(t, p, &jidokav1.ForkJobRequest{Key: "one", JobId: id}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want failed_precondition", err)
	}
}
