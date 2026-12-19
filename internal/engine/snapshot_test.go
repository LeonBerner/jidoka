package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// shipPipeline pauses at a gate, so a completion shows which pipeline resolved it.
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

// restartedOn is a fresh engine over e's store, the way a control plane
// restart or a second replica sees it.
func restartedOn(e *Engine, loaded *factory.Factory, runTimeout time.Duration, handle string) *Engine {
	return New(Options{Store: e.Store, Runs: e.Runs, Snapshots: e.Snapshots, Factory: loaded, RunTimeout: runTimeout, Handle: handle})
}

func newSnapshotEngine(t *testing.T, loaded *factory.Factory) *Engine {
	t.Helper()
	e := newEngine(t)
	e.Factory = loaded
	e.RunTimeout = 30 * time.Minute
	e.Handle = "bot-one"
	e.AutoMerges = autoMerging(true)
	return e
}

func TestAQueuedRunKeepsItsFactoryAcrossARestartAndAConfigChange(t *testing.T) {
	first := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	job := newJob(t, first, jobstore.NewJob{})
	queueRuns(t, first)

	second := restartedOn(first, loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, "bot-two")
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

	third := restartedOn(first, loadSources(t, sourcesWith(quickPipeline, "rules three")), time.Minute, "bot-three")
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

// A queued run is priced as the factory was when it was queued, so a reload
// never reprices it.
func TestAQueuedRunKeepsItsPricesAcrossAReload(t *testing.T) {
	priced := func(input string) map[string]string {
		files := sourcesWith(quickPipeline, "rules")
		files["prices.yaml"] = "prices:\n  - model: gpt-5.2-codex\n    input: " + input + "\n    output: 10\n"
		return files
	}
	e := newSnapshotEngine(t, loadSources(t, priced("1.25")))
	newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	e.Reload(loadSources(t, priced("9")), 5*time.Minute, 0, "bot-two", 0, e.Forges)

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

	e.Reload(loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, 0, "bot-two", 0, e.Forges)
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

	e.Reload(withSkill("After."), 5*time.Minute, 0, "bot-two", 0, e.Forges)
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
	// A run queued before snapshots existed has no hash.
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

func TestSnapshotsRoundTrip(t *testing.T) {
	files := sourcesWith(shipPipeline, "rules one")
	files["automations/nightly.md"] = "---\nschedule: \"0 6 * * 1\"\ntimezone: UTC\nrepo: owner/repo\npipeline: default\n---\nCheck the repo.\n"
	original := newRunConfig(loadSources(t, files), 45*time.Minute, "bot")
	if original.hash == "" {
		t.Fatal("a factory with sources has no snapshot")
	}
	again := newRunConfig(loadSources(t, maps.Clone(files)), 45*time.Minute, "bot")
	if again.hash != original.hash {
		t.Fatal("the same config hashed to two addresses")
	}
	for name, changed := range map[string]*runConfig{
		"factory": newRunConfig(loadSources(t, sourcesWith(shipPipeline, "rules two")), 45*time.Minute, "bot"),
		"timeout": newRunConfig(loadSources(t, files), time.Hour, "bot"),
		"handle":  newRunConfig(loadSources(t, files), 45*time.Minute, "other"),
	} {
		if changed.hash == original.hash {
			t.Errorf("changing the %s did not change the address", name)
		}
	}

	decoded, err := decodeSnapshot(original.hash, original.body)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.runTimeout != 45*time.Minute || decoded.handle != "bot" || decoded.hash != original.hash {
		t.Fatalf("decoded = %+v", decoded)
	}
	if !maps.Equal(decoded.factory.Sources, files) || len(decoded.factory.Pipelines) != 1 || len(decoded.factory.Automations) != 1 || decoded.factory.Files["prompts/rules.md"] != "rules one" {
		t.Fatalf("decoded factory = %+v", decoded.factory)
	}
	steps := decoded.factory.Pipelines["default"].Steps
	if len(steps) != 3 || steps[1].Gate == nil || steps[1].Gate.Message != "Ship it?" {
		t.Fatalf("decoded steps = %+v", steps)
	}
}

func TestDecodingASnapshotChecksWhatItReads(t *testing.T) {
	cfg := newRunConfig(loadSources(t, sourcesWith(shipPipeline, "rules one")), time.Minute, "bot")
	if _, err := decodeSnapshot("0000", cfg.body); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("a body under the wrong hash decoded: %v", err)
	}
	newer := []byte(strings.Replace(string(cfg.body), fmt.Sprintf(`"version":%d`, snapshotVersion), `"version":99`, 1))
	sum := sha256.Sum256(newer)
	if _, err := decodeSnapshot(hex.EncodeToString(sum[:]), newer); err == nil || !strings.Contains(err.Error(), "version 99") {
		t.Fatalf("a newer snapshot decoded: %v", err)
	}
}

func TestAFactoryWithoutSourcesHasNoSnapshot(t *testing.T) {
	cfg := newRunConfig(&factory.Factory{Pipelines: map[string]factory.Pipeline{"default": testPipeline()}}, time.Minute, "bot")
	if cfg.hash != "" || cfg.body != nil {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestTheSnapshotIsSavedBeforeItsFirstRunIsQueued(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	cfg := e.currentConfig()
	if _, err := e.Snapshots.Snapshot(t.Context(), cfg.hash); err == nil {
		t.Fatal("the snapshot was saved before any run needed it")
	}
	newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	body, err := e.Snapshots.Snapshot(t.Context(), cfg.hash)
	if err != nil || string(body) != string(cfg.body) {
		t.Fatalf("stored snapshot = %q, err = %v", body, err)
	}
}

func TestPruningKeepsTheSnapshotsRunsAndTheEngineStillNeed(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	old := e.currentConfig()
	waiting := newJob(t, e, jobstore.NewJob{Source: "old"})
	queueRuns(t, e)
	e.Reload(loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, 0, "bot-two", 0, e.Forges)
	newJob(t, e, jobstore.NewJob{Source: "new"})
	queueRuns(t, e)
	current := e.currentConfig()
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
	if _, err := e.Snapshots.Snapshot(t.Context(), old.hash); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("old snapshot = %v, want ErrNotFound", err)
	}
	if _, err := e.Snapshots.Snapshot(t.Context(), current.hash); err != nil {
		t.Fatalf("current snapshot lost: %v", err)
	}
}

// Two replicas on different factories share a store. One prunes snapshots
// between the other's queues, and the later runs still resolve their own.
func TestAPruneByAnotherReplicaNeverStrandsALaterRun(t *testing.T) {
	first := newSnapshotEngine(t, loadSources(t, sourcesWith(shipPipeline, "rules one")))
	second := restartedOn(first, loadSources(t, sourcesWith(quickPipeline, "rules two")), 5*time.Minute, "bot-two")

	early := newJob(t, first, jobstore.NewJob{Source: "early"})
	queueRuns(t, first)
	// The run ends, so nothing refers to the first replica's snapshot, and
	// the grace period passes.
	if _, err := first.Store.Cancel(t.Context(), early.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	first.Snapshots.SetClock(func() time.Time { return time.Now().Add(2 * factory.SnapshotGrace) })
	if deleted, err := second.PruneSnapshots(t.Context()); err != nil || deleted != 1 {
		t.Fatalf("pruned %d, err = %v, want the first replica's snapshot", deleted, err)
	}

	// The first replica queues again, though it saved nothing since.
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

func TestOldConfigsStayCachedOnlyUpToALimit(t *testing.T) {
	var cache configCache
	var first *runConfig
	for i := range maxCachedConfigs + 2 {
		cfg := newRunConfig(&factory.Factory{Sources: map[string]string{"n": strings.Repeat("x", i+1)}}, time.Minute, "bot")
		if i == 0 {
			first = cfg
		}
		cache.put(cfg)
	}
	if len(cache.byHash) != maxCachedConfigs || cache.get(first.hash) != nil {
		t.Fatalf("cache holds %d configs, and still has the oldest: %v", len(cache.byHash), cache.get(first.hash) != nil)
	}
}
