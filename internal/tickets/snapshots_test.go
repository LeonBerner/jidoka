package tickets

import (
	"bytes"
	"errors"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"testing"
	"time"
)

// queueSnapshotRun queues a run on a new ticket with the snapshot hash. It
// claims the run when claim is set, and finishes it when finish is set.
func queueSnapshotRun(t *testing.T, store *Store, key, hash string, claim, finish bool) Run {
	t.Helper()
	run, err := store.QueueRun(t.Context(), createTicket(t, store, key).ID, "claude", hash, []byte(hash+" body"))
	if err != nil {
		t.Fatal(err)
	}
	if claim || finish {
		claimed, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, store.now().Add(time.Hour), func(candidate Run, _ Ticket) bool { return candidate.ID == run.ID })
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
	store := openStore(t)
	if _, err := store.FactorySnapshot(t.Context(), "abc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing snapshot err = %v", err)
	}
	body := []byte{0, 1, 2, 'x'}
	first, err := store.QueueRun(t.Context(), createTicket(t, store, "first").ID, "claude", "abc", body)
	if err != nil || first.FactorySnapshot != "abc" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	// Queueing under the same hash keeps what is stored.
	if _, err := store.QueueRun(t.Context(), createTicket(t, store, "second").ID, "claude", "abc", []byte("other")); err != nil {
		t.Fatal(err)
	}
	got, err := store.FactorySnapshot(t.Context(), "abc")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("snapshot = %v, %v", got, err)
	}
}

func TestARunWithNoSnapshotStoresNone(t *testing.T) {
	store := openStore(t)
	run, err := store.QueueRun(t.Context(), createTicket(t, store, "none").ID, "claude", "", nil)
	if err != nil || run.FactorySnapshot != "" {
		t.Fatalf("run = %+v, %v", run, err)
	}
	var stored int
	if err := store.q().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM factory_snapshots`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("stored = %d, %v", stored, err)
	}
}

func TestARunKeepsTheSnapshotItWasQueuedWith(t *testing.T) {
	store := openStore(t)
	queued := queueSnapshotRun(t, store, "snapshot", "hash-1", false, false)
	if queued.FactorySnapshot != "hash-1" {
		t.Fatalf("queued = %+v", queued)
	}
	var seen Run
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), func(run Run, _ Ticket) bool {
		seen = run
		return true
	})
	if err != nil || claim == nil || seen.FactorySnapshot != "hash-1" || claim.Run.FactorySnapshot != "hash-1" {
		t.Fatalf("claim = %+v, seen = %+v, err = %v", claim, seen, err)
	}
	if run, err := store.Run(t.Context(), queued.ID); err != nil || run.FactorySnapshot != "hash-1" {
		t.Fatalf("run = %+v, %v", run, err)
	}
}

func TestPruneFactorySnapshotsKeepsWhatIsStillNeeded(t *testing.T) {
	store := openStore(t)
	now := time.Now().UTC()
	store.SetClock(func() time.Time { return now })
	queueSnapshotRun(t, store, "queued", "queued", false, false)
	queueSnapshotRun(t, store, "running", "running", true, false)
	queueSnapshotRun(t, store, "current", "current", true, true)
	queueSnapshotRun(t, store, "finished", "finished", true, true)
	queueSnapshotRun(t, store, "reused-1", "reused", true, true)

	store.SetClock(func() time.Time { return now.Add(2 * SnapshotGrace) })
	// A later queue marks a snapshot as used again, and a new one is fresh.
	queueSnapshotRun(t, store, "reused-2", "reused", true, true)
	queueSnapshotRun(t, store, "recent", "recent", true, true)

	deleted, err := store.PruneFactorySnapshots(t.Context(), "current")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted %d snapshots, want the finished one", deleted)
	}
	for hash, want := range map[string]bool{"queued": true, "running": true, "current": true, "reused": true, "recent": true, "finished": false} {
		_, err := store.FactorySnapshot(t.Context(), hash)
		if kept := err == nil; kept != want {
			t.Errorf("snapshot %s kept = %v (%v), want %v", hash, kept, err, want)
		}
	}
}
