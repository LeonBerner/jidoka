package controlplane_test

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const changeCommit = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d"

const changePatch = "From " + changeCommit + ` Mon Sep 17 00:00:00 2001
From: Job <job@example.com>
Date: Tue, 1 Dec 2026 10:00:00 +0000
Subject: [PATCH] Load the config once

---
 config.go | 3 ++-
 1 file changed, 2 insertions(+), 1 deletion(-)

diff --git a/config.go b/config.go
index 111..222 100644
--- a/config.go
+++ b/config.go
@@ -10,2 +10,3 @@ func Load() error {
 	data, err := read()
-	return err
+	if err != nil { return err }
+	return parse(data)
-- 
2.56.1

`

const changeWorktree = `diff --git a/notes.md b/notes.md
new file mode 100644
index 000..333
--- /dev/null
+++ b/notes.md
@@ -0,0 +1 @@
+Remember the docs.
`

func isWorkedOn(t *testing.T, p *planetest.Plane, runner *planetest.Runner) string {
	t.Helper()
	job := p.StartJob(t, planetest.NewJob("worked-on"))
	if run := runner.Next(t); run.JobID != job.Id {
		t.Fatalf("run = %+v, want one of job %s", run, job.Id)
	}
	return job.Id
}

func waitsWithAChange(t *testing.T, p *planetest.Plane, runner *planetest.Runner) (jobID, runID string) {
	t.Helper()
	job := p.StartJob(t, planetest.NewJob("changed"))
	run := runner.Next(t)
	if run.JobID != job.Id {
		t.Fatalf("run = %+v, want one of job %s", run, job.Id)
	}
	runner.Complete(t, run.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: changeCommit, Patch: []byte(changePatch), Worktree: []byte(changeWorktree)},
	})
	return p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING).Job.Id, run.RunID
}

func TestAGateShowsCommittedAndUncommittedChangesApart(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	change := func(id string) (*tsunev1.GetGateChangeResponse, error) {
		return planetest.Call(t, p.Operator.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: id})
	}
	runner := p.NewRunner(t, "runner-1")
	if _, err := change("j_missing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v, want NOT_FOUND", err)
	}
	if _, err := change(isWorkedOn(t, p, runner)); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a working job: %v, want FAILED_PRECONDITION", err)
	}
	waiting, run := waitsWithAChange(t, p, runner)
	shown, err := change(waiting)
	if err != nil {
		t.Fatal(err)
	}
	if shown.RunId != run || len(shown.Commits) != 1 || len(shown.Uncommitted) != 1 {
		t.Fatalf("change = %v", shown)
	}
	commit, notes := shown.Commits[0], shown.Uncommitted[0]
	if commit.Sha != changeCommit || commit.Subject != "Load the config once" || len(commit.Files) != 1 || commit.Files[0].Kind != tsunev1.FileChangeKind_FILE_CHANGE_KIND_MODIFIED {
		t.Fatalf("commit = %v", commit)
	}
	if hunk := commit.Files[0].Hunks[0]; hunk.OldStart != 10 || hunk.NewStart != 10 || len(hunk.Lines) != 4 || hunk.Lines[1] != "-\treturn err" {
		t.Fatalf("hunk = %v", hunk)
	}
	if notes.Path != "notes.md" || notes.Kind != tsunev1.FileChangeKind_FILE_CHANGE_KIND_ADDED {
		t.Fatalf("uncommitted = %v", notes)
	}
	if got := p.Job(t, waiting).Job.Gate.GetSendBackTo(); got != "spec" {
		t.Fatalf("send_back_to = %q, want spec", got)
	}
}

