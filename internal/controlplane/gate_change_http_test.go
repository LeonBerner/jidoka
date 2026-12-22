package controlplane

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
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

func pauseWithChange(t *testing.T, f *fixture, key string) (jobstore.Job, string) {
	t.Helper()
	created := f.run(t, key)
	if _, err := f.store.QueueRun(t.Context(), created.Id, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	return pauseNextRun(t, f)
}

func pauseNextRun(t *testing.T, f *fixture) (jobstore.Job, string) {
	t.Helper()
	request, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || request == nil {
		t.Fatalf("assign = %+v, %v", request, err)
	}
	f.mustComplete(t, f.token, request.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: changeCommit, Patch: []byte(changePatch), Worktree: []byte(changeWorktree)},
	})
	job, err := f.store.Job(t.Context(), request.JobID)
	if err != nil {
		t.Fatal(err)
	}
	return job, request.RunID
}

func (f *fixture) gateChange(t *testing.T, id string) (*jidokav1.GetGateChangeResponse, error) {
	t.Helper()
	response, err := f.jobClient().GetGateChange(t.Context(), withToken(connect.NewRequest(&jidokav1.GetGateChangeRequest{JobId: id}), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (f *fixture) sendBack(t *testing.T, request *jidokav1.SendBackGateRequest) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().SendBackGate(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func gatedFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	loaded := gatedFactory()
	f.server.factory, f.server.engine.Factory = loaded, loaded
	return f
}

func TestAGateShowsCommittedAndUncommittedChangesApart(t *testing.T) {
	f := gatedFixture(t)
	if _, err := f.gateChange(t, "j_missing"); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v, want NOT_FOUND", err)
	}
	working := f.run(t, "change-working")
	if _, err := f.gateChange(t, working.Id); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a working job: %v, want FAILED_PRECONDITION", err)
	}
	waiting, run := pauseWithChange(t, f, "change-waiting")
	change, err := f.gateChange(t, waiting.ID)
	if err != nil {
		t.Fatal(err)
	}
	if change.RunId != run || len(change.Commits) != 1 || len(change.Uncommitted) != 1 {
		t.Fatalf("change = %v", change)
	}
	commit, notes := change.Commits[0], change.Uncommitted[0]
	if commit.Sha != changeCommit || commit.Subject != "Load the config once" || len(commit.Files) != 1 || commit.Files[0].Kind != jidokav1.FileChangeKind_FILE_CHANGE_KIND_MODIFIED {
		t.Fatalf("commit = %v", commit)
	}
	if hunk := commit.Files[0].Hunks[0]; hunk.OldStart != 10 || hunk.NewStart != 10 || len(hunk.Lines) != 4 || hunk.Lines[1] != "-\treturn err" {
		t.Fatalf("hunk = %v", hunk)
	}
	if notes.Path != "notes.md" || notes.Kind != jidokav1.FileChangeKind_FILE_CHANGE_KIND_ADDED {
		t.Fatalf("uncommitted = %v", notes)
	}
	if got := f.getJob(t, waiting.ID).Gate.GetSendBackTo(); got != "spec" {
		t.Fatalf("send_back_to = %q, want spec", got)
	}
}

func TestSendBackGateResumesTheJobWithItsCommentsInThePrompt(t *testing.T) {
	f := gatedFixture(t)
	var audit bytes.Buffer
	f.server.auditLog = newAuditLogger(&audit)
	waiting, run := pauseWithChange(t, f, "back")
	sent, err := f.sendBack(t, &jidokav1.SendBackGateRequest{JobId: waiting.ID, Message: " Two things. ", RunId: run, Comments: []*jidokav1.LineComment{
		{Commit: changeCommit, Path: "config.go", Line: 11, Body: "Wrap the error."},
		{Commit: changeCommit, Path: "config.go", Line: 11, Side: jidokav1.DiffSide_DIFF_SIDE_OLD, Body: "Why did this go?"},
		{Path: "notes.md", Line: 1, Side: jidokav1.DiffSide_DIFF_SIDE_NEW, Body: "Drop this file."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if sent.State != jidokav1.JobState_JOB_STATE_QUEUED || sent.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_SENT_BACK || sent.Gate.GetDecidedBy() != "runner-1" || sent.Gate.GetReason() != "Two things." {
		t.Fatalf("sent back = %v", sent)
	}
	if !hasAudit(parseAuditRecords(t, audit.String()), "gate.sent_back", waiting.ID, "runner-1") {
		t.Fatalf("no audit record in %s", audit.String())
	}
	if got := f.getJob(t, waiting.ID).Gate.GetSendBackTo(); got != "" {
		t.Fatalf("send_back_to = %q on a job that works", got)
	}
	entries, err := f.store.Entries(t.Context(), waiting.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := entries[len(entries)-1]; last.Author != "runner-1" {
		t.Fatalf("last entry = %+v", last)
	}

	if _, err := f.store.QueueRun(t.Context(), waiting.ID, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	resumed, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || resumed == nil {
		t.Fatalf("assign = %+v, %v", resumed, err)
	}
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
	f := gatedFixture(t)
	working := f.run(t, "refuse-working")
	if _, err := f.sendBack(t, &jidokav1.SendBackGateRequest{JobId: working.Id, Message: "Again."}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a working job: %v, want FAILED_PRECONDITION", err)
	}
	if _, err := f.sendBack(t, &jidokav1.SendBackGateRequest{JobId: "j_missing", Message: "Again."}); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v, want NOT_FOUND", err)
	}
	waiting, run := pauseWithChange(t, f, "refuse-waiting")
	on := func(change func(*jidokav1.LineComment)) []*jidokav1.LineComment {
		comment := &jidokav1.LineComment{Commit: changeCommit, Path: "config.go", Line: 11, Body: "Wrap it."}
		change(comment)
		return []*jidokav1.LineComment{comment}
	}
	fine := func(*jidokav1.LineComment) {}
	long := func(c *jidokav1.LineComment) { c.Body = strings.Repeat("a", maxReplyBytes) }
	var many []*jidokav1.LineComment
	for range maxSendBackBytes / maxReplyBytes {
		many = append(many, on(long)...)
	}
	for name, test := range map[string]struct {
		request *jidokav1.SendBackGateRequest
		code    connect.Code
		says    string
	}{
		"nothing to change":    {&jidokav1.SendBackGateRequest{Message: " \n"}, connect.CodeInvalidArgument, "say what to change"},
		"a long message":       {&jidokav1.SendBackGateRequest{Message: strings.Repeat("a", maxReplyBytes+1)}, connect.CodeInvalidArgument, "at most 4096 bytes"},
		"too many comments":    {&jidokav1.SendBackGateRequest{RunId: run, Comments: make([]*jidokav1.LineComment, maxSendBackComments+1)}, connect.CodeInvalidArgument, "at most 50 comments"},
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
		test.request.JobId = waiting.ID
		if _, err := f.sendBack(t, test.request); codeOf(err) != test.code || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %s with %q", name, err, test.code, test.says)
		}
	}
	pipeline := f.server.factory.Pipelines["default"]
	pipeline.SendBackTo = nil
	f.server.factory.Pipelines["default"] = pipeline
	if _, err := f.sendBack(t, &jidokav1.SendBackGateRequest{JobId: waiting.ID, Message: "Again."}); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "send_back_to") {
		t.Errorf("a gate with no step to go back to: %v, want FAILED_PRECONDITION", err)
	}
	if job, err := f.store.Job(t.Context(), waiting.ID); err != nil || job.State != jobs.Waiting {
		t.Fatalf("job = %+v, %v; want it to wait still", job, err)
	}
	if response := f.call(t, http.MethodPost, "/api/jidoka.v1.JobService/SendBackGate", f.token, []byte("{bad")); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed json = %d", response.Code)
	}
}

func TestAQuotedLineHidesItsSecretsAndIsCut(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	change := ship.Change{Uncommitted: []ship.FileChange{{Path: "env.sh", Hunks: []ship.Hunk{{NewStart: 1, Lines: []string{"+export TOKEN=" + secret, "+" + strings.Repeat("x", 2*maxQuotedLine)}}}}}}
	for line, check := range map[int32]func(string) bool{
		1: func(code string) bool { return strings.Contains(code, "export") && !strings.Contains(code, secret) },
		2: func(code string) bool { return len(code) < maxQuotedLine+50 },
	} {
		about, err := lineComment(change, &jidokav1.LineComment{Path: "env.sh", Line: line, Body: "Remove this."})
		if err != nil || !check(about.Code) {
			t.Errorf("line %d = %q, %v", line, about.Code, err)
		}
	}
}
