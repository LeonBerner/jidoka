package engine_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/factory/live/livetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const shipPipeline = `description: Ship it.
steps:
  - name: checkout
    run: git-clone
  - name: approve
    gate:
      message: Ship it?
  - name: ship
    run: deploy.sh
`

const quickPipeline = `description: Run once.
steps:
  - name: only
    run: echo new
`

func sourcesWith(pipeline, rules string) map[string]string {
	return map[string]string{"pipelines/default.yaml": pipeline, "prompts/rules.md": rules}
}

func loadSources(t *testing.T, files map[string]string) *factory.Factory {
	t.Helper()
	loaded, err := factory.FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func restartedOn(t *testing.T, e *engine.Engine, loaded *factory.Factory, runTimeout time.Duration, handle string) *engine.Engine {
	return enginetest.New(t, engine.Options{Store: e.Store, Snapshots: e.Snapshots, Live: livetest.New(live.Settings{Factory: loaded, RunTimeout: runTimeout, Handle: handle})})
}

func newSnapshotEngine(t *testing.T, loaded *factory.Factory) *engine.Engine {
	t.Helper()
	e := newEngine(t)
	reload(e, loaded, 30*time.Minute, "bot-one")
	setAutoMerge(e, "owner/repo", true)
	return e
}

func TestAQueuedRunKeepsItsFactoryAcrossARestartAndAConfigChange(t *testing.T) {
	first := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	job := newJob(t, first, jobstore.NewJob{})
	queueRuns(t, first)

	second := restartedOn(t, first, loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, "bot-two")
	request, err := second.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if len(request.Steps) != 3 || request.Steps[1].Name != "approve" || request.Files["prompts/rules.md"] != "rules one" {
		t.Fatalf("the run lost its factory: steps = %+v, files = %v", request.Steps, request.Files)
	}
	if request.TimeoutMillis != (30*time.Minute).Milliseconds() || request.GitName != "bot-one" {
		t.Fatalf("the run lost its settings: %+v", request)
	}

	third := restartedOn(t, first, loadSources(t, sourcesWith(quickPipeline, "rules three")), time.Minute, "bot-three")
	complete(t, third, request.RunID, runnerv1.Completion{
		State:      string(runs.Waiting),
		GateStep:   "approve",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "abc123"},
	})
	got, err := third.Store.Job(t.Context(), job.ID)
	if err != nil || got.State != jobs.Waiting || got.Gate == nil || got.Gate.Message != "Ship it?" {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
}

func TestAQueuedRunKeepsItsPricesAcrossAReload(t *testing.T) {
	priced := func(input string) map[string]string {
		files := sourcesWith(quickPipeline, "rules")
		files["prices.yaml"] = "prices:\n  - model: gpt-5.2-codex\n    input: " + input + "\n    output: 10\n"
		return files
	}
	e := newSnapshotEngine(t, loadSources(t, priced("1.25")))
	newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	reload(e, loadSources(t, priced("9")), 5*time.Minute, "bot-two")

	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if want := []runnerv1.Price{{Model: "gpt-5.2-codex", Input: 1.25, Output: 10}}; !reflect.DeepEqual(request.Prices, want) {
		t.Fatalf("prices = %+v, want %+v", request.Prices, want)
	}
}

func TestAReloadChangesOnlyTheRunsQueuedAfterIt(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	before := newJob(t, e, jobstore.NewJob{Source: "before"})
	queueRuns(t, e)

	reload(e, loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, "bot-two")
	after := newJob(t, e, jobstore.NewJob{Source: "after"})
	queueRuns(t, e)

	for _, want := range []struct {
		job   jobstore.Job
		steps int
		rules string
	}{{before, 3, "rules one"}, {after, 1, "rules two"}} {
		request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
		if err != nil || request == nil || request.JobID != want.job.ID {
			t.Fatalf("request = %+v, err = %v, want job %s", request, err, want.job.ID)
		}
		if len(request.Steps) != want.steps || request.Files["prompts/rules.md"] != want.rules {
			t.Fatalf("job %s ran %d steps with rules %q", want.job.ID, len(request.Steps), request.Files["prompts/rules.md"])
		}
	}
}

func TestARunKeepsTheSkillsItWasQueuedWith(t *testing.T) {
	withSkill := func(description string) *factory.Factory {
		files := sourcesWith(quickPipeline, "rules")
		files["skills/core/SKILL.md"] = "---\nname: core\ndescription: " + description + "\n---\nSee [the playbook](playbooks/fix.md).\n"
		files["skills/core/playbooks/fix.md"] = description
		return loadSources(t, files)
	}
	e := newSnapshotEngine(t, withSkill("Before."))
	newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)

	reload(e, withSkill("After."), 5*time.Minute, "bot-two")
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if !strings.Contains(request.Files["skills/core/SKILL.md"], "description: Before.") || request.Files["skills/core/playbooks/fix.md"] != "Before." {
		t.Fatalf("the run lost the skills it was queued with: files = %v", request.Files)
	}
}

