package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const heldReport = "Left open: merge gate requires human review (high risk): Drops a column. https://github.com/owner/repo/pull/7"

var highRisk = runnerv1.Ship{Verdict: ship.Accepted, MergeGateDecision: "human_review", MergeGateRisk: "high", MergeGateReason: "Drops a column."}

func judging(options planetest.Options) planetest.Options {
	options.Factory = planetest.Pipelines(factory.Pipeline{Name: "default", MergeGateRun: "merge", Steps: []runnerv1.Step{{Name: "checkout", Run: "true"}, {Name: "build", Run: "true"}, {Name: "merge", Run: "jidoka merge"}}})
	return options
}

func handOver(t *testing.T, p *planetest.Plane, by *planetest.Client, handed runnerv1.Ship) *jidokav1.Job {
	t.Helper()
	request := planetest.NewJob("merge")
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Drop the legacy column"}
	job := planetest.Must(t, by.Jobs.CreateJob, request).Job
	p.GitHub.SetBranchPR("jidoka/"+job.Id, 7, "OPEN", false)
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, planetest.Succeeded("Opened PR #7."))
	judged := runner.Next(t)
	if judged.HeadSHA == "" {
		t.Fatalf("run = %+v, want the merge gate's", judged)
	}
	handed.Head = judged.HeadSHA
	completion := planetest.Succeeded("Merges once its checks pass: https://github.com/owner/repo/pull/7")
	if handed.MergeGateDecision != ship.GateApprove {
		completion = planetest.Succeeded(heldReport)
	}
	completion.Ship = &handed
	runner.Complete(t, judged.RunID, completion)
	return p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_PR_READY).Job
}

func mergeFor(t *testing.T, by *planetest.Client, id string) (*jidokav1.Job, error) {
	t.Helper()
	merged, err := planetest.Call(t, by.Jobs.MergePullRequest, &jidokav1.MergePullRequestRequest{JobId: id})
	return merged.GetJob(), err
}

func saysWhoMergedIt(page *jidokav1.GetJobResponse, name string) bool {
	return slices.ContainsFunc(page.History, func(entry *jidokav1.HistoryEntry) bool {
		return entry.Kind == jidokav1.HistoryKind_HISTORY_KIND_COMMENT && entry.Author == name && entry.Body == "Merged pull request #7."
	})
}

func waitForPost(t *testing.T, p *planetest.Plane, want fakegh.Post) {
	t.Helper()
	for deadline := time.Now().Add(soon); !slices.Contains(p.GitHub.Posted(), want); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("posted = %+v, want %+v", p.GitHub.Posted(), want)
		}
	}
}

func TestAPersonMergesAPullRequestTheMergeGateHeld(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	job := handOver(t, p, p.Operator, highRisk)
	if page := p.Job(t, job.Id); page.Hold != heldReport || page.Job.PullRequest.GetWaitsForChecks() {
		t.Fatalf("hold = %q, waits for checks = %v, want the merge gate run's word", page.Hold, page.Job.PullRequest.GetWaitsForChecks())
	}

	merged, err := mergeFor(t, p.Operator, job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if merged.State != jidokav1.JobState_JOB_STATE_PR_READY && merged.State != jidokav1.JobState_JOB_STATE_DONE {
		t.Fatalf("job = %v, want it in review, or done if its workflow saw the merge already", merged.State)
	}
	if got := p.GitHub.Merged(); !slices.Equal(got, []string{"7"}) {
		t.Fatalf("merged = %v, want #7", got)
	}
	if !slices.ContainsFunc(p.GitHub.Calls(), func(call string) bool {
		return strings.HasPrefix(call, "pr merge 7 ") && strings.Contains(call, "--match-head-commit fakehead")
	}) {
		t.Fatalf("calls = %v, want a merge of #7 at the head the merge gate judged", p.GitHub.Calls())
	}
	if !audited(p, "job.merged", job.Id, planetest.OperatorName) {
		t.Fatalf("audit = %+v, want job.merged by the operator", p.Log.Audit("job.merged"))
	}
	waitForPost(t, p, fakegh.Post{Number: 7, Body: forge.Mark("Merged from Jidoka.")})

	page := p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE)
	if page.Job.PullRequest.GetState() != jidokav1.PullRequestState_PULL_REQUEST_STATE_MERGED || page.Hold != "" {
		t.Fatalf("pull request %v, hold %q; want it merged once its workflow saw the merge", page.Job.PullRequest.GetState(), page.Hold)
	}
	if by := page.Job.PullRequest.GetMergedBy(); by != "" {
		t.Fatalf("merged by = %q, want no one for a token that acts for no team member", by)
	}
	if !saysWhoMergedIt(page, planetest.OperatorName) {
		t.Fatalf("history = %v, want who merged it", page.History)
	}
}

