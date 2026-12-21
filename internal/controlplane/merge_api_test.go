package controlplane

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const heldReport = "Left open: merge gate requires human review (high risk): Drops a column. https://github.com/owner/repo/pull/7"

var highRisk = runnerv1.Ship{Verdict: ship.Accepted, MergeGateDecision: "human_review", MergeGateRisk: "high", MergeGateReason: "Drops a column."}

func (f *fixture) handOver(t *testing.T, key string, handed runnerv1.Ship) *jidokav1.Job {
	t.Helper()
	return f.handOverFor(t, f.token, key, handed)
}

func (f *fixture) handOverFor(t *testing.T, token, key string, handed runnerv1.Ship) *jidokav1.Job {
	t.Helper()
	fac := &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": {
		Name:         "default",
		MergeGateRun: "merge",
		Steps:        []runnerv1.Step{{Name: "checkout", Run: "true"}, {Name: "build", Run: "true"}, {Name: "merge", Run: "jidoka merge"}},
	}}}
	f.server.factory, f.server.engine.Factory = fac, fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Pipeline)
	f.connect(t)
	request := promptJob(key)
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Drop the legacy column"}
	created, err := f.createJob(t, token, request)
	if err != nil {
		t.Fatal(err)
	}
	job := created.Job
	record, err := f.store.Job(t.Context(), job.Id)
	if err != nil {
		t.Fatal(err)
	}
	f.github.SetBranchPR(record.Branch(), 7, "OPEN", false)
	if _, err := f.store.QueueRun(t.Context(), job.Id, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	opened, err := f.server.engine.Assign(t.Context(), "runner-1", stepsHello)
	if err != nil || opened == nil {
		t.Fatalf("Assign = %+v, err = %v", opened, err)
	}
	f.mustComplete(t, f.token, opened.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #7."}})
	advance(t, f.server.engine, job.Id)
	judged, err := f.server.engine.Assign(t.Context(), "runner-1", stepsHello)
	if err != nil || judged == nil || judged.HeadSHA == "" {
		t.Fatalf("merge gate run = %+v, err = %v", judged, err)
	}
	handed.Head = judged.HeadSHA
	summary := "Merges once its checks pass: https://github.com/owner/repo/pull/7"
	if handed.MergeGateDecision != ship.GateApprove {
		summary = heldReport
	}
	f.mustComplete(t, f.token, judged.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}, Ship: &handed})
	return job
}

func (f *fixture) mergePullRequest(t *testing.T, id string) (*jidokav1.Job, error) {
	t.Helper()
	return f.mergePullRequestAs(t, f.token, id)
}

