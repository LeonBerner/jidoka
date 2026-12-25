package jobstore

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func openStoreWithFactory(t *testing.T) (*Store, *factory.Store) {
	t.Helper()
	db := databasetest.Open(t)
	store := New(db)
	return store, factory.NewStore(db, store)
}

func queueSnapshotRun(t *testing.T, store *Store, saved *factory.Store, key, hash string, claim, finish bool) record.Run {
	t.Helper()
	run, err := store.QueueRun(t.Context(), createJob(t, store, key).ID, "claude", saved.ForRun(hash, []byte(hash+" body")), 0)
	if err != nil {
		t.Fatal(err)
	}
	if claim || finish {
		claimed, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, store.now().Add(time.Hour), func(candidate record.Run, _ record.Job) bool { return candidate.ID == run.ID }, nil)
		if err != nil || claimed == nil {
			t.Fatalf("claim = %+v, %v", claimed, err)
		}
	}
	if finish {
		completeRun(t, store, run.ID, jobs.PRReady)
	}
	return run
}

func TestFactorySnapshotsAreStoredOnceByHash(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	if _, err := saved.Snapshot(t.Context(), "abc"); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("missing snapshot err = %v", err)
	}
	body := []byte{0, 1, 2, 'x'}
	first, err := store.QueueRun(t.Context(), createJob(t, store, "first").ID, "claude", saved.ForRun("abc", body), 0)
	if err != nil || first.FactorySnapshot != "abc" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if _, err := store.QueueRun(t.Context(), createJob(t, store, "second").ID, "claude", saved.ForRun("abc", []byte("other")), 0); err != nil {
		t.Fatal(err)
	}
	got, err := saved.Snapshot(t.Context(), "abc")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("snapshot = %v, %v", got, err)
	}
}

type hashOnly struct{}

func (hashOnly) Hash() string { return "abc" }

func TestASnapshotThatTheStoreCannotKeepIsRefused(t *testing.T) {
	store, _ := openStoreWithFactory(t)
	job := createJob(t, store, "first")
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", hashOnly{}, 0); err == nil || !strings.Contains(err.Error(), "cannot keep factory snapshot") {
		t.Fatalf("QueueRun = %v, want the snapshot refused", err)
	}
	if _, _, err := store.CreateJob(t.Context(), evalRequest("eval:abc", job.ID, hashOnly{})); err == nil || !strings.Contains(err.Error(), "cannot keep factory snapshot") {
		t.Fatalf("CreateJob = %v, want the snapshot refused", err)
	}
	if queued, err := store.RunsOf(t.Context(), job.ID); err != nil || len(queued) != 0 {
		t.Fatalf("runs = %+v, %v; want none", queued, err)
	}
}

func TestARunWithNoSnapshotStoresNone(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	run, err := store.QueueRun(t.Context(), createJob(t, store, "none").ID, "claude", nil, 0)
	if err != nil || run.FactorySnapshot != "" {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if _, err := saved.Snapshot(t.Context(), ""); !errors.Is(err, factory.ErrNotFound) {
		t.Fatalf("snapshot of no hash = %v", err)
	}
}

func TestARunKeepsTheSnapshotItWasQueuedWith(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	queued := queueSnapshotRun(t, store, saved, "snapshot", "hash-1", false, false)
	if queued.FactorySnapshot != "hash-1" {
		t.Fatalf("queued = %+v", queued)
	}
	var seen record.Run
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), func(run record.Run, _ record.Job) bool {
		seen = run
		return true
	}, nil)
	if err != nil || claim == nil || seen.FactorySnapshot != "hash-1" || claim.Run.FactorySnapshot != "hash-1" {
		t.Fatalf("claim = %+v, seen = %+v, err = %v", claim, seen, err)
	}
	if run, err := store.Run(t.Context(), queued.ID); err != nil || run.FactorySnapshot != "hash-1" {
		t.Fatalf("run = %+v, %v", run, err)
	}
}

func TestPruningFactorySnapshotsKeepsWhatRunsStillNeed(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	now := time.Now().UTC()
	setClock := func(at time.Time) {
		store.SetClock(func() time.Time { return at })
		saved.SetClock(func() time.Time { return at })
	}
	setClock(now)
	queueSnapshotRun(t, store, saved, "queued", "queued", false, false)
	queueSnapshotRun(t, store, saved, "running", "running", true, false)
	queueSnapshotRun(t, store, saved, "current", "current", true, true)
	queueSnapshotRun(t, store, saved, "finished", "finished", true, true)
	queueSnapshotRun(t, store, saved, "reused-1", "reused", true, true)

	setClock(now.Add(2 * factory.SnapshotGrace))
	queueSnapshotRun(t, store, saved, "reused-2", "reused", true, true)
	queueSnapshotRun(t, store, saved, "recent", "recent", true, true)

	deleted, err := saved.PruneSnapshots(t.Context(), "current")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted %d snapshots, want the finished one", deleted)
	}
	for hash, want := range map[string]bool{"queued": true, "running": true, "current": true, "reused": true, "recent": true, "finished": false} {
		_, err := saved.Snapshot(t.Context(), hash)
		if kept := err == nil; kept != want {
			t.Errorf("snapshot %s kept = %v (%v), want %v", hash, kept, err, want)
		}
	}
}

func TestSnapshotsInUseAreTheOnesQueuedAndRunningRunsHold(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	queueSnapshotRun(t, store, saved, "queued-1", "queued", false, false)
	queueSnapshotRun(t, store, saved, "queued-2", "queued", false, false)
	queueSnapshotRun(t, store, saved, "running", "running", true, false)
	queueSnapshotRun(t, store, saved, "finished", "finished", true, true)
	queueSnapshotRun(t, store, saved, "none", "", false, false)

	var inUse []string
	err := store.inTx(t.Context(), func(tx transaction) (err error) {
		inUse, err = activeSnapshots(t.Context(), tx)
		return err
	})
	slices.Sort(inUse)
	if err != nil || !slices.Equal(inUse, []string{"queued", "running"}) {
		t.Fatalf("in use = %v, %v", inUse, err)
	}
}
