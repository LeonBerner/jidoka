package engine_test

import (
	"path/filepath"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/factory/live/livetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestLostLeaseInterruptsRunAndQueuesANewOne(t *testing.T) {
	e := newEngine(t)
	now := time.Now()
	e.Clock = func() time.Time { return now.Add(-engine.LeaseDuration - time.Minute) }
	job := newJob(t, e, jobstore.NewJob{})
	lost := assignRun(t, e)
	e.Clock = time.Now

	expireLeases(t, e)
	run, err := e.Runs.Get(t.Context(), lost.RunID)
	if err != nil || run.Status != runs.Interrupted {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.RunnerLost] != 1 {
		t.Fatalf("job = %+v, want working, retrying after a lost runner", got)
	}
	noRunQueued(t, e, "the backoff after a lost runner has not passed")
	later(e, time.Minute)
	queueRuns(t, e)
	replacement, err := e.Assign(t.Context(), "runner-2", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || replacement == nil || replacement.RunID == lost.RunID || replacement.Branch != lost.Branch {
		t.Fatalf("replacement = %+v, err = %v", replacement, err)
	}
	if err := e.Complete(t.Context(), lost.RunID, succeed("no_change", "Late")); err == nil {
		t.Fatal("expired run completed")
	}
}

func TestHeartbeatKeepsLease(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	now := time.Now()
	e.Clock = func() time.Time { return now.Add(-engine.LeaseDuration + time.Minute) }
	request := assignRun(t, e)
	e.Clock = time.Now
	if _, err := e.Heartbeat(t.Context(), request.RunID); err != nil {
		t.Fatal(err)
	}
	expireLeases(t, e)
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
	options := engine.Options{Store: store, Runs: runStore, Live: livetest.New(live.Settings{Factory: &factory.Factory{Pipelines: pipelines}, RunTimeout: time.Hour, Handle: "bot"})}
	first := engine.New(options)
	if _, _, err = store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "o/r", Title: "T", Body: "B", Agent: "default", CreatedBy: "a", SourceKey: "k"}); err != nil {
		t.Fatal(err)
	}
	queueRuns(t, first)
	request, err := first.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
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
	second := engine.New(options)
	expireLeases(t, second)
	if _, err = second.Heartbeat(t.Context(), request.RunID); err != nil {
		t.Fatalf("lease lost in restart: %v", err)
	}
	if err = second.Complete(t.Context(), request.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}); err != nil {
		t.Fatal(err)
	}
}