func (f *fixture) mergePullRequestAs(t *testing.T, token, id string) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().MergePullRequest(t.Context(), withToken(connect.NewRequest(&jidokav1.MergePullRequestRequest{JobId: id}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func TestAPersonMergesAPullRequestTheMergeGateHeld(t *testing.T) {
	f := newFixture(t)
	var audit bytes.Buffer
	f.server.auditLog = newAuditLogger(&audit)
	job := f.handOver(t, "merge:held", highRisk)
	if detail := f.jobDetail(t, job.Id); detail.Hold != heldReport || detail.Job.PullRequest.GetWaitsForChecks() {
		t.Fatalf("hold = %q, waits for checks = %v, want the merge gate run's word", detail.Hold, detail.Job.PullRequest.GetWaitsForChecks())
	}

	merged, err := f.mergePullRequest(t, job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if merged.State != jidokav1.JobState_JOB_STATE_PR_READY {
		t.Fatalf("job = %v, want it in review until its workflow sees the merge", merged.State)
	}
	if got := f.github.Merged(); !slices.Equal(got, []string{"7"}) {
		t.Fatalf("merged = %v, want #7", got)
	}
	if !slices.ContainsFunc(f.github.Calls(), func(call string) bool {
		return strings.HasPrefix(call, "pr merge 7 ") && strings.Contains(call, "--match-head-commit fakehead")
	}) {
		t.Fatalf("calls = %v, want a merge of #7 at the head the merge gate judged", f.github.Calls())
	}
	if !hasAudit(parseAuditRecords(t, audit.String()), "job.merged", job.Id, "runner-1") {
		t.Fatalf("audit = %s, want job.merged by runner-1", audit.String())
	}
	events, err := f.store.Events(t.Context(), job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if last := events[len(events)-1]; last.Type != eventsv1.PRMerged || last.Actor != "runner-1" || !strings.Contains(string(last.Body), `"head":"fakehead"`) {
		t.Fatalf("last event = %s by %s %s, want pr.merged by runner-1", last.Type, last.Actor, last.Body)
	}
	if err := f.server.engine.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	if posted := f.github.Posted(); !slices.Contains(posted, fakegh.Post{Number: 7, Body: forge.Mark("Merged from Jidoka.")}) {
		t.Fatalf("posted = %+v, want the merge on the pull request, with no name for a token that acts for no one", posted)
	}

	advance(t, f.server.engine, job.Id)
	detail := f.jobDetail(t, job.Id)
	if detail.Job.State != jidokav1.JobState_JOB_STATE_DONE || detail.Job.PullRequest.GetState() != jidokav1.PullRequestState_PULL_REQUEST_STATE_MERGED || detail.Hold != "" {
		t.Fatalf("job = %v, pull request %v, hold %q; want done once its workflow saw the merge", detail.Job.State, detail.Job.PullRequest.GetState(), detail.Hold)
	}
	if by := detail.Job.PullRequest.GetMergedBy(); by != "" {
		t.Fatalf("merged by = %q, want no one for a token that acts for no team member", by)
	}
	if !slices.ContainsFunc(detail.History, func(entry *jidokav1.HistoryEntry) bool {
		return entry.Kind == jidokav1.HistoryKind_HISTORY_KIND_COMMENT && entry.Author == "runner-1" && entry.Body == "Merged pull request #7."
	}) {
		t.Fatalf("history = %v, want who merged it", detail.History)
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
			f := newFixture(t)
			job := f.handOver(t, "merge:refused", highRisk)
			f.github.FailOn("pr merge", test.failure)
			_, err := f.mergePullRequest(t, job.Id)
			if connect.CodeOf(err) != test.code || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("err = %v, want %v saying %q", err, test.code, test.message)
			}
			detail := f.jobDetail(t, job.Id)
			if detail.Job.State != jidokav1.JobState_JOB_STATE_PR_READY || detail.Hold != heldReport {
				t.Fatalf("job = %v, hold %q; want it still held", detail.Job.State, detail.Hold)
			}
			if events, _ := f.store.Events(t.Context(), job.Id); events[len(events)-1].Type == eventsv1.PRMerged {
				t.Fatal("a refused merge was logged as a merge")
			}
		})
	}
}

func TestAMergeWhoseAnswerIsLostIsStillAMergeFromJidoka(t *testing.T) {
	f := newFixture(t)
	job := f.handOver(t, "merge:lost", highRisk)
	f.github.FailMerge(7, "gh: Server Error (HTTP 502)", true)
	if _, err := f.mergePullRequest(t, job.Id); err != nil {
		t.Fatalf("err = %v, want the merge that landed", err)
	}
	if got := f.github.Merged(); !slices.Equal(got, []string{"7"}) {
		t.Fatalf("merged = %v, want #7 once", got)
	}
	events, err := f.store.Events(t.Context(), job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if last := events[len(events)-1]; last.Type != eventsv1.PRMerged || last.Actor != "runner-1" {
		t.Fatalf("last event = %s by %s, want pr.merged by runner-1", last.Type, last.Actor)
	}
}

func TestAMergeWhoseReadBackFailsCountsOnceItIsSeen(t *testing.T) {
	for _, test := range []struct {
		name string
		see  func(t *testing.T, f *fixture, id string)
	}{
		{"by the next try", func(t *testing.T, f *fixture, id string) {
			if _, err := f.mergePullRequest(t, id); err != nil {
				t.Fatalf("err = %v, want the merge that landed", err)
			}
		}},
		{"by the engine's next look", func(t *testing.T, f *fixture, id string) {
			advance(t, f.server.engine, id)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			job := f.handOver(t, "merge:read-back-fails", highRisk)
			record, err := f.store.Job(t.Context(), job.Id)
			if err != nil {
				t.Fatal(err)
			}
			f.github.FailOn("pr merge", "gh: Server Error (HTTP 502)")
			if _, err := f.mergePullRequest(t, job.Id); connect.CodeOf(err) != connect.CodeUnavailable {
				t.Fatalf("err = %v, want unavailable", err)
			}
			sent, err := f.store.Job(t.Context(), job.Id)
			if err != nil || sent.SentMerge == nil || sent.SentMerge.Head != "fakehead" {
				t.Fatalf("job = %+v, %v; want the merge that was sent at fakehead", sent.SentMerge, err)
			}
			// The forge merged it and lost the answer, and Jidoka could not read it back.
			f.github.Recover()
			f.github.SetBranchPRs(record.Branch(), []map[string]any{{"number": 7, "state": "MERGED", "isCrossRepository": false, "mergeCommit": map[string]any{"oid": "landed"}}})

			test.see(t, f, job.Id)
			events, err := f.store.Events(t.Context(), job.Id)
			if err != nil {
				t.Fatal(err)
			}
			merged := slices.IndexFunc(events, func(e eventsv1.Record) bool { return e.Type == eventsv1.PRMerged })
			if merged < 0 || events[merged].Actor != "runner-1" || !strings.Contains(string(events[merged].Body), `"head":"fakehead"`) {
				t.Fatalf("events = %v, want pr.merged by runner-1 at fakehead", events)
			}
			if again, err := f.store.Job(t.Context(), job.Id); err != nil || again.SentMerge != nil {
				t.Fatalf("sent merge = %+v, %v; want none once the merge counted", again.SentMerge, err)
			}
		})
	}
}

func TestOnlyAPullRequestTheMergeGateHeldMergesFromJidoka(t *testing.T) {
	refused := func(t *testing.T, f *fixture, id, message string) {
		t.Helper()
		_, err := f.mergePullRequest(t, id)
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), message) {
			t.Fatalf("err = %v, want FAILED_PRECONDITION saying %q", err, message)
		}
		if merged := f.github.Merged(); len(merged) != 0 {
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
			f := newFixture(t)
			refused(t, f, f.handOver(t, "merge:refused", test.handed).Id, test.message)
		})
	}
	t.Run("an eval job's", func(t *testing.T) {
		f := newFixture(t)
		original := f.assign(t, "merge:original")
		f.finishWithChange(t, original.ID, strings.Repeat("f", 40))
		started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: candidateFiles, JobIds: []string{original.ID}}), f.token))
		if err != nil {
			t.Fatal(err)
		}
		refused(t, f, started.Msg.Jobs[0].EvalJobId, "an eval job's pull request is never merged")
	})
	t.Run("no job", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.mergePullRequest(t, "j_missing"); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("err = %v, want NOT_FOUND", err)
		}
	})
}

