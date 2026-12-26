package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/orchestrator"
	"github.com/LeonBerner/tsune/internal/runs"
)

func twoGates(t *testing.T) (*engine.Engine, record.Job) {
	t.Helper()
	e := newEngine(t)
	factoryOf(e).Pipelines["default"] = factory.Pipeline{
		Name:       "default",
		SendBackTo: map[string]string{"approve-spec": "spec", "approve-prod": "implement"},
		Steps: []runnerv1.Step{
			{Name: "checkout", Run: "true"},
			{Name: "spec", Run: "true"},
			{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build?"}},
			{Name: "implement", Run: "true"},
			{Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Deploy?"}},
			{Name: "deploy", Run: "true"},
		},
	}
	return e, newJob(t, e, record.NewJob{})
}

func pauseAt(t *testing.T, e *engine.Engine, gate string) *runnerv1.RunRequest {
	t.Helper()
	run := assignRun(t, e)
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Waiting), GateStep: gate, Checkpoint: &runnerv1.Checkpoint{FailedStep: gate, HeadSHA: "abc123"}})
	return run
}

func failAtSpec(t *testing.T, e *engine.Engine) {
	t.Helper()
	complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Checkpoint: &runnerv1.Checkpoint{FailedStep: "spec", HeadSHA: "abc123"}})
}

func TestEachGateIsApprovedOnItsOwn(t *testing.T) {
	e, job := twoGates(t)
	for _, gate := range []struct{ name, next string }{{"approve-spec", "implement"}, {"approve-prod", "deploy"}} {
		pauseAt(t, e, gate.name)
		if _, err := e.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice"}); err != nil {
			t.Fatal(err)
		}
		if got := reloaded(t, e, job).ResumeFromStep; got != gate.next {
			t.Fatalf("after %s the job goes on from %q, want %q", gate.name, got, gate.next)
		}
	}
}

func TestAGateSendsBackToItsOwnStep(t *testing.T) {
	e, job := twoGates(t)
	pauseAt(t, e, "approve-spec")
	if _, err := e.Signal(t.Context(), job.ID, orchestrator.SendBackGate{By: "alice", Message: "Shorter."}); err != nil {
		t.Fatal(err)
	}
	if got := reloaded(t, e, job).ResumeFromStep; got != "spec" {
		t.Fatalf("the job goes back to %q, want spec", got)
	}
}

func TestARerunDoesNotPassAGateNobodyApproved(t *testing.T) {
	e, job := twoGates(t)
	failAtSpec(t, e)
	for _, step := range []string{"implement", "deploy", "no-such-step"} {
		var refused *engine.RefusedError
		if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice", FromStep: step}); !errors.As(err, &refused) {
			t.Errorf("a rerun from %s = %v, want it refused", step, err)
		}
	}
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("job = %s, want it still failed", got)
	}
	if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice", FromStep: "spec"}); err != nil {
		t.Fatalf("a rerun from the step that failed: %v", err)
	}
}

func TestARerunFromAStepNeedsTheFailedStepInThePipeline(t *testing.T) {
	for name, change := range map[string]func(map[string]factory.Pipeline){
		"the failed step has a new name": func(pipelines map[string]factory.Pipeline) {
			pipeline := pipelines["default"]
			pipeline.Steps = slices.Clone(pipeline.Steps)
			pipeline.Steps[1].Name = "design"
			pipelines["default"] = pipeline
		},
		"the pipeline is gone": func(pipelines map[string]factory.Pipeline) { delete(pipelines, "default") },
	} {
		t.Run(name, func(t *testing.T) {
			e, job := twoGates(t)
			failAtSpec(t, e)
			change(factoryOf(e).Pipelines)
			var refused *engine.RefusedError
			_, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice", FromStep: "deploy"})
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), "use a full rerun instead") {
				t.Fatalf("a rerun past two gates = %v, want it refused", err)
			}
			if got := state(t, e, job.ID); got != jobs.Failed {
				t.Fatalf("job = %s, want it still failed", got)
			}
		})
	}
}

type anyJobWritable struct{ store *jobstore.Store }

func (a anyJobWritable) Writable(ctx context.Context, id string, _ jobs.ActsFor, _ string) (record.Job, error) {
	return a.store.Job(ctx, id)
}