func TestSendBackGateResumesTheJobWithItsCommentsInThePrompt(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	waiting, run := waitsWithAChange(t, p, runner)
	sent := planetest.Must(t, p.Operator.Jobs.SendBackGate, &tsunev1.SendBackGateRequest{JobId: waiting, Message: " Two things. ", RunId: run, Comments: []*tsunev1.LineComment{
		{Commit: changeCommit, Path: "config.go", Line: 11, Body: "Wrap the error."},
		{Commit: changeCommit, Path: "config.go", Line: 11, Side: tsunev1.DiffSide_DIFF_SIDE_OLD, Body: "Why did this go?"},
		{Path: "notes.md", Line: 1, Side: tsunev1.DiffSide_DIFF_SIDE_NEW, Body: "Drop this file."},
	}}).Job
	if sent.State != tsunev1.JobState_JOB_STATE_QUEUED || sent.Gate.GetDecision() != tsunev1.GateDecision_GATE_DECISION_SENT_BACK || sent.Gate.GetDecidedBy() != planetest.OperatorName || sent.Gate.GetReason() != "Two things." {
		t.Fatalf("sent back = %v", sent)
	}
	if !audited(p, "gate.sent_back", waiting, planetest.OperatorName) {
		t.Fatalf("no audit record in %+v", p.Log.Audit("gate.sent_back"))
	}
	if got := p.Job(t, waiting).Job.Gate.GetSendBackTo(); got != "" {
		t.Fatalf("send_back_to = %q on a job that works", got)
	}
	history := p.Job(t, waiting).History
	if last := history[len(history)-1]; last.Author != planetest.OperatorName {
		t.Fatalf("last entry = %+v", last)
	}

	resumed := runner.Next(t)
	if resumed.ResumeFromStep != "spec" || resumed.Checkpoint == nil || string(resumed.Checkpoint.Patch) != changePatch || string(resumed.Checkpoint.Worktree) != changeWorktree {
		t.Fatalf("resumed = %+v", resumed)
	}
	want := `Sent back gate "approve-spec" to step "spec": Two things.

config.go, line 11, in commit 1a2b3c4d5e6f:
> if err != nil { return err }
Wrap the error.

config.go, line 11 before the change, in commit 1a2b3c4d5e6f:
> return err
Why did this go?

notes.md, line 1, not committed:
> Remember the docs.
Drop this file.`
	if !strings.Contains(resumed.Prompt, want) {
		t.Fatalf("prompt = %s\nwant it to hold %s", resumed.Prompt, want)
	}
}

func TestSendBackGateRefusesWhatItCannotPlace(t *testing.T) {
	noWayBack := gated()
	noWayBack.Name, noWayBack.SendBackTo = "no-way-back", nil
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated(), noWayBack)})
	runner := p.NewRunner(t, "runner-1")
	sendBack := func(request *tsunev1.SendBackGateRequest) error {
		_, err := planetest.Call(t, p.Operator.Jobs.SendBackGate, request)
		return err
	}
	if err := sendBack(&tsunev1.SendBackGateRequest{JobId: isWorkedOn(t, p, runner), Message: "Again."}); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a working job: %v, want FAILED_PRECONDITION", err)
	}
	if err := sendBack(&tsunev1.SendBackGateRequest{JobId: "j_missing", Message: "Again."}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v, want NOT_FOUND", err)
	}
	waiting, run := waitsWithAChange(t, p, runner)
	on := func(change func(*tsunev1.LineComment)) []*tsunev1.LineComment {
		comment := &tsunev1.LineComment{Commit: changeCommit, Path: "config.go", Line: 11, Body: "Wrap it."}
		change(comment)
		return []*tsunev1.LineComment{comment}
	}
	fine := func(*tsunev1.LineComment) {}
	long := func(c *tsunev1.LineComment) { c.Body = strings.Repeat("a", 4096) }
	var many []*tsunev1.LineComment
	for range 24576 / 4096 {
		many = append(many, on(long)...)
	}
	for name, test := range map[string]struct {
		request *tsunev1.SendBackGateRequest
		code    connect.Code
		says    string
	}{
		"nothing to change":    {&tsunev1.SendBackGateRequest{Message: " \n"}, connect.CodeInvalidArgument, "say what to change"},
		"a long message":       {&tsunev1.SendBackGateRequest{Message: strings.Repeat("a", 4096+1)}, connect.CodeInvalidArgument, "at most 4096 bytes"},
		"too many comments":    {&tsunev1.SendBackGateRequest{RunId: run, Comments: make([]*tsunev1.LineComment, 50+1)}, connect.CodeInvalidArgument, "at most 50 comments"},
		"too much text":        {&tsunev1.SendBackGateRequest{RunId: run, Comments: many}, connect.CodeInvalidArgument, "at most 24576 bytes"},
		"no run":               {&tsunev1.SendBackGateRequest{Comments: on(fine)}, connect.CodeInvalidArgument, "need the run_id"},
		"another run":          {&tsunev1.SendBackGateRequest{RunId: "run_before", Comments: on(fine)}, connect.CodeFailedPrecondition, "read the change again"},
		"an empty comment":     {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Body = " " })}, connect.CodeInvalidArgument, "is empty"},
		"another commit":       {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Commit = "abc" })}, connect.CodeInvalidArgument, `no commit "abc"`},
		"the wrong part":       {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Commit = "" })}, connect.CodeInvalidArgument, "does not show line 11"},
		"a line not shown":     {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Line = 40 })}, connect.CodeInvalidArgument, "does not show line 40"},
		"a line on that side":  {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Line, c.Side = 12, tsunev1.DiffSide_DIFF_SIDE_OLD })}, connect.CodeInvalidArgument, "does not show line 12"},
		"a negative line":      {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Line = -1 })}, connect.CodeInvalidArgument, "does not show line -1"},
		"a file not in change": {&tsunev1.SendBackGateRequest{RunId: run, Comments: on(func(c *tsunev1.LineComment) { c.Path = "main.go" })}, connect.CodeInvalidArgument, "main.go"},
	} {
		test.request.JobId = waiting
		if err := sendBack(test.request); planetest.CodeOf(err) != test.code || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %s with %q", name, err, test.code, test.says)
		}
	}
	request := planetest.NewJob("refuse-no-way-back")
	request.Pipeline = "no-way-back"
	if err := sendBack(&tsunev1.SendBackGateRequest{JobId: waitsAtTheSpec(t, p, runner, request, "spec"), Message: "Again."}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "send_back_to") {
		t.Errorf("a gate with no step to go back to: %v, want FAILED_PRECONDITION", err)
	}
	if state := p.Job(t, waiting).Job.State; state != tsunev1.JobState_JOB_STATE_WAITING {
		t.Fatalf("job = %s; want it to wait still", state)
	}
	if answer := p.Operator.Post(t, "/api/tsune.v1.JobService/SendBackGate", []byte("{bad")); answer.Status != http.StatusBadRequest {
		t.Fatalf("malformed json = %d", answer.Status)
	}
}

