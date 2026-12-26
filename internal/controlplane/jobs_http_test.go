package controlplane_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

var broken = runnerv1.Completion{State: string(runs.Failed), FailedStep: "work", Error: "it broke"}

func listed(t *testing.T, p *planetest.Plane, request *tsunev1.ListJobsRequest) *tsunev1.ListJobsResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Jobs.ListJobs, request)
}

func board() *tsunev1.ListJobsRequest {
	return &tsunev1.ListJobsRequest{View: tsunev1.JobListView_JOB_LIST_VIEW_BOARD}
}

func cancel(t *testing.T, p *planetest.Plane, id string) (*tsunev1.Job, error) {
	t.Helper()
	cancelled, err := planetest.Call(t, p.Operator.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: id})
	return cancelled.GetJob(), err
}

func rerun(t *testing.T, p *planetest.Plane, id string) (*tsunev1.Job, error) {
	t.Helper()
	again, err := planetest.Call(t, p.Operator.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: id})
	return again.GetJob(), err
}

func reply(t *testing.T, p *planetest.Plane, id, message string) (*tsunev1.Job, error) {
	t.Helper()
	replied, err := planetest.Call(t, p.Operator.Jobs.ReplyJob, &tsunev1.ReplyJobRequest{JobId: id, Message: message})
	return replied.GetJob(), err
}

func TestListJobsPaginationAndBoardView(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	active := map[string]bool{}
	for i := range 3 {
		active[p.StartJob(t, planetest.NewJob(fmt.Sprintf("active-%d", i))).Id] = true
	}
	for i := range 22 {
		if _, err := cancel(t, p, p.StartJob(t, planetest.NewJob(fmt.Sprintf("ended-%d", i))).Id); err != nil {
			t.Fatal(err)
		}
	}

	def := listed(t, p, &tsunev1.ListJobsRequest{})
	if len(def.Jobs) != 25 || def.Total != 25 || def.Limit != 200 || def.Offset != 0 || def.HasMore {
		t.Fatalf("default = len=%d total=%d limit=%d offset=%d has_more=%v", len(def.Jobs), def.Total, def.Limit, def.Offset, def.HasMore)
	}
	if counts := def.Counts; counts.Queued != 3 || counts.Cancelled != 22 || counts.Running != 0 {
		t.Fatalf("counts = %v", counts)
	}
	if !slices.Contains(def.Sources, "api") {
		t.Fatalf("sources = %v", def.Sources)
	}

	last := listed(t, p, &tsunev1.ListJobsRequest{Limit: 10, Offset: 20})
	if len(last.Jobs) != 5 || last.Total != 25 || last.Limit != 10 || last.Offset != 20 || last.HasMore {
		t.Fatalf("last page = len=%d total=%d limit=%d offset=%d has_more=%v", len(last.Jobs), last.Total, last.Limit, last.Offset, last.HasMore)
	}
	cancelled := listed(t, p, &tsunev1.ListJobsRequest{States: []tsunev1.JobState{tsunev1.JobState_JOB_STATE_CANCELLED, tsunev1.JobState_JOB_STATE_PR_READY}, Limit: 10})
	if cancelled.Total != 22 || len(cancelled.Jobs) != 10 || !cancelled.HasMore {
		t.Fatalf("cancelled = len=%d total=%d has_more=%v", len(cancelled.Jobs), cancelled.Total, cancelled.HasMore)
	}

	shown := listed(t, p, board())
	if shown.GetDoneTotal() != 22 || shown.GetDoneLimit() != 20 || !shown.HasMore {
		t.Fatalf("board = done_total=%v done_limit=%v has_more=%v", shown.DoneTotal, shown.DoneLimit, shown.HasMore)
	}
	if len(shown.Jobs) != 23 || shown.Total != 25 {
		t.Fatalf("board len=%d total=%d, want 23 and 25", len(shown.Jobs), shown.Total)
	}
	for _, job := range shown.Jobs {
		delete(active, job.Id)
	}
	if len(active) != 0 {
		t.Fatalf("the board leaves out the active jobs %v", active)
	}
	if def.DoneTotal != nil || def.DoneLimit != nil {
		t.Fatalf("list = done_total=%v done_limit=%v", def.DoneTotal, def.DoneLimit)
	}

	for name, request := range map[string]*tsunev1.ListJobsRequest{
		"negative limit":       {Limit: -5},
		"limit over the cap":   {Limit: 201},
		"negative offset":      {Offset: -1},
		"negative done_limit":  {View: tsunev1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: -1},
		"done_limit over cap":  {View: tsunev1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: 201},
		"unspecified state":    {States: []tsunev1.JobState{tsunev1.JobState_JOB_STATE_UNSPECIFIED}},
		"a state this doesn't": {States: []tsunev1.JobState{99}},
	} {
		if _, err := planetest.Call(t, p.Operator.Jobs.ListJobs, request); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want INVALID_ARGUMENT", name, err)
		}
	}
}