func TestTheHoldIsWhatJidokaSaidLast(t *testing.T) {
	held := jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 7}}
	entries := []jobstore.Entry{
		{Kind: jobstore.EntryReport, Body: "pr_ready: Left open: auto-merge is off. https://forge.test/pr/7"},
		{Kind: jobstore.EntryComment, Body: "Looks fine to me."},
	}
	if got := holdOf(held, entries); got != "Left open: auto-merge is off. https://forge.test/pr/7" {
		t.Fatalf("hold = %q, want the run's report without its outcome", got)
	}
	looked := append(slices.Clone(entries), jobstore.Entry{Kind: jobstore.EntryMessage, Body: "Left open: Tripwire: modifies CI workflow .github/workflows/ci.yml. https://forge.test/pr/7"})
	if got := holdOf(held, looked); !strings.HasPrefix(got, "Left open: Tripwire:") {
		t.Fatalf("hold = %q, want the look's message", got)
	}
	waiting := held
	waiting.Shipping = `{"head":"abc"}`
	if got := holdOf(waiting, looked); got != "" {
		t.Fatalf("hold = %q for a pull request that waits for its checks", got)
	}
}

func TestAPullRequestNamesTheTeamMemberWhoMergedIt(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	alice, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "1", Login: "alice", PrimaryEmail: "alice@example.com", VerifiedEmails: []string{"alice@example.com"}}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.identity.CreateScopedToken(ctx, "alice-laptop", identity.RoleOperator, identity.ScopeAll, identity.Maker{UserID: alice.User.ID})
	if err != nil {
		t.Fatal(err)
	}
	job := f.handOver(t, "merge:member", highRisk)
	if _, err := f.mergePullRequestAs(t, token, job.Id); err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, job.Id)
	record, err := f.store.Job(ctx, job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if record.MergedBy != jobs.MergedByPerson || record.MergedByUser != alice.User.ID {
		t.Fatalf("merged by %q, user %q; want a person, team member %q", record.MergedBy, record.MergedByUser, alice.User.ID)
	}
	if by := f.jobDetail(t, job.Id).Job.PullRequest.GetMergedBy(); by != "alice" {
		t.Fatalf("merged by = %q, want alice", by)
	}

	if _, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "1", Login: "alice-renamed"}, "github-id:1", ""); err != nil {
		t.Fatal(err)
	}
	if by := f.jobDetail(t, job.Id).Job.PullRequest.GetMergedBy(); by != "alice-renamed" {
		t.Fatalf("merged by = %q after alice renamed her account, want alice-renamed", by)
	}
}

