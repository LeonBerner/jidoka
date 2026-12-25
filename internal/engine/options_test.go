package engine_test

import (
	"context"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/factory/live/livetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/traces"
)

type noExporter struct{}

func (*noExporter) Export(context.Context, []traces.Span) error { panic("a nil exporter was asked") }

func TestAnEngineNeedsAStoreAndAccess(t *testing.T) {
	store := jobstore.New(databasetest.OpenSQLite(t))
	var nobody *fakeAccess
	var nowhere *jobstore.Store
	for name, options := range map[string]engine.Options{
		"nothing":                 {},
		"no store":                {Access: enginetest.Anyone{}},
		"a nil pointer as store":  {Store: nowhere, Access: enginetest.Anyone{}},
		"no access":               {Store: store},
		"a nil pointer as access": {Store: store, Access: nobody},
	} {
		if made, err := engine.New(options); err == nil || made != nil {
			t.Errorf("%s: New = %v, %v; want an error", name, made, err)
		}
	}
	var exporter *noExporter
	made, err := engine.New(engine.Options{Store: store, Access: enginetest.Anyone{}, Traces: exporter})
	if err != nil || made.Traces != nil {
		t.Fatalf("New = %v with a nil exporter kept as %v", err, made.Traces)
	}
}

func TestAnEngineWithoutAFleetOrSnapshotsRunsJobs(t *testing.T) {
	loaded := loadSources(t, sourcesWith(quickPipeline, "rules"))
	e := enginetest.New(t, engine.Options{
		Store: jobstore.New(databasetest.OpenSQLite(t)),
		Live:  livetest.New(live.Settings{Factory: loaded, RunTimeout: time.Hour, Handle: "bot"}),
	})
	job := newJob(t, e, record.NewJob{})
	queueRuns(t, e)
	if wait, err := e.Wait(t.Context(), jobOf(t, e, job.ID)); err != nil || wait.String() != "no runner that could take it asked for it" {
		t.Fatalf("Wait = %q, %v", wait, err)
	}
	complete(t, e, assignRun(t, e).RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
	if got := state(t, e, job.ID); got != jobs.Done {
		t.Fatalf("job = %s, want done", got)
	}
	if _, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules")); err == nil {
		t.Fatal("an engine that keeps no snapshots took a candidate factory")
	}
	if pruned, err := e.PruneSnapshots(t.Context()); err != nil || pruned != 0 {
		t.Fatalf("PruneSnapshots = %d, %v", pruned, err)
	}
}

func TestWithNoWriterJidokaDoesNotMergePastAStop(t *testing.T) {
	e := newMergingEngine(t)
	setAutoMerge(e, "owner/repo", true)
	pull := judgedPull(e)
	_, job := guarded(t, e)
	opened(t, e, assignRun(t, e))
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
	completion.Ship = &runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Head: "sha1"}
	complete(t, e, assignRun(t, e).RunID, completion)
	fakeForge(e).SetReviewComments("owner/repo", jobOf(t, e, job.ID).PRNumber, forge.ReviewComment{
		ID: "conversation-1", Account: forge.Account{ID: "1", Login: "ana"}, Kind: forge.CommentConversation, Body: "/jidoka stop", PostedAt: time.Now(), At: time.Now(),
	})

	storeOf(e).SetClock(func() time.Time { return time.Now().Add(time.Hour) })
	e.Writer = nil
	advance(t, e, job.ID)
	if len(pull.Merged) != 0 {
		t.Fatal("Jidoka merged past a comment that asks it to stop")
	}
	e.Writer = func(context.Context, forge.RepoRef, forge.Account, string, bool) (ship.Writer, error) {
		return ship.Writer{By: "ana", User: "u_ana"}, nil
	}
	advance(t, e, job.ID)
	if got := state(t, e, job.ID); len(pull.Merged) != 0 || got != jobs.Cancelled {
		t.Fatalf("job = %s after the stop was read, merged %v; want it cancelled", got, pull.Merged)
	}
}