func TestCancelConflictsOnceEnded(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("r1"))
	cancelled, err := cancel(t, p, job.Id)
	if err != nil || cancelled.State != tsunev1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("cancelled = %v, err = %v", cancelled, err)
	}
	if _, err := cancel(t, p, job.Id); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second cancel: err = %v", err)
	}
	if _, err := cancel(t, p, "j_missing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestARunsSavedPatchDownloads(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("patched"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	patchOf := func(id string) (*tsunev1.GetRunPatchResponse, error) {
		return planetest.Call(t, p.Operator.Runs.GetRunPatch, &tsunev1.GetRunPatchRequest{RunId: id})
	}
	if _, err := patchOf(run.RunID); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("before completion: err = %v", err)
	}
	patch := []byte("Subject: [PATCH] Use Postgres\n" + strings.Repeat("+x\n", 1<<20))
	runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "step publish: GitHub rejected the push", Patch: patch})
	got, err := patchOf(run.RunID)
	if err != nil || !bytes.Equal(got.Patch, patch) || got.FileName != job.Id+".patch" {
		t.Fatalf("patch = %d bytes, file name %q, err = %v", len(got.GetPatch()), got.GetFileName(), err)
	}
	if page := p.Job(t, job.Id); !page.Runs[0].HasPatch {
		t.Fatalf("run = %v", page.Runs[0])
	}
	if _, err := patchOf("run_missing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: err = %v", err)
	}
}

func TestRerunJobAndPipelineSteps(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("r1"))
	if steps := p.Job(t, job.Id).Steps; len(steps) != 1 || steps[0].Name != "work" {
		t.Fatalf("steps = %v", steps)
	}
	if _, err := rerun(t, p, job.Id); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("working: err = %v", err)
	}
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, broken)
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_FAILED)
	again, err := rerun(t, p, job.Id)
	if err != nil || again.State != tsunev1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", again, err)
	}
	if _, err := rerun(t, p, "j_missing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestRerunConflictsUntilTheCancelledRunStops(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("stopped"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	if _, err := cancel(t, p, job.Id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := rerun(t, p, job.Id); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("rerun while the run is still going: err = %v", err)
	}
	if !runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of a cancelled run was not answered with a cancel")
	}
	runner.Complete(t, run.RunID, planetest.Succeeded("Old result"))
	again, err := rerun(t, p, job.Id)
	if err != nil || again.State != tsunev1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", again, err)
	}
	for _, entry := range p.Job(t, job.Id).History {
		if entry.Kind == tsunev1.HistoryKind_HISTORY_KIND_REPORT || strings.Contains(entry.Body, "Old result") {
			t.Fatalf("the cancelled run's report landed: %q", entry.Body)
		}
	}
}

func TestReplyJobWaitsForTheRunThatIsGoing(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("replied"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	for name, message := range map[string]string{"empty": " \n", "too long": strings.Repeat("x", 4096+1)} {
		if _, err := reply(t, p, job.Id, message); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s message: err = %v", name, err)
		}
	}
	if _, err := reply(t, p, "j_missing", "Hello"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing job: err = %v", err)
	}

	replied, err := reply(t, p, job.Id, " Keep the old name as an alias.\n")
	if err != nil || replied.State != tsunev1.JobState_JOB_STATE_RUNNING {
		t.Fatalf("reply to a running job = %v, err = %v", replied, err)
	}
	if runner.Heartbeat(t, run.RunID) {
		t.Fatal("the reply stopped the run that is going")
	}
	history := p.Job(t, job.Id).History
	note := history[len(history)-1]
	if note.Kind != tsunev1.HistoryKind_HISTORY_KIND_COMMENT || note.Author != planetest.OperatorName || note.Body != "Keep the old name as an alias." || note.ConsumedByRun != "" {
		t.Fatalf("history ends with %+v, want the caller's note, unread", note)
	}

	runner.Complete(t, run.RunID, planetest.Succeeded("Nothing to do."))
	next := runner.Next(t)
	if next.JobID != job.Id || !strings.Contains(next.Prompt, "Keep the old name as an alias.") {
		t.Fatalf("next run = %+v, want one that carries the reply", next)
	}
	history = p.Job(t, job.Id).History
	if read := history[slices.IndexFunc(history, func(entry *tsunev1.HistoryEntry) bool { return entry.Body == note.Body })]; read.ConsumedByRun != next.RunID {
		t.Fatalf("reply = %+v, want it read by run %s", read, next.RunID)
	}

	runner.Complete(t, next.RunID, planetest.Succeeded("Done."))
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)
	again, err := reply(t, p, job.Id, "One more thing.")
	if err != nil || again.State != tsunev1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("reply to a done job = %v, err = %v, want it queued again", again, err)
	}
}

