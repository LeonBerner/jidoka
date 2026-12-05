package tickets

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestFactorySnapshotsAreStoredOnceByHash(t *testing.T) {
	store := openStore(t)
	if _, err := store.FactorySnapshot(t.Context(), "abc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing snapshot err = %v", err)
	}
	body := []byte{0, 1, 2, 'x'}
	for range 2 {
		if err := store.SaveFactorySnapshot(t.Context(), "abc", body); err != nil {
			t.Fatal(err)
		}
	}
	// A second save under the same hash keeps what is there.
	if err := store.SaveFactorySnapshot(t.Context(), "abc", []byte("other")); err != nil {
		t.Fatal(err)
	}
	got, err := store.FactorySnapshot(t.Context(), "abc")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("snapshot = %v, %v", got, err)
	}
}

func TestARunKeepsTheSnapshotItWasQueuedWith(t *testing.T) {
	store := openStore(t)
	queued, err := store.QueueRun(t.Context(), createTicket(t, store, "snapshot").ID, "claude", "hash-1")
	if err != nil || queued.FactorySnapshot != "hash-1" {
		t.Fatalf("queued = %+v, %v", queued, err)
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
	for _, hash := range []string{"queued", "running", "current", "finished"} {
		if err := store.SaveFactorySnapshot(t.Context(), hash, []byte(hash)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveFactorySnapshot(t.Context(), "unused", []byte("unused")); err != nil {
		t.Fatal(err)
	}
	store.SetClock(func() time.Time { return now.Add(2 * SnapshotGrace) })
	// Saved after the others, so still inside the grace period.
	if err := store.SaveFactorySnapshot(t.Context(), "recent", []byte("recent")); err != nil {
		t.Fatal(err)
	}
	for hash, status := range map[string]string{"queued": RunQueued, "running": RunRunning, "finished": RunSucceeded} {
		ticket := createTicket(t, store, "prune-"+hash)
		run, err := store.QueueRun(t.Context(), ticket.ID, "claude", hash)
		if err != nil {
			t.Fatal(err)
		}
		switch status {
		case RunRunning, RunSucceeded:
			if _, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, now.Add(time.Hour), func(candidate Run, _ Ticket) bool { return candidate.ID == run.ID }); err != nil {
				t.Fatal(err)
			}
		}
		if status == RunSucceeded {
			completeRun(t, store, run.ID, StatePRReady)
		}
	}
	deleted, err := store.PruneFactorySnapshots(t.Context(), "current")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 2 {
		t.Fatalf("deleted %d snapshots, want finished and unused", deleted)
	}
	for hash, want := range map[string]bool{"queued": true, "running": true, "current": true, "recent": true, "finished": false, "unused": false} {
		_, err := store.FactorySnapshot(t.Context(), hash)
		if kept := err == nil; kept != want {
			t.Errorf("snapshot %s kept = %v (%v), want %v", hash, kept, err, want)
		}
	}
}
