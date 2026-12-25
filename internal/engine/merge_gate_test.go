package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func judgedPull(e *engine.Engine) *forgetest.Pull {
	withPR(e)
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPass}},
	}
	fakeForge(e).SetPull("owner/repo", pull)
	return pull
}

func opened(t *testing.T, e *engine.Engine, run *runnerv1.RunRequest) {
	t.Helper()
	complete(t, e, run.RunID, succeed(runnerv1.OutcomeNoChange, "Opened a pull request."))
}

func TestAPullRequestIsJudgedByAMergeGateRunAtItsHead(t *testing.T) {
	e := newEngine(t)
	pipeline := mergingPipeline()
	pipeline.Steps[1].Run, pipeline.Steps[2] = "jidoka agent implement", runnerv1.Step{Name: "merge", Run: "jidoka agent judge"}
	setFactory(e, &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": pipeline},
		Agents:    map[string]contract.Agent{"implement": {Name: "implement", AgentOptions: contract.AgentOptions{Harness: "claude"}}, "judge": {Name: "judge", AgentOptions: contract.AgentOptions{Harness: "claude", Model: "haiku"}}},
	})
	judgedPull(e)
	job := newJob(t, e, jobstore.NewJob{Title: "T", Body: "B", AgentOptions: contract.AgentOptions{Harness: "codex"}, SourceKey: "api:judged"})
	first := assignRun(t, e)
	if got := stepList(first); got != "checkout work" || first.HeadSHA != "" || first.Steps[1].Harness != "codex" {
		t.Fatalf("the first run carries out %s at head %q with %+v", got, first.HeadSHA, first.Steps)
	}
	opened(t, e, first)
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.MergeGateHead != "sha1" || got.PRNumber != 42 {
		t.Fatalf("job = %+v, want working toward the merge gate run of sha1", got)
	}
	gate := assignRun(t, e)
	if got := stepList(gate); got != "checkout merge" || gate.HeadSHA != "sha1" || gate.ResumeFromStep != "" || gate.Checkpoint != nil {
		t.Fatalf("the merge gate run carries out %s at head %q, resuming %q", got, gate.HeadSHA, gate.ResumeFromStep)
	}
	if gate.Steps[1].Harness != "" {
		t.Fatalf("the merge gate run's step runs %q, want the factory's agent, not the job's override", gate.Steps[1].Harness)
	}
}

func stepList(request *runnerv1.RunRequest) string {
	names := make([]string, len(request.Steps))
	for i, step := range request.Steps {
		names[i] = step.Name
	}
	return strings.Join(names, " ")
}

func TestAFailedMergeGateRunKeepsNoCheckpoint(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, jobstore.NewJob{})
	opened(t, e, assignRun(t, e))
	gate := assignRun(t, e)
	failed := runnerv1.Completion{State: string(runs.Failed), Error: "step merge: exit 1", FailedStep: "merge", Checkpoint: &runnerv1.Checkpoint{FailedStep: "merge", ControlFiles: map[string]string{"merge-gate.json": "{}"}}}
	complete(t, e, gate.RunID, failed)
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || got.MergeGateHead != "" {
		t.Fatalf("job = %+v, want failed", got)
	}
	if _, err := e.Store.RerunFromStep(t.Context(), job.ID, "alice", "", "merge"); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("RerunFromStep = %v, want %v", err, jobs.ErrNoCheckpoint)
	}
}

func TestAReplyToAJobThatWaitsForItsMergeGateRunIsWorkedOnAfterIt(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, jobstore.NewJob{})
	opened(t, e, assignRun(t, e))
	if _, err := e.Store.Reply(t.Context(), job.ID, "alice", "", []jobs.Comment{{Body: "Also this"}}); err != nil {
		t.Fatal(err)
	}
	gate := assignRun(t, e)
	if gate.HeadSHA != "sha1" {
		t.Fatalf("run %+v, want the merge gate run", gate)
	}
	complete(t, e, gate.RunID, succeed(runnerv1.OutcomeNoChange, "Left open."))
	next := assignRun(t, e)
	if next.HeadSHA != "" || stepList(next) != "checkout work" || !strings.Contains(next.Prompt, "Also this") {
		t.Fatalf("next run = %s at %q, prompt %q; want a run from the first step with the reply", stepList(next), next.HeadSHA, next.Prompt)
	}
}

func TestARunStartsOnlyTheTriggersOfItsOwnSteps(t *testing.T) {
	e := newEngine(t)
	pipeline := mergingPipeline()
	pipeline.Steps = slices.Insert(pipeline.Steps, 1, runnerv1.Step{Name: "fan-out", Trigger: &runnerv1.Trigger{Pipeline: "child"}})
	pipeline.Steps = append(pipeline.Steps, runnerv1.Step{Name: "announce", Trigger: &runnerv1.Trigger{Pipeline: "child"}})
	factoryOf(e).Pipelines["default"] = pipeline
	factoryOf(e).Pipelines["child"] = factory.Pipeline{Name: "child", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}
	var started []string
	e.Trigger = func(_ context.Context, request jobstore.Trigger) (jobstore.Job, bool, error) {
		started = append(started, request.SourceKey)
		return jobstore.Job{}, true, nil
	}
	judgedPull(e)
	newJob(t, e, jobstore.NewJob{})
	both := []runnerv1.TriggerRequest{{Step: "fan-out", Pipeline: "child"}, {Step: "announce", Pipeline: "child"}}

	first := assignRun(t, e)
	opening := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
	opening.Triggers = both
	complete(t, e, first.RunID, opening)
	gate := assignRun(t, e)
	if gate.HeadSHA != "sha1" {
		t.Fatalf("run %+v, want the merge gate run", gate)
	}
	judged := succeed(runnerv1.OutcomeNoChange, "Left open.")
	judged.Triggers = both
	complete(t, e, gate.RunID, judged)
	if err := e.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	slices.Sort(started)
	want := []string{"trigger:" + first.RunID + ":fan-out", "trigger:" + gate.RunID + ":announce"}
	slices.Sort(want)
	if !slices.Equal(started, want) {
		t.Fatalf("started %v, want %v", started, want)
	}
}

func TestAMergeGateRunWhosePipelineLostItIsRefused(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, jobstore.NewJob{})
	opened(t, e, assignRun(t, e))
	queueRuns(t, e)
	setFactory(e, &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": testPipeline()}})
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v; want the run refused", request, err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || !strings.Contains(lastMessage(t, e, job.ID), "no longer has a merge gate run") {
		t.Fatalf("job = %+v, message %q", got, lastMessage(t, e, job.ID))
	}
}