func TestAGateWithNoSavedChangeSaysToCancelTheJob(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	waiting, run := waitsWithAChange(t, p, p.NewRunner(t, "runner-1"))
	if _, err := p.Stores.Database.Pool().ExecContext(t.Context(), `DELETE FROM run_checkpoints`); err != nil {
		t.Fatal(err)
	}
	for name, ask := range map[string]func() error{
		"read": func() error {
			_, err := planetest.Call(t, p.Operator.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: waiting})
			return err
		},
		"approve": func() error {
			_, err := planetest.Call(t, p.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: waiting, RunId: run})
			return err
		},
		"send back": func() error {
			_, err := planetest.Call(t, p.Operator.Jobs.SendBackGate, &tsunev1.SendBackGateRequest{JobId: waiting, RunId: run, Message: "Again."})
			return err
		},
	} {
		if err := ask(); err == nil || !strings.Contains(err.Error(), "Cancel the job and run it again.") {
			t.Errorf("%s: %v, want it to say what to do", name, err)
		}
	}
	if job := planetest.Must(t, p.Operator.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: waiting}).Job; job.State != tsunev1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("the job is %s, want it cancelled", job.State)
	}
	planetest.Must(t, p.Operator.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: waiting})
}

func TestAGateShowsWhereTheWorkStartsAndTakesACommentOnAMerge(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("merged"))
	run := runner.Next(t)
	const own, main = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	diff := "diff --git a/auth.go b/auth.go\n--- a/auth.go\n+++ b/auth.go\n@@ -7 +7 @@\n-check(user)\n+allow(user)\n"
	merge := contract.SaveMerge(changeCommit, "tree 1\nparent "+own+"\nparent "+main+"\n\nMerge main\n", []contract.ParentChange{{SHA: own}, {SHA: main, Diff: diff}})
	runner.Complete(t, run.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: changeCommit, Patch: []byte(merge), Start: &runnerv1.WorkStart{BaseBranch: "main", SHA: main, Behind: 3}},
	})
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING)
	shown := planetest.Must(t, p.Operator.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: job.Id})
	if start := shown.Start; start.GetBaseBranch() != "main" || start.GetSha() != main || start.GetBehind() != 3 {
		t.Errorf("start = %v", start)
	}
	if len(shown.Commits) != 1 || len(shown.Commits[0].Files) != 0 || len(shown.Commits[0].Parents) != 2 || shown.Commits[0].Parents[1].Sha != main || len(shown.Commits[0].Parents[1].Files) != 1 {
		t.Fatalf("commits = %v, want one merge with its files against its second parent", shown.Commits)
	}
	about := func(parent string) *tsunev1.SendBackGateRequest {
		return &tsunev1.SendBackGateRequest{JobId: job.Id, RunId: shown.RunId, Comments: []*tsunev1.LineComment{{Commit: changeCommit, Parent: parent, Path: "auth.go", Line: 7, Body: "Keep the check."}}}
	}
	for _, parent := range []string{"", own} {
		if _, err := planetest.Call(t, p.Operator.Jobs.SendBackGate, about(parent)); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("a comment against %q: %v, want INVALID_ARGUMENT", parent, err)
		}
	}
	planetest.Must(t, p.Operator.Jobs.SendBackGate, about(main))
	if prompt := runner.Next(t).Prompt; !strings.Contains(prompt, "against its parent bbbbbbbbbbbb") || !strings.Contains(prompt, "> allow(user)") {
		t.Errorf("the prompt does not have the comment:\n%s", prompt)
	}
}