func replayed(t *testing.T, at *place) (evalJobID string) {
	t.Helper()
	return planetest.Must(t, at.Operator.Evals.StartEval, &tsunev1.StartEvalRequest{
		FactoryFiles: map[string]string{"pipelines/default.yaml": "description: The candidate.\nsteps:\n  - name: work\n    run: candidate.sh\n"},
		JobIds:       []string{at.changed(t, false).Id},
	}).Jobs[0].EvalJobId
}

func TestReplyJobRefusesAnEvalJob(t *testing.T) {
	at := newPlace(t, planetest.Repository)
	if _, err := reply(t, at.Plane, replayed(t, at), "Hello"); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("reply to an eval job: err = %v", err)
	}
}

func TestTheMergeGateAndTheWaitForChecksAreOnTheJobTheListAndTheBoard(t *testing.T) {
	for _, test := range []struct {
		name   string
		handed runnerv1.Ship
		want   *tsunev1.MergeGate
		waits  bool
	}{
		{"a pull request the merge gate approved", runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, MergeGateDecision: contract.GateApprove, MergeGateRisk: contract.RiskLow, MergeGateReason: "A typo."},
			&tsunev1.MergeGate{Decision: tsunev1.MergeDecision_MERGE_DECISION_APPROVE, Risk: tsunev1.MergeRisk_MERGE_RISK_LOW, Reason: "A typo."}, true},
		{"a pull request the merge gate held", highRisk,
			&tsunev1.MergeGate{Decision: tsunev1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW, Risk: tsunev1.MergeRisk_MERGE_RISK_HIGH, Reason: "Drops a column."}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := planetest.Start(t, judging(planetest.Options{}))
			p.GitHub.SetChecks([]map[string]string{{"name": "test", "bucket": "pending"}})
			plain := p.StartJob(t, planetest.NewJob("plain"))
			shown := func(id string) map[string]*tsunev1.Job {
				found := map[string]*tsunev1.Job{"job": p.Job(t, id).Job}
				for where, request := range map[string]*tsunev1.ListJobsRequest{"list": {}, "board": board()} {
					for _, job := range listed(t, p, request).Jobs {
						if job.Id == id {
							found[where] = job
						}
					}
				}
				if len(found) != 3 {
					t.Fatalf("job %s is only on %v", id, found)
				}
				return found
			}
			for where, job := range shown(plain.Id) {
				if job.MergeGate != nil || job.PullRequest != nil {
					t.Errorf("%s: a job with no pull request = %v", where, job)
				}
			}
			if _, err := cancel(t, p, plain.Id); err != nil {
				t.Fatal(err)
			}
			for where, job := range shown(handOver(t, p, p.Operator, test.handed).Id) {
				if !proto.Equal(job.MergeGate, test.want) || job.State != tsunev1.JobState_JOB_STATE_PR_READY || job.PullRequest.GetNumber() != 7 || job.PullRequest.GetWaitsForChecks() != test.waits {
					t.Errorf("%s = %v, want %v and waits_for_checks = %v", where, job, test.want, test.waits)
				}
			}
		})
	}
}

func TestDeleteJob(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	admin := p.HostToken(t, "admin-op", identity.ScopeAll)
	remove := func(id string) error {
		_, err := planetest.Call(t, admin.Jobs.DeleteJob, &tsunev1.DeleteJobRequest{JobId: id})
		return err
	}
	gone := func(id string) {
		t.Helper()
		if _, err := planetest.Call(t, admin.Jobs.GetJob, &tsunev1.GetJobRequest{JobId: id}); planetest.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("get of a deleted job: err = %v, want NOT_FOUND", err)
		}
		if !audited(p, "job.deleted", id, "admin-op") {
			t.Fatalf("no job.deleted audit record for %s in %+v", id, p.Log.Audit("job.deleted"))
		}
	}

	active := p.StartJob(t, planetest.NewJob("del-active"))
	if err := remove(active.Id); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete of an active job: err = %v", err)
	}
	if err := remove("j_missing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("delete of a missing job: err = %v", err)
	}
	if _, err := cancel(t, p, active.Id); err != nil {
		t.Fatal(err)
	}
	if err := remove(active.Id); err != nil {
		t.Fatal(err)
	}
	gone(active.Id)

	ready := opensPR(t, p, p.NewRunner(t, "runner-1"), "del-pr-ready", 42)
	if err := remove(ready); err != nil {
		t.Fatalf("delete of a job with a pull request: %v", err)
	}
	gone(ready)
}

