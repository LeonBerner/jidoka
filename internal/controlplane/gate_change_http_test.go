package controlplane_test

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/runs"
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
	return p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_WAITING).Job.Id, run.RunID
}

func TestAGateShowsCommittedAndUncommittedChangesApart(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	change := func(id string) (*jidokav1.GetGateChangeResponse, error) {
		return planetest.Call(t, p.Operator.Jobs.GetGateChange, &jidokav1.GetGateChangeRequest{JobId: id})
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
	if commit.Sha != changeCommit || commit.Subject != "Load the config once" || len(commit.Files) != 1 || commit.Files[0].Kind != jidokav1.FileChangeKind_FILE_CHANGE_KIND_MODIFIED {
		t.Fatalf("commit = %v", commit)
	}
	if hunk := commit.Files[0].Hunks[0]; hunk.OldStart != 10 || hunk.NewStart != 10 || len(hunk.Lines) != 4 || hunk.Lines[1] != "-\treturn err" {
		t.Fatalf("hunk = %v", hunk)
	}
	if notes.Path != "notes.md" || notes.Kind != jidokav1.FileChangeKind_FILE_CHANGE_KIND_ADDED {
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
	sent := planetest.Must(t, p.Operator.Jobs.SendBackGate, &jidokav1.SendBackGateRequest{JobId: waiting, Message: " Two things. ", RunId: run, Comments: []*jidokav1.LineComment{
		{Commit: changeCommit, Path: "config.go", Line: 11, Body: "Wrap the error."},
		{Commit: changeCommit, Path: "config.go", Line: 11, Side: jidokav1.DiffSide_DIFF_SIDE_OLD, Body: "Why did this go?"},
		{Path: "notes.md", Line: 1, Side: jidokav1.DiffSide_DIFF_SIDE_NEW, Body: "Drop this file."},
	}}).Job
	if sent.State != jidokav1.JobState_JOB_STATE_QUEUED || sent.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_SENT_BACK || sent.Gate.GetDecidedBy() != planetest.OperatorName || sent.Gate.GetReason() != "Two things." {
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
	sendBack := func(request *jidokav1.SendBackGateRequest) error {
		_, err := planetest.Call(t, p.Operator.Jobs.SendBackGate, request)
		return err
	}
	if err := sendBack(&jidokav1.SendBackGateRequest{JobId: isWorkedOn(t, p, runner), Message: "Again."}); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a working job: %v, want FAILED_PRECONDITION", err)
	}
	if err := sendBack(&jidokav1.SendBackGateRequest{JobId: "j_missing", Message: "Again."}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v, want NOT_FOUND", err)
	}
	waiting, run := waitsWithAChange(t, p, runner)
	on := func(change func(*jidokav1.LineComment)) []*jidokav1.LineComment {
		comment := &jidokav1.LineComment{Commit: changeCommit, Path: "config.go", Line: 11, Body: "Wrap it."}
		change(comment)
		return []*jidokav1.LineComment{comment}
	}
	fine := func(*jidokav1.LineComment) {}
	long := func(c *jidokav1.LineComment) { c.Body = strings.Repeat("a", 4096) }
	var many []*jidokav1.LineComment
	for range 24576 / 4096 {
		many = append(many, on(long)...)
	}
	for name, test := range map[string]struct {
		request *jidokav1.SendBackGateRequest
		code    connect.Code
		says    string
	}{
		"nothing to change":    {&jidokav1.SendBackGateRequest{Message: " \n"}, connect.CodeInvalidArgument, "say what to change"},
		"a long message":       {&jidokav1.SendBackGateRequest{Message: strings.Repeat("a", 4096+1)}, connect.CodeInvalidArgument, "at most 4096 bytes"},
		"too many comments":    {&jidokav1.SendBackGateRequest{RunId: run, Comments: make([]*jidokav1.LineComment, 50+1)}, connect.CodeInvalidArgument, "at most 50 comments"},
		"too much text":        {&jidokav1.SendBackGateRequest{RunId: run, Comments: many}, connect.CodeInvalidArgument, "at most 24576 bytes"},
		"no run":               {&jidokav1.SendBackGateRequest{Comments: on(fine)}, connect.CodeInvalidArgument, "need the run_id"},
		"another run":          {&jidokav1.SendBackGateRequest{RunId: "run_before", Comments: on(fine)}, connect.CodeFailedPrecondition, "read the change again"},
		"an empty comment":     {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Body = " " })}, connect.CodeInvalidArgument, "is empty"},
		"another commit":       {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Commit = "abc" })}, connect.CodeInvalidArgument, `no commit "abc"`},
		"the wrong part":       {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Commit = "" })}, connect.CodeInvalidArgument, "does not show line 11"},
		"a line not shown":     {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Line = 40 })}, connect.CodeInvalidArgument, "does not show line 40"},
		"a line on that side":  {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Line, c.Side = 12, jidokav1.DiffSide_DIFF_SIDE_OLD })}, connect.CodeInvalidArgument, "does not show line 12"},
		"a negative line":      {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Line = -1 })}, connect.CodeInvalidArgument, "does not show line -1"},
		"a file not in change": {&jidokav1.SendBackGateRequest{RunId: run, Comments: on(func(c *jidokav1.LineComment) { c.Path = "main.go" })}, connect.CodeInvalidArgument, "main.go"},
	} {
		test.request.JobId = waiting
		if err := sendBack(test.request); planetest.CodeOf(err) != test.code || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %s with %q", name, err, test.code, test.says)
		}
	}
	request := planetest.NewJob("refuse-no-way-back")
	request.Pipeline = "no-way-back"
	if err := sendBack(&jidokav1.SendBackGateRequest{JobId: waitsAtTheSpec(t, p, runner, request, "spec"), Message: "Again."}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "send_back_to") {
		t.Errorf("a gate with no step to go back to: %v, want FAILED_PRECONDITION", err)
	}
	if state := p.Job(t, waiting).Job.State; state != jidokav1.JobState_JOB_STATE_WAITING {
		t.Fatalf("job = %s; want it to wait still", state)
	}
	if answer := p.Operator.Post(t, "/api/jidoka.v1.JobService/SendBackGate", []byte("{bad")); answer.Status != http.StatusBadRequest {
		t.Fatalf("malformed json = %d", answer.Status)
	}
}