func TestAGateSaysWhenTheWorkspaceHasNoRepository(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	for name, test := range map[string]struct {
		head string
		want bool
	}{
		"no repository":                    {"", true},
		"a repository and no file changed": {changeCommit, false},
	} {
		job := p.StartJob(t, planetest.NewJob(name))
		runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{
			State: string(runs.Waiting), GateStep: "approve-spec",
			Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: test.head},
		})
		p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING)
		shown := planetest.Must(t, p.Operator.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: job.Id})
		if shown.NoRepository != test.want || len(shown.Commits)+len(shown.Uncommitted) != 0 {
			t.Errorf("%s: the gate shows %v, want no_repository = %t and no change", name, shown, test.want)
		}
		planetest.Must(t, p.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job.Id, RunId: shown.RunId})
		runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Succeeded)})
	}
}

func TestAGateShowsAMergeWhoseBaseBranchIsNotUTF8(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	job, runner := p.StartJob(t, planetest.NewJob("merged")), p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	own, main := strings.Repeat("3", 40), strings.Repeat("4", 40)
	merge := contract.SaveMerge(changeCommit, "tree "+own+"\n\nMerge\n", []contract.ParentChange{{SHA: own}, {SHA: main, BaseBranch: "caf\xe9", Diff: changeWorktree}})
	runner.Complete(t, run.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: changeCommit, Patch: []byte(merge), Start: &runnerv1.WorkStart{BaseBranch: "caf\xe9", SHA: main, Behind: 3}},
	})
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING)
	shown := planetest.Must(t, p.Operator.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: job.Id})
	const name = "caf\uFFFD"
	if parent, start := shown.Commits[0].Parents[1].BaseBranch, shown.Start.GetBaseBranch(); parent != name || start != name {
		t.Fatalf("the base branch is %q at the parent and %q at the start, want %q", parent, start, name)
	}
}

func TestAGateSaysWhichParentOfAMergeIsOnTheBaseBranch(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	job, runner := p.StartJob(t, planetest.NewJob("merged")), p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	own, main := strings.Repeat("3", 40), strings.Repeat("4", 40)
	merge := contract.SaveMerge(changeCommit, "tree "+own+"\n\nMerge main\n", []contract.ParentChange{{SHA: own}, {SHA: main, BaseBranch: "main", Diff: changeWorktree}})
	runner.Complete(t, run.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: changeCommit, Patch: []byte(merge)},
	})
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING)
	parents := planetest.Must(t, p.Operator.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: job.Id}).Commits[0].Parents
	if len(parents) != 2 || parents[0].BaseBranch != "" || parents[1].BaseBranch != "main" || len(parents[1].Files) != 1 {
		t.Fatalf("the parents = %v, want the second one on main", parents)
	}
}
