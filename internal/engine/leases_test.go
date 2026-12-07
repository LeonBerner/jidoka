package engine

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// CUJ 10: another runner takes over after the lost runner's lease expires.
func TestLostLeaseInterruptsRunAndQueuesANewOne(t *testing.T) {
	e := newEngine(t)
	now := time.Now()
	e.now = func() time.Time { return now.Add(-LeaseDuration - time.Minute) }
	job := newJob(t, e, "api")
	lost := assignRun(t, e)
	e.now = time.Now

	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	run, err := e.Runs.Get(t.Context(), lost.RunID)
	if err != nil || run.Status != runs.Interrupted {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.RunnerLost] != 1 {
		t.Fatalf("job = %+v, want working, retrying after a lost runner", got)
	}
	noRunQueued(t, e, "the backoff after a lost runner has not passed")
	later(e, time.Minute)
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	replacement, err := e.Assign(t.Context(), "runner-2", []string{"steps"}, nil, false)
	if err != nil || replacement == nil || replacement.RunID == lost.RunID || replacement.Branch != lost.Branch {
		t.Fatalf("replacement = %+v, err = %v", replacement, err)
	}
	if err := e.Complete(t.Context(), lost.RunID, succeed("no_change", "Late")); err == nil {
		t.Fatal("expired run completed")
	}
}

func TestHeartbeatKeepsLease(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, "api")
	now := time.Now()
	e.now = func() time.Time { return now.Add(-LeaseDuration + time.Minute) }
	request := assignRun(t, e)
	e.now = time.Now
	if _, err := e.Heartbeat(t.Context(), request.RunID); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	run, _ := e.Runs.Get(t.Context(), request.RunID)
	if run.Status != runs.Running {
		t.Fatalf("status = %s", run.Status)
	}
}

func TestLeasesSurviveControlPlaneRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	pipelines := map[string]factory.Pipeline{"default": testPipeline()}
	options := Options{Store: store, Runs: runStore, Factory: &factory.Factory{Pipelines: pipelines}, RunTimeout: time.Hour, Handle: "bot"}
	first := New(options)
	if _, _, err = store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "o/r", Title: "T", Body: "B", Agent: "default", CreatedBy: "a", SourceKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if err = first.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, err := first.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request == nil {
		t.Fatalf("request = %v, err = %v", request, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	reopenedDB, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reopenedRuns := runstore.New(reopenedDB)
	reopened := jobstore.New(reopenedDB, reopenedRuns)
	defer reopenedDB.Close()
	options.Store, options.Runs = reopened, reopenedRuns
	second := New(options)
	if err = second.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = second.Heartbeat(t.Context(), request.RunID); err != nil {
		t.Fatalf("lease lost in restart: %v", err)
	}
	if err = second.Complete(t.Context(), request.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}); err != nil {
		t.Fatal(err)
	}
}
