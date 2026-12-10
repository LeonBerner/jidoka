package jobstore

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// openStoreWithFactory opens the factory beside the jobs on one database, as
// the control plane does: the factory keeps the snapshots that runs are queued
// with, and asks the runs store and the jobs store which of them are still used.
func openStoreWithFactory(t *testing.T) (*Store, *factory.Store) {
	t.Helper()
	db := databasetest.Open(t)
	runs := runstore.New(db)
	store := New(db, runs)
	return store, factory.NewStore(db, store)
}

// queueSnapshotRun queues a run on a new job with the snapshot hash. It
// claims the run when claim is set, and finishes it when finish is set.
func queueSnapshotRun(t *testing.T, store *Store, saved *factory.Store, key, hash string, claim, finish bool) runstore.Run {
	t.Helper()
	run, err := store.QueueRun(t.Context(), createJob(t, store, key).ID, "claude", saved.ForRun(hash, []byte(hash+" body")), 0)
	if err != nil {
		t.Fatal(err)
	}
	if claim || finish {
		claimed, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, store.now().Add(time.Hour), func(candidate runstore.Run, _ Job) bool { return candidate.ID == run.ID }, nil)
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
	// Queueing under the same hash keeps what is stored.
	if _, err := store.QueueRun(t.Context(), createJob(t, store, "second").ID, "claude", saved.ForRun("abc", []byte("other")), 0); err != nil {
		t.Fatal(err)
	}
	got, err := saved.Snapshot(t.Context(), "abc")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("snapshot = %v, %v", got, err)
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
	var seen runstore.Run
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), func(run runstore.Run, _ Job) bool {
		seen = run
		return true
	}, nil)
	if err != nil || claim == nil || seen.FactorySnapshot != "hash-1" || claim.Run.FactorySnapshot != "hash-1" {
		t.Fatalf("claim = %+v, seen = %+v, err = %v", claim, seen, err)
	}
	if run, err := store.runs.Get(t.Context(), queued.ID); err != nil || run.FactorySnapshot != "hash-1" {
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
	// A later queue marks a snapshot as used again, and a new one is fresh.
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
		inUse, err = store.runs.ActiveSnapshots(t.Context(), tx.Tx)
		return err
	})
	slices.Sort(inUse)
	if err != nil || !slices.Equal(inUse, []string{"queued", "running"}) {
		t.Fatalf("in use = %v, %v", inUse, err)
	}
}