func TestAMergeTheForgeRefusesLeavesThePullRequestHeld(t *testing.T) {
	for _, test := range []struct {
		name, failure string
		code          connect.Code
		message       string
	}{
		{"a required review", "GraphQL: At least 1 approving review is required by reviewers with write access. (mergePullRequest)", connect.CodeFailedPrecondition, "GitHub refused to merge pull request #7: GraphQL: At least 1 approving review is required"},
		{"an outage", "gh: Server Error (HTTP 502)", connect.CodeUnavailable, "GitHub could not be reached to merge pull request #7, so try again"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := planetest.Start(t, judging(planetest.Options{}))
			job := handOver(t, p, p.Operator, highRisk)
			p.GitHub.FailOn("pr merge", test.failure)
			_, err := mergeFor(t, p.Operator, job.Id)
			if connect.CodeOf(err) != test.code || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("err = %v, want %v saying %q", err, test.code, test.message)
			}
			page := p.Job(t, job.Id)
			if page.Job.State != jidokav1.JobState_JOB_STATE_PR_READY || page.Hold != heldReport {
				t.Fatalf("job = %v, hold %q; want it still held", page.Job.State, page.Hold)
			}
			if saysWhoMergedIt(page, planetest.OperatorName) || audited(p, "job.merged", job.Id, planetest.OperatorName) {
				t.Fatal("a refused merge was recorded as a merge")
			}
		})
	}
}

func TestAMergeWhoseAnswerIsLostIsStillAMergeFromJidoka(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	job := handOver(t, p, p.Operator, highRisk)
	p.GitHub.FailMerge(7, "gh: Server Error (HTTP 502)", true)
	if _, err := mergeFor(t, p.Operator, job.Id); err != nil {
		t.Fatalf("err = %v, want the merge that landed", err)
	}
	if got := p.GitHub.Merged(); !slices.Equal(got, []string{"7"}) {
		t.Fatalf("merged = %v, want #7 once", got)
	}
	if page := p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE); !saysWhoMergedIt(page, planetest.OperatorName) {
		t.Fatalf("history = %v, want who merged it", page.History)
	}
}

func TestAMergeWhoseReadBackFailsCountsOnceItIsSeen(t *testing.T) {
	for _, test := range []struct {
		name  string
		looks time.Duration
		see   func(t *testing.T, p *planetest.Plane, id string)
	}{
		{"by the next try", time.Hour, func(t *testing.T, p *planetest.Plane, id string) {
			if _, err := mergeFor(t, p.Operator, id); err != nil && connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("err = %v, want the merge that landed, or that nothing waits after the workflow saw it", err)
			}
		}},
		{"by the next look at the pull request", 50 * time.Millisecond, func(*testing.T, *planetest.Plane, string) {}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := planetest.Start(t, judging(planetest.Options{Intervals: controlplane.Intervals{PullRequests: test.looks}}))
			job := handOver(t, p, p.Operator, highRisk)
			p.GitHub.FailOn("pr merge", "gh: Server Error (HTTP 502)")
			if _, err := mergeFor(t, p.Operator, job.Id); connect.CodeOf(err) != connect.CodeUnavailable {
				t.Fatalf("err = %v, want unavailable", err)
			}
			// The forge merged it and lost the answer, and Jidoka could not read it back.
			p.GitHub.SetBranchPRs("jidoka/"+job.Id, []map[string]any{{"number": 7, "state": "MERGED", "isCrossRepository": false, "mergeCommit": map[string]any{"oid": "landed"}}})
			p.GitHub.Recover()

			test.see(t, p, job.Id)
			page := p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE)
			if page.Job.PullRequest.GetState() != jidokav1.PullRequestState_PULL_REQUEST_STATE_MERGED || !saysWhoMergedIt(page, planetest.OperatorName) {
				t.Fatalf("pull request = %v, history = %v; want it merged by the operator", page.Job.PullRequest, page.History)
			}
		})
	}
}