func TestAPullRequestSaysWhoMergedIt(t *testing.T) {
	members := memberNames([]identity.User{
		{ID: "u-ana", Accounts: []identity.ForgeAccount{{Host: identity.GitHubHost, ID: "1", Login: "ana"}}, Email: "ana@example.com"},
		{ID: "u-bo", Email: "bo@example.com"},
	})
	for _, test := range []struct {
		job  jobs.Job
		want string
	}{
		{jobs.Job{MergedBy: jobs.MergedByJidoka}, "jidoka"},
		{jobs.Job{MergedBy: jobs.MergedByPerson, MergedByUser: "u-ana"}, "ana"},
		{jobs.Job{MergedBy: jobs.MergedByPerson, MergedByUser: "u-bo"}, "bo@example.com"},
		{jobs.Job{MergedBy: jobs.MergedByPerson}, ""},
		{jobs.Job{}, ""},
	} {
		if got := mergedBy(test.job, members); got != test.want {
			t.Errorf("mergedBy(%q, %q) = %q, want %q", test.job.MergedBy, test.job.MergedByUser, got, test.want)
		}
	}
}

func TestAStartersOwnApprovalDoesNotLetTheirPullRequestMerge(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	alice, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "5", Login: "alice"}, "github-id:5", "")
	if err != nil {
		t.Fatal(err)
	}
	f.github.SetAccount(5, "alice-renamed")
	token, err := f.identity.CreateScopedToken(ctx, "alice-laptop", identity.RoleOperator, identity.ScopeAll, identity.Maker{UserID: alice.User.ID})
	if err != nil {
		t.Fatal(err)
	}
	job := f.handOverFor(t, token, "merge:own", highRisk)
	f.github.SetReviewDecision("APPROVED")
	f.github.SetApprovals(1, 0, 5)
	for _, by := range []string{token, f.token} {
		if _, err := f.mergePullRequestAs(t, by, job.Id); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), forge.OwnApproval) {
			t.Fatalf("err = %v, want a refusal for want of someone else's approval", err)
		}
	}
	if merged := f.github.Merged(); len(merged) != 0 {
		t.Fatalf("merged = %v", merged)
	}

	f.github.SetApprovals(1, 0, 5, 6)
	if _, err := f.mergePullRequestAs(t, token, job.Id); err != nil {
		t.Fatal(err)
	}
	if err := f.server.engine.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if posted := f.github.Posted(); !slices.Contains(posted, fakegh.Post{Number: 7, Body: forge.Mark("Merged from Jidoka by @alice-renamed.")}) {
		t.Fatalf("posted = %+v, want who merged it by the login they have now", posted)
	}
}
