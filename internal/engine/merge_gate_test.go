package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// judgedPull is the open pull request #42 of owner/repo, at head sha1, whose
// checks pass, on e's forge.
func judgedPull(e *Engine) *forgetest.Pull {
	withPR(e)
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPass}},
	}
	fakeForge(e).SetPull("owner/repo", pull)
	return pull
}

// opened ends run as a run that opened the job's pull request.
func opened(t *testing.T, e *Engine, run *runnerv1.RunRequest) {
	t.Helper()
	if err := e.Complete(t.Context(), run.RunID, succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")); err != nil {
		t.Fatal(err)
	}
}

// The run that opens a pull request carries out the steps before the merge
// gate run, and the job then queues the merge gate run: checkout and the merge
// step, at the head the first run left, with nothing to resume from and none of
// the job's overrides.
func TestAPullRequestIsJudgedByAMergeGateRunAtItsHead(t *testing.T) {
	e := newEngine(t)
	pipeline := mergingPipeline()
	pipeline.Steps[1].Run, pipeline.Steps[2] = "jidoka agent implement", runnerv1.Step{Name: "merge", Run: "jidoka agent judge"}
	e.Factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": pipeline},
		Agents:    map[string]harness.Agent{"implement": {Name: "implement", Harness: "claude"}, "judge": {Name: "judge", Harness: "claude", Model: "haiku"}},
	}
	judgedPull(e)
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "T", Body: "B", Agent: "default", Harness: "codex", CreatedBy: "alice", SourceKey: "api:judged"})
	if err != nil {
		t.Fatal(err)
	}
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

