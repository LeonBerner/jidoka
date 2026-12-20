package factory

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

// useSnapshot is what a queue does in the transaction that inserts a run.
func useSnapshot(t *testing.T, store *Store, db *database.DB, hash string, body []byte) {
	t.Helper()
	err := db.InTx(t.Context(), func(tx *sql.Tx) error {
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

func (r failingRuns) SnapshotsInUse(context.Context, *sql.Tx) ([]string, error) {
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

func databaseWithSnapshot(t *testing.T) *database.DB {
	t.Helper()
	store, db := openStore(t, nil)
	useSnapshot(t, store, db, "old", []byte("old body"))
	return db
}

// queuedRuns answers for the runs in a table of the test's own, inside the
// prune's transaction, as the jobs store answers for the runs table.
type queuedRuns struct{ asked chan<- struct{} }

func (r queuedRuns) SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error) {
	if r.asked != nil {
		r.asked <- struct{}{}
	}
	rows, err := tx.QueryContext(ctx, "SELECT hash FROM test_queued_runs")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		hashes = append(hashes, hash)
	}
	return hashes, rows.Err()
}

// openRacingStore stores the snapshot "old" an hour and more before the store's
// clock, so a prune finds it stale and no run uses it.
func openRacingStore(t *testing.T, users SnapshotUser) (*Store, *database.DB) {
	t.Helper()
	db := databasetest.Open(t)
	if _, err := db.Pool().ExecContext(t.Context(), "CREATE TABLE test_queued_runs (hash TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, users)
	now := time.Now().UTC()
	store.SetClock(func() time.Time { return now })
	useSnapshot(t, store, db, "old", []byte("old body"))
	store.SetClock(func() time.Time { return now.Add(2 * SnapshotGrace) })
	return store, db
}

// waitForRowLock returns once a transaction waits for a factory_snapshots row's
// lock. SQLite runs one writing transaction at a time, so there it only gives
// the other one a moment to start waiting.
func waitForRowLock(t *testing.T, db *database.DB) {
	t.Helper()
	if db.Engine() != database.Postgres {
		time.Sleep(50 * time.Millisecond)
		return
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		err := db.Pool().QueryRowContext(t.Context(), `SELECT count(*) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation
			WHERE l.locktype = 'tuple' AND c.relname = 'factory_snapshots' AND c.relnamespace = current_schema()::regnamespace`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("nothing waited for a snapshot row's lock")
}

func TestAPruneKeepsTheSnapshotARunIsBeingQueuedWith(t *testing.T) {
	// A queue whose clock finds the row fresh only reads it, as one does that
	// read it long before it commits. One that finds it stale writes it.
	for name, queueAt := range map[string]time.Duration{"reading": -2*SnapshotGrace + time.Minute, "writing": 0} {
		t.Run(name, func(t *testing.T) {
			pruner, db := openRacingStore(t, queuedRuns{})
			queuer := NewStore(db, queuedRuns{})
			at := pruner.now().Add(queueAt)
			queuer.SetClock(func() time.Time { return at })
			queue, err := db.Pool().BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = queue.Rollback() }()
			if err := queuer.UseSnapshot(t.Context(), queue, "old", []byte("old body")); err != nil {
				t.Fatal(err)
			}

			pruned := make(chan error, 1)
			go func() {
				_, err := pruner.PruneSnapshots(t.Context(), "")
				pruned <- err
			}()
			waitForRowLock(t, db)
			if _, err := queue.ExecContext(t.Context(), "INSERT INTO test_queued_runs(hash) VALUES ('old')"); err != nil {
				t.Fatal(err)
			}
			if err := queue.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := <-pruned; err != nil {
				t.Fatal(err)
			}
			if _, err := pruner.Snapshot(t.Context(), "old"); err != nil {
				t.Fatalf("the prune deleted the snapshot of a run queued while it ran: %v", err)
			}
		})
	}
}

func TestARunQueuedWhileAPruneDeletesItsSnapshotStoresItAgain(t *testing.T) {
	asked, release := make(chan struct{}), make(chan struct{})
	store, db := openRacingStore(t, blockingRuns{queuedRuns{asked: asked}, release})
	pruned := make(chan error, 1)
	go func() {
		_, err := store.PruneSnapshots(t.Context(), "")
		pruned <- err
	}()
	<-asked // The prune holds its lock on the stale row.

	queued := make(chan error, 1)
	go func() {
		queued <- db.InTx(t.Context(), func(tx *sql.Tx) error {
			if err := store.UseSnapshot(t.Context(), tx, "old", []byte("old body")); err != nil {
				return err
			}
			_, err := tx.ExecContext(t.Context(), "INSERT INTO test_queued_runs(hash) VALUES ('old')")
			return err
		})
	}()
	waitForRowLock(t, db)
	close(release)
	if err := <-pruned; err != nil {
		t.Fatal(err)
	}
	if err := <-queued; err != nil {
		t.Fatal(err)
	}
	if body, err := store.Snapshot(t.Context(), "old"); err != nil || string(body) != "old body" {
		t.Fatalf("snapshot = %q, %v, want the queue to store it again", body, err)
	}
}

// blockingRuns answers only once release is closed.
type blockingRuns struct {
	runs    queuedRuns
	release <-chan struct{}
}

func (r blockingRuns) SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error) {
	hashes, err := r.runs.SnapshotsInUse(ctx, tx)
	<-r.release
	return hashes, err
}

func TestQueuesFromOneFactoryDoNotWaitForEachOther(t *testing.T) {
	databasetest.RequirePostgres(t)
	store, db := openStore(t, nil)
	useSnapshot(t, store, db, "abc", []byte("body"))
	first, err := db.Pool().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback() }()
	if err := store.UseSnapshot(t.Context(), first, "abc", []byte("body")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '1s'"); err != nil {
			return err
		}
		return store.UseSnapshot(ctx, tx, "abc", []byte("body"))
	})
	if err != nil {
		t.Fatalf("a second queue waited for the first: %v", err)
	}
}

func TestAQueueMovesUsedAtOnOnlyOnceItIsStale(t *testing.T) {
	store, db := openStore(t, nil)
	now := time.Now().UTC()
	usedAt := func() string {
		var stamp string
		if err := db.Pool().QueryRowContext(t.Context(), "SELECT used_at FROM factory_snapshots").Scan(&stamp); err != nil {
			t.Fatal(err)
		}
		return stamp
	}
	for _, step := range []struct {
		at   time.Duration
		want time.Duration
	}{{0, 0}, {snapshotTouchEvery - time.Second, 0}, {snapshotTouchEvery + time.Second, snapshotTouchEvery + time.Second}} {
		store.SetClock(func() time.Time { return now.Add(step.at) })
		useSnapshot(t, store, db, "abc", []byte("body"))
		if got, want := usedAt(), database.Stamp(now.Add(step.want)); got != want {
			t.Errorf("used_at after a queue at +%s = %s, want %s", step.at, got, want)
		}
	}
}
