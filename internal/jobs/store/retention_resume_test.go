package jobstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func failedWithExpiredCheckpoint(t *testing.T, store *Store) (record.Job, string) {
	t.Helper()
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	job := createJob(t, store, "api:prune-resume")
	claim := claimRun(t, store, job)
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{
		RunID:      claim.Run.ID,
		Status:     runs.Failed,
		FailedStep: "work",
		Checkpoint: testCheckpoint("work"),
	}, jobstest.EndedAs(jobs.Failed).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(DefaultCheckpointRetention + time.Hour)
	return job, claim.Run.ID
}

func TestRetentionKeepsTheCheckpointAJobWillResumeFrom(t *testing.T) {
	store := openStore(t)
	job, runID := failedWithExpiredCheckpoint(t, store)
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET resume_checkpoint_run=? WHERE id=?`, runID, job.ID); err != nil {
		t.Fatal(err)
	}
	if result, err := store.ApplyRetention(t.Context(), Retention{}); err != nil || result.Checkpoints != 0 {
		t.Fatalf("ApplyRetention = (%+v, %v), want the checkpoint kept", result, err)
	}
	assertCheckpointExists(t, store, runID, true)
}

func TestRetentionWaitsForAJobRetryingFromACheckpoint(t *testing.T) {
	databasetest.RequirePostgres(t)
	store := openStore(t)
	ctx := t.Context()
	job, runID := failedWithExpiredCheckpoint(t, store)

	locked, release := make(chan struct{}), make(chan struct{})
	retried := make(chan error, 1)
	go func() {
		// RerunFromStep, held open once it locked the job and found the
		// checkpoint, before it commits.
		_, err := store.applyLocked(ctx, job.ID, store.now(), func(transaction, record.Job) (jobs.Event, error) {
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
		result Expired
		err    error
	}
	done := make(chan pruned, 1)
	go func() {
		result, err := store.ApplyRetention(ctx, Retention{})
		done <- pruned{result, err}
	}()

	waitUntilAPruneWaitsForAJob(t, store)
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
		t.Fatalf("ApplyRetention = (%+v, %v), want the checkpoint the retry resumes from kept", got.result, got.err)
	}
	assertCheckpointExists(t, store, runID, true)
	resumed, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil || resumed.CheckpointRunID != runID {
		t.Fatalf("QueueRun = (%+v, %v), want a run that resumes from %s", resumed, err, runID)
	}
}

func waitUntilAPruneWaitsForAJob(t *testing.T, store *Store) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := store.q().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pg_stat_activity a WHERE a.wait_event_type='Lock' AND a.query LIKE '%FROM jobs WHERE id IN%'
			AND EXISTS (SELECT 1 FROM pg_locks l WHERE l.pid=a.pid AND l.relation='jobs'::regclass)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the prune did not wait for the job's row")
		}
	}
}

func endedWithOldData(t *testing.T, store *Store, key string, now *time.Time) record.Job {
	t.Helper()
	ctx := t.Context()
	job := createJob(t, store, key)
	claim := claimRun(t, store, job)
	if _, err := store.IngestEvents(ctx, claim.Run.ID, []json.RawMessage{
		json.RawMessage(`{"sequence":1,"type":"process.output","stream":"stdout","encoding":"base64","data":"b25l"}`),
		json.RawMessage(`{"sequence":2,"type":"process.output","stream":"stdout","encoding":"base64","data":"dHdv"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: claim.Run.ID, Status: runs.Failed, FailedStep: "work", Patch: []byte("diff"), Checkpoint: testCheckpoint("work")}, jobstest.EndedAs(jobs.Failed).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(DefaultBlobRetention + time.Hour)
	return job
}

