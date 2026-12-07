package engine

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const candidatePipeline = `description: The candidate.
steps:
  - name: checkout
    run: git-clone
  - name: implement
    run: candidate.sh
  - name: merge
    run: jidoka merge
`

var evalBase = strings.Repeat("d", 40)

// newEvalJob makes an eval job of e's store that keeps snapshot.
func newEvalJob(t *testing.T, e *Engine, snapshot jobstore.Snapshot) jobstore.Job {
	t.Helper()
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{
		Source: jobstore.OriginEval, Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: "default",
		CreatedBy: "alice", SourceKey: "eval:" + snapshot.Hash() + ":" + t.Name(), Snapshot: snapshot, BaseSHA: evalBase, ReplayOf: "j_replayed",
	})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestAnEvalJobRunsWithItsCandidateFromItsBaseCommit(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "current rules")))
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)

	// Another replica, with another factory and no cache, queues and hands out the run.
	other := restartedOn(e, loadSources(t, sourcesWith(quickPipeline, "newer rules")), time.Hour, "bot-one", true)
	request := assignRun(t, other)
	if len(request.Steps) != 3 || request.Steps[1].Run != "candidate.sh" || request.Files["prompts/rules.md"] != "candidate rules" {
		t.Fatalf("the eval run did not get its candidate: steps = %+v, files = %v", request.Steps, request.Files)
	}
	if request.BaseSHA != evalBase || request.Vars["auto_merge"] != "false" {
		t.Fatalf("base = %q, auto_merge = %q, want the job's base commit and auto-merge off", request.BaseSHA, request.Vars["auto_merge"])
	}
	if got := jobOf(t, other, job.ID).FactorySnapshot; got != candidate.Hash {
		t.Fatalf("job keeps %q, want %q", got, candidate.Hash)
	}
}

func TestAnEvalJobsPullRequestIsNeverMerged(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "rules"))
	if err != nil {
		t.Fatal(err)
	}
	withPR(e)
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPass}},
	}
	fakeForge(e).SetPull("owner/repo", pull)
	job := newEvalJob(t, e, candidate.Snapshot)
	run := assignRun(t, e)
	completion := succeed(runnerv1.OutcomeNoChange, "Opened https://github.com/owner/repo/pull/42")
	completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, WithoutReview: true, Head: "sha1", MergeGateDecision: "approve", MergeGateRisk: "low"}
	if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
		t.Fatal(err)
	}
	checkPRs(t, e)
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if len(pull.Merged) != 0 || got.State != jobs.PRReady || got.Shipping != "" {
		t.Fatalf("eval job = %+v, merged %v, want its pull request left open and unwatched", got, pull.Merged)
	}
}

// lostSnapshot names a snapshot that was never stored.
type lostSnapshot struct{}

func (lostSnapshot) Hash() string                        { return "lost" }
func (lostSnapshot) Keep(context.Context, *sql.Tx) error { return nil }

func TestAnEvalJobWhoseCandidateIsGoneCannotRun(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	job := newEvalJob(t, e, lostSnapshot{})
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s, want failed", got.State)
	}
	if message := lastMessage(t, e, job.ID); !strings.Contains(message, "cannot run its candidate factory: its factory snapshot is unavailable") {
		t.Fatalf("message = %q", message)
	}
}

// A queued eval run whose candidate is gone by the time a runner takes it is refused, never run
// with the current factory.
func TestAnEvalRunWithoutItsCandidateIsRefusedNotRunWithTheCurrentFactory(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	job := newEvalJob(t, e, lostSnapshot{})
	if _, err := e.Store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, lostSnapshot{}); err != nil {
		t.Fatal(err)
	}
	request, err := e.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v, want the run refused", request, err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s, want failed", got.State)
	}
}

// A replica that cannot read the candidate for a moment leaves the eval run queued, for a later
// claim to run with its candidate.
func TestAnEvalRunWaitsWhileItsCandidateCannotBeReadForAMoment(t *testing.T) {
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	e := New(Options{Store: store, Runs: runStore, Snapshots: factory.NewStore(db, store), Factory: loadSources(t, sourcesWith(quickPipeline, "rules")), RunTimeout: time.Hour, Handle: "bot-one"})
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)
	if err := e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Another replica, with no cache, finds the snapshots out of reach.
	other := restartedOn(e, loadSources(t, sourcesWith(quickPipeline, "newer rules")), time.Hour, "bot-one", true)
	rename := func(from, to string) {
		if _, err := db.Pool().ExecContext(t.Context(), "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	rename("factory_snapshots", "factory_snapshots_away")
	request, err := other.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v, want the run left queued", request, err)
	}
	if got := jobOf(t, other, job.ID); got.State != jobs.Working {
		t.Fatalf("state = %s, want working", got.State)
	}

	rename("factory_snapshots_away", "factory_snapshots")
	request, err = other.Assign(t.Context(), "runner-1", []string{"steps"}, nil, false)
	if err != nil || request == nil || request.Steps[1].Run != "candidate.sh" {
		t.Fatalf("request = %+v, err = %v, want the run with its candidate", request, err)
	}
}

func TestACandidateMustBeAValidFactory(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	if _, err := e.Candidate(map[string]string{"pipelines/default.yaml": "steps: [}"}); err == nil {
		t.Fatal("an unreadable candidate was accepted")
	}
	if _, err := e.Candidate(nil); err == nil {
		t.Fatal("an empty candidate was accepted")
	}
}
