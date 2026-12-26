package controlplane_test

import (
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/ship"
)

func TestAPersonAllowsAHeldPushFromTheStepThatHeldIt(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Steps(
		runnerv1.Step{Name: "checkout", Run: "true"}, runnerv1.Step{Name: "implement", Run: "true"}, runnerv1.Step{Name: "publish", Run: "true"},
	)})
	runner := p.NewRunner(t, "runner-1")
	allow := func(id, fromStep string) (*tsunev1.RerunJobResponse, error) {
		return planetest.Call(t, p.Operator.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: id, FromStep: fromStep, AllowHeldPush: true})
	}
	fail := func(request *runnerv1.RunRequest, held *runnerv1.PushHeld) {
		t.Helper()
		runner.Complete(t, request.RunID, runnerv1.Completion{
			State: string(runs.Failed), Error: "step publish: exit 1", FailedStep: "publish", PushHeld: held,
			Checkpoint: &runnerv1.Checkpoint{FailedStep: "publish", HeadSHA: "1111111", Patch: []byte("patch")},
		})
	}

	job := p.StartJob(t, planetest.NewJob("held-push"))
	first := runner.Next(t)
	if want := ship.DefaultPushGuard(); first.PushGuard == nil || !reflect.DeepEqual(*first.PushGuard, want) || first.PushAllowedBy != "" {
		t.Fatalf("push guard = %+v, allowed by %q; want the defaults and nobody", first.PushGuard, first.PushAllowedBy)
	}
	fail(first, &runnerv1.PushHeld{Findings: []string{"changes protected path go.mod"}})

	held := p.Job(t, job.Id).Job
	if held.State != tsunev1.JobState_JOB_STATE_FAILED || held.HeldPush.GetStep() != "publish" || strings.Join(held.HeldPush.GetFindings(), ";") != "changes protected path go.mod" {
		t.Fatalf("job = %v, want it failed with its held push", held)
	}
	for step, want := range map[string]string{"": "needs from_step", "implement": "no push was held at that step"} {
		if _, err := allow(job.Id, step); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), want) {
			t.Errorf("allow from %q: err = %v, want INVALID_ARGUMENT with %q", step, err, want)
		}
	}
	for _, record := range p.Log.Audit("job.push_allowed") {
		if record.Outcome == "succeeded" {
			t.Fatalf("a refused request is audited as allowed: %+v", record)
		}
	}

	allowed, err := allow(job.Id, "publish")
	if err != nil || allowed.Job.HeldPush != nil {
		t.Fatalf("job = %v, %v; want it running again with no held push", allowed, err)
	}
	records := p.Log.Audit("job.push_allowed")
	if last := len(records) - 1; last < 0 || records[last].Target != job.Id || records[last].Outcome != "succeeded" || records[last].ActorName != planetest.OperatorName {
		t.Fatalf("audit = %+v, want job.push_allowed by %s", records, planetest.OperatorName)
	}
	second := runner.Next(t)
	if want := []string{"changes protected path go.mod"}; !reflect.DeepEqual(second.PushAllowed, want) {
		t.Errorf("the run may push %q, want what the person saw: %q", second.PushAllowed, want)
	}
	if second.PushAllowedBy != planetest.OperatorName || second.ResumeFromStep != "publish" {
		t.Fatalf("request resumes from %q allowed by %q", second.ResumeFromStep, second.PushAllowedBy)
	}

	fail(second, nil)
	if _, err := allow(job.Id, "publish"); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("allow a push that was not held: err = %v", err)
	}
}

func TestACompletionWithAnInvalidHeldPushIsRefused(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.StartJob(t, planetest.NewJob("bad-held-push"))
	runner := p.NewRunner(t, "runner-1")
	ack := runner.Report(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), PushHeld: &runnerv1.PushHeld{}})
	if ack.Error == "" || ack.Retry {
		t.Fatalf("a held push with no findings was taken: %+v", ack)
	}
}