func TestOnlyAPullRequestTheMergeGateHeldMergesFromJidoka(t *testing.T) {
	refused := func(t *testing.T, p *planetest.Plane, id, message string) {
		t.Helper()
		_, err := mergeFor(t, p.Operator, id)
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), message) {
			t.Fatalf("err = %v, want FAILED_PRECONDITION saying %q", err, message)
		}
		if merged := p.GitHub.Merged(); len(merged) != 0 {
			t.Fatalf("merged = %v", merged)
		}
	}
	for _, test := range []struct {
		name    string
		handed  runnerv1.Ship
		message string
	}{
		{"one that waits for its checks", runnerv1.Ship{Verdict: ship.Accepted, MergeGateDecision: ship.GateApprove, MergeGateRisk: ship.RiskLow},
			"pull request #7 waits for its checks, and Jidoka merges it once they pass"},
		{"one no merge gate judged", runnerv1.Ship{Verdict: ship.Accepted, Hold: "the merge gate made no decision"},
			"the merge gate did not judge pull request #7, so merge it on the forge"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := planetest.Start(t, judging(planetest.Options{}))
			p.GitHub.SetChecks([]map[string]string{{"name": "test", "bucket": "pending"}})
			refused(t, p, handOver(t, p, p.Operator, test.handed).Id, test.message)
		})
	}
	t.Run("an eval job's", func(t *testing.T) {
		at := newPlace(t, planetest.Repository)
		started := planetest.Must(t, at.Operator.Evals.StartEval, &jidokav1.StartEvalRequest{
			FactoryFiles: map[string]string{"pipelines/default.yaml": "description: The candidate.\nsteps:\n  - name: work\n    run: candidate.sh\n"},
			JobIds:       []string{at.changed(t, false).Id},
		})
		refused(t, at.Plane, started.Jobs[0].EvalJobId, "an eval job's pull request is never merged")
	})
	t.Run("no job", func(t *testing.T) {
		p := planetest.Start(t, planetest.Options{})
		if _, err := mergeFor(t, p.Operator, "j_missing"); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("err = %v, want NOT_FOUND", err)
		}
	})
}

func TestAPullRequestNamesTheTeamMemberWhoMergedIt(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	boss := p.NewTeam(t).Admin
	job := handOver(t, p, p.Operator, highRisk)
	if _, err := mergeFor(t, p.TokenOf(t, boss, identity.ScopeAll), job.Id); err != nil {
		t.Fatal(err)
	}
	if by := p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE).Job.PullRequest.GetMergedBy(); by != "boss" {
		t.Fatalf("merged by = %q, want boss", by)
	}

	if _, err := p.Stores.Identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "1", Login: "boss-renamed"}, "github-id:1", ""); err != nil {
		t.Fatal(err)
	}
	if by := p.Job(t, job.Id).Job.PullRequest.GetMergedBy(); by != "boss-renamed" {
		t.Fatalf("merged by = %q after boss renamed the account, want boss-renamed", by)
	}
}

func TestAStartersOwnApprovalDoesNotLetTheirPullRequestMerge(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	starter := p.TokenOf(t, p.NewTeam(t).Admin, identity.ScopeAll)
	p.GitHub.SetAccount(1, "boss-renamed")
	job := handOver(t, p, starter, highRisk)
	p.GitHub.SetReviewDecision("APPROVED")
	p.GitHub.SetApprovals(1, 0, 1)
	for _, by := range []*planetest.Client{starter, p.Operator} {
		if _, err := mergeFor(t, by, job.Id); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), forge.OwnApproval) {
			t.Fatalf("err = %v, want a refusal for want of someone else's approval", err)
		}
	}
	if merged := p.GitHub.Merged(); len(merged) != 0 {
		t.Fatalf("merged = %v", merged)
	}

	p.GitHub.SetApprovals(1, 0, 1, 6)
	if _, err := mergeFor(t, starter, job.Id); err != nil {
		t.Fatal(err)
	}
	waitForPost(t, p, fakegh.Post{Number: 7, Body: forge.Mark("Merged from Jidoka by @boss-renamed.")})
}