func TestARunWithoutASnapshotUsesTheCurrentFactory(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	job := newJob(t, e, jobstore.NewJob{})
	if _, err := e.Store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	e.Log = &log
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil || len(request.Steps) != 3 {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if !strings.Contains(log.String(), "uses the current factory") {
		t.Fatalf("the fallback was not logged: %q", log.String())
	}
}

func TestARunWhoseSnapshotIsUnreadableUsesTheCurrentFactory(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	job := newJob(t, e, jobstore.NewJob{})
	if _, err := e.Store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, e.Snapshots.ForRun("no-such-hash", []byte("not a snapshot")), 0); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	e.Log = &log
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil || len(request.Steps) != 3 {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if !strings.Contains(log.String(), "snapshot is unreadable") {
		t.Fatalf("the fallback was not logged: %q", log.String())
	}
}

func snapshotOf(t *testing.T, e *engine.Engine, jobID string) string {
	t.Helper()
	return onlyRun(t, e, jobID).FactorySnapshot
}

func TestTheSnapshotIsSavedBeforeItsFirstRunIsQueued(t *testing.T) {
	files := sourcesWith(shipPipeline, "rules one")
	e := newSnapshotEngine(t, loadSources(t, files))
	current, err := e.Candidate(files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Snapshots.Snapshot(t.Context(), current.Hash); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("err = %v, want no snapshot before any run needs it", err)
	}
	job := newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	if queued := snapshotOf(t, e, job.ID); queued != current.Hash {
		t.Fatalf("the run was queued with snapshot %q, want %q", queued, current.Hash)
	}
	if _, err := e.Snapshots.Snapshot(t.Context(), current.Hash); err != nil {
		t.Fatalf("stored snapshot: %v", err)
	}
}

func TestPruningKeepsTheSnapshotsRunsAndTheEngineStillNeed(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	waiting := newJob(t, e, jobstore.NewJob{Source: "old"})
	queueRuns(t, e)
	old := snapshotOf(t, e, waiting.ID)
	reload(e, loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, "bot-two")
	queued := newJob(t, e, jobstore.NewJob{Source: "new"})
	queueRuns(t, e)
	current := snapshotOf(t, e, queued.ID)
	e.Snapshots.SetClock(func() time.Time { return time.Now().Add(2 * factory.SnapshotGrace) })

	if deleted, err := e.PruneSnapshots(t.Context()); err != nil || deleted != 0 {
		t.Fatalf("pruned %d, err = %v, with both snapshots in use", deleted, err)
	}
	if _, err := e.Store.Cancel(t.Context(), waiting.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if deleted, err := e.PruneSnapshots(t.Context()); err != nil || deleted != 1 {
		t.Fatalf("pruned %d, err = %v, want the old snapshot", deleted, err)
	}
	if _, err := e.Snapshots.Snapshot(t.Context(), old); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("old snapshot = %v, want ErrNotFound", err)
	}
	if _, err := e.Snapshots.Snapshot(t.Context(), current); err != nil {
		t.Fatalf("current snapshot lost: %v", err)
	}
}

func TestAPruneByAnotherReplicaNeverStrandsALaterRun(t *testing.T) {
	first := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	second := restartedOn(t, first, loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, "bot-two")

	early := newJob(t, first, jobstore.NewJob{Source: "early"})
	queueRuns(t, first)
	if _, err := first.Store.Cancel(t.Context(), early.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	first.Snapshots.SetClock(func() time.Time { return time.Now().Add(2 * factory.SnapshotGrace) })
	if deleted, err := second.PruneSnapshots(t.Context()); err != nil || deleted != 1 {
		t.Fatalf("pruned %d, err = %v, want the first replica's snapshot", deleted, err)
	}

	late := newJob(t, first, jobstore.NewJob{Source: "late"})
	queueRuns(t, first)
	if deleted, err := second.PruneSnapshots(t.Context()); err != nil || deleted != 0 {
		t.Fatalf("pruned %d, err = %v, a queued run needs its snapshot", deleted, err)
	}
	var log strings.Builder
	second.Log = &log
	request, err := second.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil || request.JobID != late.ID {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	if len(request.Steps) != 3 || request.Files["prompts/rules.md"] != "rules one" || log.Len() != 0 {
		t.Fatalf("the run lost its factory: steps = %d, files = %v, log = %q", len(request.Steps), request.Files, log.String())
	}
}
