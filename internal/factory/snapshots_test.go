package factory

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

// useSnapshot is what a queue does in the transaction that inserts a run.
func useSnapshot(t *testing.T, store *Store, db *database.DB, hash string, body []byte) {
	t.Helper()
	err := db.InTxNative(t.Context(), func(tx *sql.Tx, _ database.Querier) error {
		return store.UseSnapshot(t.Context(), tx, hash, body)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotsAreStoredOnceByHash(t *testing.T) {
	store, db := openStore(t, nil)
	if _, err := store.Snapshot(t.Context(), "abc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing snapshot err = %v", err)
	}
	body := []byte{0, 1, 2, 'x'}
	useSnapshot(t, store, db, "abc", body)
	// Using the same hash again keeps what is stored.
	useSnapshot(t, store, db, "abc", []byte("other"))
	got, err := store.Snapshot(t.Context(), "abc")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("snapshot = %v, %v", got, err)
	}
}

func TestPruneDeletesSnapshotsNothingNeedsAnymore(t *testing.T) {
	store, db := openStore(t, runs{"queued"})
	now := time.Now().UTC()
	at := func(moment time.Time) { store.SetClock(func() time.Time { return moment }) }
	at(now)
	for _, hash := range []string{"queued", "current", "finished", "reused"} {
		useSnapshot(t, store, db, hash, []byte(hash+" body"))
	}

	at(now.Add(2 * SnapshotGrace))
	// A later use marks a snapshot as used again, and a new one is fresh.
	useSnapshot(t, store, db, "reused", []byte("reused body"))
	useSnapshot(t, store, db, "recent", []byte("recent body"))

	deleted, err := store.PruneSnapshots(t.Context(), "current")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted %d snapshots, want the finished one", deleted)
	}
	for hash, want := range map[string]bool{"queued": true, "current": true, "reused": true, "recent": true, "finished": false} {
		_, err := store.Snapshot(t.Context(), hash)
		if kept := err == nil; kept != want {
			t.Errorf("snapshot %s kept = %v (%v), want %v", hash, kept, err, want)
		}
	}
}

type failingRuns struct{ err error }

func (r failingRuns) SnapshotsInUse(context.Context, database.Querier) ([]string, error) {
	return nil, r.err
}

func TestPruneDeletesNothingWhenTheRunsCannotBeAsked(t *testing.T) {
	db, boom := databaseWithSnapshot(t), errors.New("boom")
	store := NewStore(db, failingRuns{boom})
	store.SetClock(func() time.Time { return time.Now().Add(2 * SnapshotGrace) })
	if deleted, err := store.PruneSnapshots(t.Context(), ""); !errors.Is(err, boom) || deleted != 0 {
		t.Fatalf("deleted = %d, err = %v", deleted, err)
	}
	if _, err := store.Snapshot(t.Context(), "old"); err != nil {
		t.Fatalf("snapshot lost: %v", err)
	}
}

// databaseWithSnapshot opens a database that holds the snapshot "old".
func databaseWithSnapshot(t *testing.T) *database.DB {
	t.Helper()
	store, db := openStore(t, nil)
	useSnapshot(t, store, db, "old", []byte("old body"))
	return db
}