func TestAJobThatWaitsForItsChecksIsDeletedOnlyAfterACancel(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	p.GitHub.SetChecks([]map[string]string{{"name": "test", "bucket": "pending"}})
	job := handOver(t, p, p.Operator, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, MergeGateDecision: contract.GateApprove, MergeGateRisk: contract.RiskLow, MergeGateReason: "A typo."})
	if !job.PullRequest.GetWaitsForChecks() {
		t.Fatalf("job = %v, want it to wait for its checks", job)
	}
	remove := func() error {
		_, err := planetest.Call(t, p.Operator.Jobs.DeleteJob, &tsunev1.DeleteJobRequest{JobId: job.Id})
		return err
	}

	err := remove()
	if planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete of a job that waits for its checks: err = %v, want FAILED_PRECONDITION", err)
	}
	for _, want := range []string{"merges", "checks", "cancel the job first"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %q, want it to say %q", err, want)
		}
	}
	if audited(p, "job.deleted", job.Id, planetest.OperatorName) {
		t.Error("the audit log says that the job was deleted")
	}
	if page := p.Job(t, job.Id).Job; page.State != tsunev1.JobState_JOB_STATE_PR_READY || !page.PullRequest.GetWaitsForChecks() {
		t.Errorf("job = %v, want it to wait for its checks as before", page)
	}

	if _, err := cancel(t, p, job.Id); err != nil {
		t.Fatal(err)
	}
	if err := remove(); err != nil {
		t.Fatalf("delete after the cancel: %v", err)
	}
	if _, err := planetest.Call(t, p.Operator.Jobs.GetJob, &tsunev1.GetJobRequest{JobId: job.Id}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("get of the deleted job: err = %v, want NOT_FOUND", err)
	}
	if merged := p.GitHub.Merged(); len(merged) != 0 {
		t.Errorf("merged = %v, want nothing", merged)
	}
}

func TestAJobThatAPersonHasToMergeIsDeletedWithNoCancel(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	job := handOver(t, p, p.Operator, highRisk)
	if _, err := planetest.Call(t, p.Operator.Jobs.DeleteJob, &tsunev1.DeleteJobRequest{JobId: job.Id}); err != nil {
		t.Fatalf("delete of a job that the merge gate held: %v", err)
	}
}

func opensPR(t *testing.T, p *planetest.Plane, runner *planetest.Runner, key string, number int) string {
	t.Helper()
	job := p.StartJob(t, planetest.NewJob(key))
	p.GitHub.SetBranchPR("tsune/"+job.Id, number, "OPEN", false)
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: fmt.Sprintf("Opened PR #%d", number)}})
	return p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_PR_READY).Job.Id
}

func TestJobsCarryTheirPullRequestLink(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := opensPR(t, p, p.NewRunner(t, "runner-1"), "linked", 42)
	const want = "https://github.com/owner/repo/pull/42"
	if got := p.Job(t, id).Job.PullRequest; got.GetUrl() != want || got.GetNumber() != 42 {
		t.Fatalf("job pull request = %v", got)
	}
	for name, request := range map[string]*tsunev1.ListJobsRequest{"list": {}, "board": board()} {
		if list := listed(t, p, request); len(list.Jobs) != 1 || list.Jobs[0].PullRequest.GetUrl() != want {
			t.Fatalf("%s = %v", name, list)
		}
	}
}

func TestRerunAndReplyRefuseWhenAnotherJobHoldsTheIssue(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.GitHub.SetIssue(42, "Broken login", "Login fails")
	runner := p.NewRunner(t, "runner-1")
	first := p.StartJob(t, issueJob("issue-a", 42))
	runner.Complete(t, runner.Next(t).RunID, broken)
	p.WaitForState(t, first.Id, tsunev1.JobState_JOB_STATE_FAILED)
	holder := p.StartJob(t, issueJob("issue-b", 42))

	for what, try := range map[string]func() error{
		"rerun": func() error { _, err := rerun(t, p, first.Id); return err },
		"reply": func() error { _, err := reply(t, p, first.Id, "again"); return err },
	} {
		err := try()
		if planetest.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s: err = %v, want failed_precondition", what, err)
		}
		message := err.Error()
		if !strings.Contains(message, holder.Id) || !strings.Contains(message, "owner/repo#42") || strings.Contains(message, "UNIQUE") || strings.Contains(message, "constraint") {
			t.Fatalf("%s: message = %q", what, message)
		}
	}
}