func TestRetentionAndADeleteOfTheSameJobBothFinish(t *testing.T) {
	databasetest.RequirePostgres(t)
	const never = 1000 * 24 * time.Hour
	for name, keep := range map[string]Retention{
		"blobs":       {Output: never, Checkpoints: never},
		"checkpoints": {Output: never, Blobs: never},
		"output":      {Blobs: never, Checkpoints: never},
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			ctx := t.Context()
			now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
			store.SetClock(func() time.Time { return now })
			job := endedWithOldData(t, store, "api:prune-delete", &now)

			locked, release := make(chan struct{}), make(chan struct{})
			releaseOnce := sync.OnceFunc(func() { close(release) })
			t.Cleanup(releaseOnce)
			deleted := make(chan error, 1)
			go func() {
				deleted <- store.inTx(ctx, func(tx transaction) error {
					if _, err := loadJobForUpdate(ctx, tx, job.ID); err != nil {
						return err
					}
					close(locked)
					<-release
					return deleteLockedJob(ctx, tx, job.ID)
				})
			}()
			<-locked
			pruned := make(chan error, 1)
			go func() {
				_, err := store.ApplyRetention(ctx, keep)
				pruned <- err
			}()
			waitUntilAPruneWaitsForAJob(t, store)
			releaseOnce()
			if err := <-deleted; err != nil {
				t.Errorf("delete the job while a prune waits for it: %v", err)
			}
			if err := <-pruned; err != nil {
				t.Errorf("prune while the job is deleted: %v", err)
			}
			if _, err := store.Job(ctx, job.ID); !errors.Is(err, record.ErrNotFound) {
				t.Errorf("Job = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestRetentionDoesNotWaitForAJobThatKeepsItsData(t *testing.T) {
	databasetest.RequirePostgres(t)
	store := openStore(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	inReview := endedWithOldData(t, store, "api:in-review", &now)
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET state='pr_ready' WHERE id=?`, inReview.ID); err != nil {
		t.Fatal(err)
	}

	if err := store.inTx(t.Context(), func(tx transaction) error {
		if _, err := loadJobForUpdate(t.Context(), tx, inReview.ID); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if expired, err := store.ApplyRetention(ctx, Retention{}); err != nil || expired.Total() != 0 {
			t.Errorf("ApplyRetention = (%+v, %v), want it to leave the locked job alone", expired, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetentionGoesPastARunWithNoJob(t *testing.T) {
	store := openStore(t)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	long := stamp(now.Add(-DefaultBlobRetention)).String
	if _, err := store.q().ExecContext(t.Context(), `INSERT INTO runs(id, job_id, kind, harness, status, queued_at, ended_at) VALUES('run_orphan', 'gone', 'agent', 'claude', 'failed', ?, ?)`, long, long); err != nil {
		t.Fatal(err)
	}
	endedWithOldData(t, store, "api:after-the-orphan", &now)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	expired, err := store.ApplyRetention(ctx, Retention{Blobs: 1000 * 24 * time.Hour})
	if err != nil || expired.CompactedRuns != 1 || expired.Checkpoints != 1 {
		t.Fatalf("ApplyRetention = (%+v, %v), want the run after the orphan compacted", expired, err)
	}
}

func TestRetentionPrunesMoreJobsThanOnePage(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	long := stamp(now.Add(-DefaultBlobRetention - time.Hour)).String
	for i := range retentionPage + 1 {
		job := createJob(t, store, fmt.Sprintf("api:page-%d", i))
		run := fmt.Sprintf("run_%d", i)
		for _, insert := range []struct {
			query string
			args  []any
		}{
			{`UPDATE jobs SET state='failed' WHERE id=?`, []any{job.ID}},
			{`INSERT INTO runs(id, job_id, kind, harness, status, queued_at, ended_at) VALUES(?, ?, 'agent', 'claude', 'failed', ?, ?)`, []any{run, job.ID, long, long}},
			{`INSERT INTO run_patches(run, body) VALUES(?, ?)`, []any{run, []byte("diff")}},
			{`INSERT INTO run_checkpoints(run, failed_step, head_sha, base_ref, base_sha, patch, worktree, control_files) VALUES(?, 'work', '', '', '', ?, ?, '{}')`, []any{run, []byte("p"), []byte("w")}},
		} {
			if _, err := store.q().ExecContext(ctx, insert.query, insert.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	expired, err := store.ApplyRetention(ctx, Retention{})
	if err != nil || expired.Patches != retentionPage+1 || expired.Checkpoints != retentionPage+1 {
		t.Fatalf("ApplyRetention = (%+v, %v), want every patch and checkpoint gone", expired, err)
	}
}