func TestAPersonDoesNotActOnAJobThatMovedOn(t *testing.T) {
	movedOn := func(t *testing.T, e *engine.Engine, job record.Job, want jobs.State, err error) {
		t.Helper()
		var refused *engine.RefusedError
		if !errors.As(err, &refused) || refused.Because != engine.StateForbids || !strings.Contains(err.Error(), "moved on") {
			t.Fatalf("err = %v, want it refused because the job moved on", err)
		}
		if got := state(t, e, job.ID); got != want {
			t.Fatalf("job = %s, want it still %s", got, want)
		}
	}
	t.Run("approval", func(t *testing.T) {
		e, job := twoGates(t)
		pauseAt(t, e, "approve-spec")
		fakeForge(e).BlobsFunc = func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error) {
			fakeForge(e).BlobsFunc = nil
			if _, err := e.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice"}); err != nil {
				t.Error(err)
			}
			pauseAt(t, e, "approve-prod")
			return "", nil, nil
		}
		actions := engine.PersonActions{Access: anyJobWritable{storeOf(e)}, Signals: e}
		_, err := actions.Approve(t.Context(), job.ID, "bob", "", engine.GateAnswer{})
		movedOn(t, e, job, jobs.Waiting, err)
	})
	t.Run("rerun", func(t *testing.T) {
		e, job := twoGates(t)
		failAtSpec(t, e)
		// The store reads its clock after the engine judged the rerun.
		storeOf(e).SetClock(func() time.Time {
			storeOf(e).SetClock(time.Now)
			if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice"}); err != nil {
				t.Error(err)
			}
			failAtSpec(t, e)
			return time.Now()
		})
		actions := engine.PersonActions{Access: anyJobWritable{storeOf(e)}, Signals: e}
		_, err := actions.Rerun(t.Context(), job.ID, "bob", "", record.Again{FromStep: "spec"})
		movedOn(t, e, job, jobs.Failed, err)
	})
}

func TestAMergeGateRunCannotPauseAtAGate(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, record.NewJob{})
	opened(t, e, assignRun(t, e))
	pauseAt(t, e, "approve")
	if got := state(t, e, job.ID); got != jobs.Failed || !strings.Contains(lastMessage(t, e, job.ID), "a merge gate run cannot pause at a gate") {
		t.Fatalf("job = %s, %q; want it failed", got, lastMessage(t, e, job.ID))
	}
}

func TestAPauseThatNobodyCouldApproveFailsTheRun(t *testing.T) {
	for name, test := range map[string]struct {
		completion runnerv1.Completion
		said       string
	}{
		"no checkpoint": {runnerv1.Completion{GateStep: "approve-spec"}, "step approve-spec: the runner paused at the gate and sent no checkpoint"},
		"no gate step":  {runnerv1.Completion{Checkpoint: &runnerv1.Checkpoint{HeadSHA: "abc123"}}, "the runner paused the run and named no gate step"},
		"not a gate":    {runnerv1.Completion{GateStep: "spec", Checkpoint: &runnerv1.Checkpoint{FailedStep: "spec", HeadSHA: "abc123"}}, "step spec: the runner paused at this step, which is not a gate"},
		"no such step":  {runnerv1.Completion{GateStep: "approve", Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "abc123"}}, "step approve: the runner paused at this step, which is not a gate"},
	} {
		t.Run(name, func(t *testing.T) {
			e, job := twoGates(t)
			retrying := factoryOf(e).Pipelines["default"]
			retrying.Retry = factory.Retry{RunFailed: every(3, 0)}
			factoryOf(e).Pipelines["default"] = retrying
			run := assignRun(t, e)
			test.completion.State = string(runs.Waiting)
			complete(t, e, run.RunID, test.completion)
			if got := reloaded(t, e, job); got.State != jobs.Failed || !strings.Contains(lastMessage(t, e, job.ID), test.said) {
				t.Fatalf("job = %s, %q; want it failed with %q", got.State, lastMessage(t, e, job.ID), test.said)
			}
			if ended, err := e.Store.Run(t.Context(), run.RunID); err != nil || ended.Status != runs.Failed {
				t.Fatalf("run = %+v, %v; want it failed", ended, err)
			}
		})
	}
}
