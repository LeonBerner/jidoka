package controlplane

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

var forkBase = strings.Repeat("f", 40)

func (f *fixture) forkableJob(t *testing.T) string {
	t.Helper()
	job := f.assign(t, "forkable")
	f.finishWithChange(t, job.ID, forkBase)
	return job.ID
}

func (f *fixture) forkJob(t *testing.T, request *jidokav1.ForkJobRequest) (*jidokav1.ForkJobResponse, error) {
	t.Helper()
	response, err := f.jobClient().ForkJob(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func comparedIDs(detail *jidokav1.GetJobResponse) string {
	ids := make([]string, len(detail.Compared))
	for i, each := range detail.Compared {
		ids[i] = each.Job.Id
	}
	return strings.Join(ids, " ")
}

func TestAForkAndTheJobItWasForkedFromCompareWithEachOther(t *testing.T) {
	f := newFixture(t)
	first := f.forkableJob(t)
	if alone := f.jobDetail(t, first); alone.StartCommit != forkBase || len(alone.Compared) != 0 {
		t.Fatalf("start commit = %q, compared = %v; want %s and nothing to compare", alone.StartCommit, alone.Compared, forkBase)
	}
	forked, err := f.forkJob(t, &jidokav1.ForkJobRequest{Key: "one", JobId: first, Harness: "codex", Prompt: "Do it another way"})
	if err != nil || !forked.Created || forked.Job.ForkedFrom != first || forked.Job.ParentId != "" || forked.Job.Harness != "codex" {
		t.Fatalf("forked = %v, err = %v", forked, err)
	}
	f.github.SetBranchPR("jidoka/"+forked.Job.Id, 7, "OPEN", false)
	f.finishWithChange(t, forked.Job.Id, forkBase)
	f.github.SetChecks([]map[string]string{{"name": "test", "state": "SUCCESS", "bucket": "pass"}})
	second, err := f.forkJob(t, &jidokav1.ForkJobRequest{Key: "two", JobId: first})
	if err != nil {
		t.Fatal(err)
	}

	detail := f.jobDetail(t, first)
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
	if got, want := comparedIDs(f.jobDetail(t, second.Job.Id)), first+" "+second.Job.Id; got != want {
		t.Errorf("the second fork compares %s, want %s", got, want)
	}

	if err := f.store.DeleteJob(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if orphan := f.jobDetail(t, forked.Job.Id); len(orphan.Compared) != 0 || orphan.Job.ForkedFrom != first {
		t.Errorf("once the first job is gone, compared = %v, forked from %q", orphan.Compared, orphan.Job.ForkedFrom)
	}
}

func TestForkJobRefusesAJobWithNoStartCommit(t *testing.T) {
	f := newFixture(t)
	id := f.run(t, "not-started").Id
	if detail := f.jobDetail(t, id); detail.StartCommit != "" {
		t.Fatalf("start commit = %q, want none", detail.StartCommit)
	}
	if _, err := f.forkJob(t, &jidokav1.ForkJobRequest{Key: "one", JobId: id}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want failed_precondition", err)
	}
}
