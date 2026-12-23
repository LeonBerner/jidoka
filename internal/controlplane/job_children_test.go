package controlplane

import (
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestBuildChildStepsApprovedThenCancelledKeepsPostGateStepsSkipped(t *testing.T) {
	pipeline := []stepView{
		{Name: "plan"},
		{Name: "approve"},
		{Name: "apply"},
	}
	runs := []runstore.Run{
		{
			ID:     "run_1",
			Status: runs.Waiting,
			Stages: []runnerv1.StageResult{
				{Name: "plan", Kind: "step", State: "succeeded", DurationMillis: 1200},
				{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
				{Name: "apply", Kind: "step", State: runnerv1.StageSkipped},
			},
		},
	}

	resumingChild := jobstore.Job{Job: jobs.Job{
		State: jobs.Working,
		Gate:  &jobs.Gate{Step: "approve", Decision: jobs.Approved},
	}}
	wantResuming := []childStepView{
		{Name: "plan", State: "succeeded", DurationMillis: 1200},
		{Name: "approve", State: "approved"},
		{Name: "apply", State: "pending"},
	}
	if got := buildChildSteps(pipeline, resumingChild, runs, nil, false); !slices.Equal(got, wantResuming) {
		t.Fatalf("resuming child steps = %+v, want %+v", got, wantResuming)
	}

	cancelledChild := jobstore.Job{Job: jobs.Job{
		State: jobs.Cancelled,
		Gate:  &jobs.Gate{Step: "approve", Decision: jobs.Approved},
	}}
	wantCancelled := []childStepView{
		{Name: "plan", State: "succeeded", DurationMillis: 1200},
		{Name: "approve", State: "approved"},
		{Name: "apply", State: "skipped"},
	}
	if got := buildChildSteps(pipeline, cancelledChild, runs, nil, false); !slices.Equal(got, wantCancelled) {
		t.Fatalf("cancelled-after-approval child steps = %+v, want %+v", got, wantCancelled)
	}
}

func TestBuildChildStepsRunsTheStepsBeforeAGateAgainWhenItIsSentBack(t *testing.T) {
	pipeline := []stepView{{Name: "checkout"}, {Name: "plan"}, {Name: "check"}, {Name: "approve"}, {Name: "apply"}}
	paused := runstore.Run{ID: "run_1", Status: runs.Waiting, Stages: []runnerv1.StageResult{
		{Name: "checkout", State: "succeeded"}, {Name: "plan", State: "succeeded"}, {Name: "check", State: "succeeded"},
		{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting}, {Name: "apply", State: runnerv1.StageSkipped},
	}}
	child := jobstore.Job{Job: jobs.Job{State: jobs.Working, Gate: &jobs.Gate{Decision: jobs.SentBack}}}
	states := func(history []runstore.Run, started []string) string {
		var found []string
		for _, step := range buildChildSteps(pipeline, child, history, started, false) {
			found = append(found, step.Name+":"+step.State)
		}
		return strings.Join(found, " ")
	}
	if got, want := states([]runstore.Run{paused}, nil), "checkout:succeeded plan:succeeded check:succeeded approve:pending apply:pending"; got != want {
		t.Fatalf("before the next run: %s, want %s", got, want)
	}
	again := runstore.Run{ID: "run_2", Status: runs.Running, ResumeFromStep: "plan"}
	if got, want := states([]runstore.Run{paused, again}, []string{"checkout", "plan"}), "checkout:succeeded plan:running check:pending approve:pending apply:pending"; got != want {
		t.Fatalf("while the next run works: %s, want %s", got, want)
	}
}
