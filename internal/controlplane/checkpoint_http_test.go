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

func TestRerunFromStepHTTP(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Steps(
		runnerv1.Step{Name: "checkout", Run: "true"},
		runnerv1.Step{Name: "implement", Run: "true"},
		runnerv1.Step{Name: "review", Run: "true"},
		runnerv1.Step{Name: "publish", Run: "true"},
	)})
	runner := p.NewRunner(t, "runner-1")
	rerun := func(id, fromStep string) (*jidokav1.RerunJobResponse, error) {
		return planetest.Call(t, p.Operator.Jobs.RerunJob, &jidokav1.RerunJobRequest{JobId: id, FromStep: fromStep})
	}

	job := p.StartJob(t, planetest.NewJob("resume-1"))
	run1 := runner.Next(t)
	runner.Complete(t, run1.RunID, runnerv1.Completion{
		State:      string(runs.Failed),
		Error:      "step review: exit 1",
		FailedStep: "review",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep:   "review",
			HeadSHA:      "1111111",
			Patch:        []byte("patch-data"),
			ControlFiles: map[string]string{"assumptions.md": "kept\n"},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "implement", Kind: "step", State: "succeeded"},
			{Name: "review", Kind: "step", State: "failed", Error: "exit 1"},
			{Name: "publish", Kind: "step", State: runnerv1.StageSkipped},
		},
	})

	if page := p.Job(t, job.Id); len(page.Runs) != 1 || page.Runs[0].FailedStep != "review" || !page.Runs[0].HasCheckpoint {
		t.Fatalf("runs = %v", page.Runs)
	}

	for _, tc := range []struct {
		step string
		want string
	}{
		{"checkout", "cannot resume from step"},
		{"nonexistent", "is not in pipeline"},
		{"publish", "after failed step"},
	} {
		_, err := rerun(job.Id, tc.step)
		if planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("from_step=%q: err = %v", tc.step, err)
		}
	}

	resumed, err := rerun(job.Id, "review")
	if err != nil || resumed.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun from_step = %v, err = %v", resumed, err)
	}
	run2 := runner.Next(t)
	if run2.ResumeFromStep != "review" || run2.Checkpoint == nil || string(run2.Checkpoint.Patch) != "patch-data" {
		t.Fatalf("run2 = %+v", run2)
	}

	runner.Complete(t, run2.RunID, runnerv1.Completion{
		State:      string(runs.Failed),
		Error:      "step checkout: exit 1",
		FailedStep: "checkout",
	})

	if _, err := rerun(job.Id, "review"); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "checkpoint") {
		t.Fatalf("expected INVALID_ARGUMENT without checkpoint, got %v", err)
	}

	full, err := rerun(job.Id, "")
	if err != nil || full.Job.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("full rerun = %v, err = %v", full, err)
	}
	if run3 := runner.Next(t); run3.ResumeFromStep != "" || run3.Checkpoint != nil {
		t.Fatalf("expected full rerun without resume state, got %+v", run3)
	}
}

func TestAPipelineWithNoCheckoutCannotResumeFromItsFirstStep(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Steps(
		runnerv1.Step{Name: "implement", Run: "true"},
		runnerv1.Step{Name: "review", Run: "true"},
	)})
	job := p.StartJob(t, planetest.NewJob("no-checkout"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{
		State: string(runs.Failed), Error: "step review: exit 1", FailedStep: "review",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "review", HeadSHA: "1111111", Patch: []byte("p")},
	})
	rerun := func(step string) error {
		_, err := planetest.Call(t, p.Operator.Jobs.RerunJob, &jidokav1.RerunJobRequest{JobId: job.Id, FromStep: step})
		return err
	}
	if err := rerun("implement"); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "use a full rerun instead") {
		t.Fatalf("resume from the first step: err = %v, want INVALID_ARGUMENT that names a full rerun", err)
	}
	if err := rerun("review"); err != nil {
		t.Fatalf("resume from the failed step: %v", err)
	}
}

func TestRerunWhileWaitingReturnsConflict(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Steps(
		runnerv1.Step{Name: "implement", Run: "true"},
		runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Proceed?"}},
	)})
	job := p.StartJob(t, planetest.NewJob("waiting-rerun"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Waiting), GateStep: "approve", Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "1111111"}})
	if state := p.Job(t, job.Id).Job.State; state != jidokav1.JobState_JOB_STATE_WAITING {
		t.Fatalf("state = %v, want waiting", state)
	}

	for _, step := range []string{"", "implement"} {
		if _, err := planetest.Call(t, p.Operator.Jobs.RerunJob, &jidokav1.RerunJobRequest{JobId: job.Id, FromStep: step}); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("rerun from %q while waiting: err = %v, want FAILED_PRECONDITION", step, err)
		}
	}
}