// A run other than the merge gate run hands nothing over, whatever it reports,
// and the merge gate run's hand-off is the one that ships.
func TestOnlyTheMergeGateRunHandsAPullRequestOver(t *testing.T) {
	e := newMergingEngine(t)
	e.AutoMerge = true
	pull := judgedPull(e)
	job := newJob(t, e, "api")
	first := assignRun(t, e)
	reported := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
	reported.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
	if err := e.Complete(t.Context(), first.RunID, reported); err != nil {
		t.Fatal(err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Shipping != "" {
		t.Fatalf("job = %+v, want the merge gate run next and nothing shipping", got)
	}
	gate := assignRun(t, e)
	if err := e.Complete(t.Context(), gate.RunID, reported); err != nil {
		t.Fatal(err)
	}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Done || len(pull.Merged) != 1 || pull.Merged[0] != "sha1" {
		t.Fatalf("job = %+v, merged %v; want sha1 merged from the merge gate run's hand-off", got, pull.Merged)
	}
}

// The merge gate run judges the head it was given. A hand-off that names any
// other head is held, so a commit pushed after the first run never merges.
func TestAHandOverOfAnotherHeadIsHeld(t *testing.T) {
	e := newMergingEngine(t)
	e.AutoMerge = true
	pull := judgedPull(e)
	job := newJob(t, e, "api")
	opened(t, e, assignRun(t, e))
	gate := assignRun(t, e)
	pull.PR.HeadSHA = "sha2"
	handed := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
	handed.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha2"}
	if err := e.Complete(t.Context(), gate.RunID, handed); err != nil {
		t.Fatal(err)
	}
	var watch ship.Watch
	if err := json.Unmarshal([]byte(jobOf(t, e, job.ID).Shipping), &watch); err != nil {
		t.Fatal(err)
	}
	if watch.Hold != ship.ErrHeadMoved.Error() {
		t.Fatalf("hold = %q, want %q", watch.Hold, ship.ErrHeadMoved)
	}
	checkPRs(t, e)
	if len(pull.Merged) != 0 {
		t.Fatalf("merged %v", pull.Merged)
	}
}

// A merge gate run starts over at its head, so a failed one keeps no
// checkpoint to resume from, whatever its runner sends.
func TestAFailedMergeGateRunKeepsNoCheckpoint(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, "api")
	opened(t, e, assignRun(t, e))
	gate := assignRun(t, e)
	failed := runnerv1.Completion{State: string(runs.Failed), Error: "step merge: exit 1", FailedStep: "merge", Checkpoint: &runnerv1.Checkpoint{FailedStep: "merge", ControlFiles: map[string]string{"merge-gate.json": "{}"}}}
	if err := e.Complete(t.Context(), gate.RunID, failed); err != nil {
		t.Fatal(err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || got.MergeGateHead != "" {
		t.Fatalf("job = %+v, want failed", got)
	}
	if _, err := e.Store.RerunFromStep(t.Context(), job.ID, "alice", "merge"); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("RerunFromStep = %v, want %v", err, jobs.ErrNoCheckpoint)
	}
}

// Input that arrives while a merge gate run waits or runs is not read by it,
// so the job runs from its first step again once it ends.
func TestInputForAJobThatWaitsForItsMergeGateRunIsWorkedOnAfterIt(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, "api")
	opened(t, e, assignRun(t, e))
	if _, _, err := e.Store.AddInput(t.Context(), job.ID, jobstore.Input{Kind: jobstore.EntryComment, Author: "alice", Body: "Also this", SourceKey: "c"}); err != nil {
		t.Fatal(err)
	}
	gate := assignRun(t, e)
	if gate.HeadSHA != "sha1" {
		t.Fatalf("run %+v, want the merge gate run", gate)
	}
	if err := e.Complete(t.Context(), gate.RunID, succeed(runnerv1.OutcomeNoChange, "Left open.")); err != nil {
		t.Fatal(err)
	}
	next := assignRun(t, e)
	if next.HeadSHA != "" || stepList(next) != "checkout work" || !strings.Contains(next.Prompt, "Also this") {
		t.Fatalf("next run = %s at %q, prompt %q; want a run from the first step with the input", stepList(next), next.HeadSHA, next.Prompt)
	}
}

// A run starts the linked jobs of the trigger steps it carries out and no
// others: the run that opens the pull request those before the merge gate run,
// and the merge gate run those in it, whatever triggers each reports.
func TestARunStartsOnlyTheTriggersOfItsOwnSteps(t *testing.T) {
	e := newEngine(t)
	pipeline := mergingPipeline()
	pipeline.Steps = slices.Insert(pipeline.Steps, 1, runnerv1.Step{Name: "fan-out", Trigger: &runnerv1.Trigger{Pipeline: "child"}})
	pipeline.Steps = append(pipeline.Steps, runnerv1.Step{Name: "announce", Trigger: &runnerv1.Trigger{Pipeline: "child"}})
	e.Factory.Pipelines["default"] = pipeline
	e.Factory.Pipelines["child"] = factory.Pipeline{Name: "child", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}
	var started []string
	e.Trigger = func(_ context.Context, request TriggerRequest) (jobstore.Job, bool, error) {
		started = append(started, request.Key)
		return jobstore.Job{}, true, nil
	}
	judgedPull(e)
	newJob(t, e, "api")
	both := []runnerv1.TriggerRequest{{Step: "fan-out", Pipeline: "child"}, {Step: "announce", Pipeline: "child"}}

	first := assignRun(t, e)
	opening := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
	opening.Triggers = both
	if err := e.Complete(t.Context(), first.RunID, opening); err != nil {
		t.Fatal(err)
	}
	gate := assignRun(t, e)
	if gate.HeadSHA != "sha1" {
		t.Fatalf("run %+v, want the merge gate run", gate)
	}
	judged := succeed(runnerv1.OutcomeNoChange, "Left open.")
	judged.Triggers = both
	if err := e.Complete(t.Context(), gate.RunID, judged); err != nil {
		t.Fatal(err)
	}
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

// A reload that drops a pipeline's merge gate run leaves a queued one with
// nothing to carry out, so it is refused and the job fails saying why.
func TestAMergeGateRunWhosePipelineLostItIsRefused(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, "api")
	opened(t, e, assignRun(t, e))
	queueRuns(t, e)
	e.Factory = &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": testPipeline()}}
	if request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v; want the run refused", request, err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || !strings.Contains(lastMessage(t, e, job.ID), "no longer has a merge gate run") {
		t.Fatalf("job = %+v, message %q", got, lastMessage(t, e, job.ID))
	}
}
