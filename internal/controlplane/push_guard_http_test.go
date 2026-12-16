package controlplane

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// A push the guard held fails the job and waits for a person. Only a run again
// from the step that held it can allow it, and that run carries who did.
func TestAPersonAllowsAHeldPushFromTheStepThatHeldIt(t *testing.T) {
	f := newFixture(t)
	var audit bytes.Buffer
	f.server.auditLog = newAuditLogger(&audit)
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{
			{Name: "checkout", Run: "true"}, {Name: "implement", Run: "true"}, {Name: "publish", Run: "true"},
		}}},
		Files: map[string]string{},
	}
	f.server.factory = loaded
	f.server.engine.Factory = loaded
	assign := func(id string) *runnerv1.RunRequest {
		t.Helper()
		advance(t, f.server.engine, id)
		request, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
		if err != nil || request == nil {
			t.Fatalf("Assign = %+v, %v", request, err)
		}
		return request
	}
	allow := func(id, fromStep string) (*jidokav1.Job, error) {
		response, err := f.jobClient().RerunJob(t.Context(), withToken(connect.NewRequest(&jidokav1.RerunJobRequest{JobId: id, FromStep: fromStep, AllowHeldPush: true}), f.token))
		if err != nil {
			return nil, err
		}
		return response.Msg.Job, nil
	}
	fail := func(request *runnerv1.RunRequest, held *runnerv1.PushHeld) {
		t.Helper()
		f.mustComplete(t, f.token, request.RunID, runnerv1.Completion{
			State: string(runs.Failed), Error: "step publish: exit 1", FailedStep: "publish", PushHeld: held,
			Checkpoint: &runnerv1.Checkpoint{FailedStep: "publish", HeadSHA: "1111111", Patch: []byte("patch")},
		})
	}

	job := f.assign(t, "held-push")
	first := assign(job.ID)
	if want := ship.DefaultPushGuard(); first.PushGuard == nil || !reflect.DeepEqual(*first.PushGuard, want) || first.PushAllowedBy != "" {
		t.Fatalf("push guard = %+v, allowed by %q; want the defaults and nobody", first.PushGuard, first.PushAllowedBy)
	}
	fail(first, &runnerv1.PushHeld{Findings: []string{"changes protected path go.mod"}})

	held := f.jobDetail(t, job.ID).Job
	if held.State != jidokav1.JobState_JOB_STATE_FAILED || held.HeldPush.GetStep() != "publish" || strings.Join(held.HeldPush.GetFindings(), ";") != "changes protected path go.mod" {
		t.Fatalf("job = %v, want it failed with its held push", held)
	}
	for step, want := range map[string]string{"": "needs from_step", "implement": "no push was held at that step"} {
		if _, err := allow(job.ID, step); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), want) {
			t.Errorf("allow from %q: err = %v, want INVALID_ARGUMENT with %q", step, err, want)
		}
	}
	if hasAudit(parseAuditRecords(t, audit.String()), "job.push_allowed", job.ID, "") {
		t.Fatal("a refused request is audited as allowed")
	}

	allowed, err := allow(job.ID, "publish")
	if err != nil || allowed.HeldPush != nil {
		t.Fatalf("job = %v, %v; want it running again with no held push", allowed, err)
	}
	if !hasAudit(parseAuditRecords(t, audit.String()), "job.push_allowed", job.ID, "runner-1") {
		t.Fatalf("audit = %s, want job.push_allowed by runner-1", audit.String())
	}
	second := assign(job.ID)
	if second.PushAllowedBy != "runner-1" || second.ResumeFromStep != "publish" {
		t.Fatalf("request resumes from %q allowed by %q", second.ResumeFromStep, second.PushAllowedBy)
	}

	// This time another reason failed the step, so there is no push to allow.
	fail(second, nil)
	if _, err := allow(job.ID, "publish"); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("allow a push that was not held: err = %v", err)
	}
}

func TestACompletionWithAnInvalidHeldPushIsRefused(t *testing.T) {
	f := newFixture(t)
	job := f.assign(t, "bad-held-push")
	advance(t, f.server.engine, job.ID)
	request, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"claude", runnerv1.StepsHarness}})
	if err != nil || request == nil {
		t.Fatalf("Assign = %+v, %v", request, err)
	}
	if err := f.server.engine.Complete(t.Context(), request.RunID, runnerv1.Completion{State: string(runs.Failed), PushHeld: &runnerv1.PushHeld{}}); err == nil {
		t.Fatal("a held push with no findings was taken")
	}
}
