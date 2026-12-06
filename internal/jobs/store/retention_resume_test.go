package jobstore

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// failedWithExpiredCheckpoint makes a failed job whose latest run saved a
// checkpoint that is past the checkpoint TTL, and returns them.
func failedWithExpiredCheckpoint(t *testing.T, store *Store) (Ticket, string) {
	t.Helper()
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	ticket := createTicket(t, store, "api:prune-resume")
	claim := claimRun(t, store, ticket)
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{
		RunID:      claim.Run.ID,
		Status:     runs.Failed,
		FailedStep: "work",
		Checkpoint: testCheckpoint("work"),
	}, endedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(DefaultCheckpointRetention + time.Hour)
	return ticket, claim.Run.ID
}

func TestPruneRunBlobsKeepsTheCheckpointAJobWillResumeFrom(t *testing.T) {
	store := openStore(t)
	ticket, runID := failedWithExpiredCheckpoint(t, store)
	if _, err := store.q().ExecContext(t.Context(), `UPDATE tickets SET resume_checkpoint_run=? WHERE id=?`, runID, ticket.ID); err != nil {
		t.Fatal(err)
	}
	if result, err := store.PruneRunBlobs(t.Context(), RetentionPolicy{}); err != nil || result.Checkpoints != 0 {
		t.Fatalf("PruneRunBlobs = (%+v, %v), want the checkpoint kept", result, err)
	}
	assertCheckpointExists(t, store, runID, true)
}

// A job's retry commits between the prune's first look and its deletes. That
// can only happen on PostgreSQL, where transactions interleave at READ
// COMMITTED. The prune has to wait for the job's row, see the retry, and keep
// the checkpoint it resumes from. SQLite runs one transaction at a time.
func TestPruneRunBlobsWaitsForAJobRetryingFromACheckpoint(t *testing.T) {
	databasetest.RequirePostgres(t)
	store := openStore(t)
	ctx := t.Context()
	ticket, runID := failedWithExpiredCheckpoint(t, store)

	locked, release := make(chan struct{}), make(chan struct{})
	retried := make(chan error, 1)
	go func() {
		// RerunFromStep, held open once it has locked the job and found the
		// checkpoint, before it commits.
		_, err := store.applyLocked(ctx, ticket.ID, store.now(), func(transaction, Ticket) (jobs.Event, error) {
			close(locked)
			<-release
			return jobs.RunAgain{By: "alice", Touch: jobs.TouchRerun, FromStep: "work", CheckpointRun: runID}, nil
		})
		retried <- err
	}()
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(release)
		}
	}
	t.Cleanup(releaseOnce)
	<-locked

	type pruned struct {
		result runstore.PruneResult
		err    error
	}
	done := make(chan pruned, 1)
	go func() {
		result, err := store.PruneRunBlobs(ctx, RetentionPolicy{})
		done <- pruned{result, err}
	}()

	// The prune is stuck on the job's row once PostgreSQL shows a backend
	// waiting on a lock in the statement that locks the jobs.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := store.q().QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE '%FROM tickets WHERE id IN%'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the prune did not wait for the job's row")
		}
	}
	select {
	case got := <-done:
		t.Fatalf("the prune finished while the job was locked: %+v, %v", got.result, got.err)
	default:
	}

	releaseOnce()
	if err := <-retried; err != nil {
		t.Fatalf("retry: %v", err)
	}
	got := <-done
	if got.err != nil || got.result.Checkpoints != 0 {
		t.Fatalf("PruneRunBlobs = (%+v, %v), want the checkpoint the retry resumes from kept", got.result, got.err)
	}
	assertCheckpointExists(t, store, runID, true)
	resumed, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
	if err != nil || resumed.CheckpointRunID != runID {
		t.Fatalf("QueueRun = (%+v, %v), want a run that resumes from %s", resumed, err, runID)
	}
}
