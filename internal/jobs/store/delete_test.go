package jobstore

import (
	"encoding/json"
	"errors"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestDeleteJobRemovesAllRelatedRows(t *testing.T) {
	ctx := t.Context()

	populate := func(t *testing.T, store *Store, key string, finalState jobs.State) (Job, string, string) {
		t.Helper()
		job := createJob(t, store, key)
		claim := claimRun(t, store, job)
		if _, err := store.runs.IngestEvents(ctx, claim.Run.ID, []json.RawMessage{
			json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:01:00Z","type":"step.started","message":"name=work"}`),
		}); err != nil {
			t.Fatalf("IngestRunEvents: %v", err)
		}
		completion := runstore.Completion{
			RunID:      claim.Run.ID,
			Status:     runs.Failed,
			FailedStep: "work",
			Stages:     []runnerv1.StageResult{{Name: "work", Kind: "step", State: string(runs.Failed), DurationMillis: 100}},
			Patch:      []byte("diff --git a/a b/a\n"),
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep:   "work",
				HeadSHA:      "abc123",
				BaseRef:      "main",
				Patch:        []byte("patch"),
				ControlFiles: map[string]string{"note.txt": "hi"},
			},
		}
		if _, _, err := store.CompleteRun(ctx, completion, jobstest.EndedAs(jobs.Failed), nil, nil); err != nil {
			t.Fatalf("CompleteRun: %v", err)
		}
		// Rerun once to record a human touch, then settle into finalState.
		if _, err := store.Rerun(ctx, job.ID, "alice", ""); err != nil {
			t.Fatalf("Rerun: %v", err)
		}
		checkpointRunID := claim.Run.ID
		if finalState == jobs.Cancelled {
			if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
				t.Fatalf("Cancel: %v", err)
			}
		} else {
			claim2 := claimRun(t, store, job)
			if finalState == jobs.Failed {
				checkpointRunID = claim2.Run.ID
				if _, _, err := store.CompleteRun(ctx, runstore.Completion{
					RunID:      claim2.Run.ID,
					Status:     runs.Failed,
					FailedStep: "work",
					Checkpoint: &runnerv1.Checkpoint{
						FailedStep: "work",
						HeadSHA:    "def456",
						BaseRef:    "main",
						Patch:      []byte("patch2"),
					},
				}, jobstest.EndedAs(jobs.Failed), nil, nil); err != nil {
					t.Fatalf("CompleteRun(failed): %v", err)
				}
			} else {
				completeRun(t, store, claim2.Run.ID, finalState)
			}
		}
		if err := store.inTx(ctx, func(tx transaction) error {
			return writeOutbox(ctx, tx, job.ID, []outbound{{kind: DeliverTracker, key: "seed:" + job.ID, payload: TrackerMessage{Source: "linear", Issue: "x", Milestone: jobs.MilestoneStarted}}}, store.now())
		}); err != nil {
			t.Fatalf("write outbox: %v", err)
		}
		return job, claim.Run.ID, checkpointRunID
	}

	count := func(t *testing.T, store *Store, query string, arg any) int {
		t.Helper()
		var n int
		if err := store.q().QueryRowContext(ctx, query, arg).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}

	for _, state := range []jobs.State{jobs.Done, jobs.Failed, jobs.Cancelled, jobs.PRReady} {
		t.Run(string(state), func(t *testing.T) {
			store := openStore(t)
			victim, victimRunID, victimCheckpointRunID := populate(t, store, "victim:"+string(state), state)
			survivor, survivorRunID, survivorCheckpointRunID := populate(t, store, "survivor:"+string(state), jobs.Failed)

			if err := store.DeleteJob(ctx, victim.ID); err != nil {
				t.Fatalf("DeleteJob(%s): %v", state, err)
			}

			if _, err := store.Job(ctx, victim.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("deleted job lookup = %v, want ErrNotFound", err)
			}
			for _, check := range []struct {
				name, query string
				arg         any
			}{
				{"jobs", `SELECT COUNT(*) FROM jobs WHERE id=?`, victim.ID},
				{"runs", `SELECT COUNT(*) FROM runs WHERE job_id=?`, victim.ID},
				{"run_activity_events", `SELECT COUNT(*) FROM run_activity_events WHERE run=?`, victimRunID},
				{"run_progress", `SELECT COUNT(*) FROM run_progress WHERE run=?`, victimRunID},
				{"run_stages", `SELECT COUNT(*) FROM run_stages WHERE run=?`, victimRunID},
				{"run_patches", `SELECT COUNT(*) FROM run_patches WHERE run=?`, victimRunID},
				{"run_checkpoints", `SELECT COUNT(*) FROM run_checkpoints WHERE run=?`, victimCheckpointRunID},
				{"job_entries", `SELECT COUNT(*) FROM job_entries WHERE job_id=?`, victim.ID},
				{"outbox", `SELECT COUNT(*) FROM outbox WHERE job_id=?`, victim.ID},
				{"human_touches", `SELECT COUNT(*) FROM human_touches WHERE job_id=?`, victim.ID},
			} {
				if n := count(t, store, check.query, check.arg); n != 0 {
					t.Fatalf("%s still has %d rows for deleted job", check.name, n)
				}
			}

			// Ensure sibling job and its child rows were untouched.
			if _, err := store.Job(ctx, survivor.ID); err != nil {
				t.Fatalf("survivor job missing: %v", err)
			}
			for _, check := range []struct {
				name, query string
				arg         any
			}{
				{"runs", `SELECT COUNT(*) FROM runs WHERE job_id=?`, survivor.ID},
				{"run_activity_events", `SELECT COUNT(*) FROM run_activity_events WHERE run=?`, survivorRunID},
				{"run_progress", `SELECT COUNT(*) FROM run_progress WHERE run=?`, survivorRunID},
				{"run_stages", `SELECT COUNT(*) FROM run_stages WHERE run=?`, survivorRunID},
				{"run_patches", `SELECT COUNT(*) FROM run_patches WHERE run=?`, survivorRunID},
				{"run_checkpoints", `SELECT COUNT(*) FROM run_checkpoints WHERE run=?`, survivorCheckpointRunID},
				{"job_entries", `SELECT COUNT(*) FROM job_entries WHERE job_id=?`, survivor.ID},
				{"outbox", `SELECT COUNT(*) FROM outbox WHERE job_id=?`, survivor.ID},
				{"human_touches", `SELECT COUNT(*) FROM human_touches WHERE job_id=?`, survivor.ID},
			} {
				if n := count(t, store, check.query, check.arg); n == 0 {
					t.Fatalf("survivor %s lost its rows", check.name)
				}
			}
		})
	}
}

func TestDeleteJobRejectsWorkingActiveRunsAndMissing(t *testing.T) {
	ctx := t.Context()

	t.Run("missing", func(t *testing.T) {
		store := openStore(t)
		if err := store.DeleteJob(ctx, "j_missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing job = %v, want ErrNotFound", err)
		}
	})

	t.Run("working and queued", func(t *testing.T) {
		store := openStore(t)
		working := createJob(t, store, "api:working")
		if err := store.DeleteJob(ctx, working.ID); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("working job = %v, want jobs.ErrStillWorking", err)
		}
		if _, err := store.QueueRun(ctx, working.ID, "claude", nil, 0); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteJob(ctx, working.ID); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("queued job = %v, want jobs.ErrStillWorking", err)
		}
	})

	t.Run("cancelled with active run", func(t *testing.T) {
		store := openStore(t)
		running := createJob(t, store, "api:running-cancel")
		claim := claimRun(t, store, running)
		if claim.Run.JobID != running.ID {
			t.Fatalf("claimed run for %s, want %s", claim.Run.JobID, running.ID)
		}
		if _, err := store.Cancel(ctx, running.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteJob(ctx, running.ID); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("cancelled job with active run = %v, want jobs.ErrStillWorking", err)
		}
		if _, err := store.Job(ctx, running.ID); err != nil {
			t.Fatalf("refused deletion should leave job intact: %v", err)
		}

		// Once the running run finishes, the cancelled job can be deleted.
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: claim.Run.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Done), nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteJob(ctx, running.ID); err != nil {
			t.Fatalf("DeleteJob after run ended = %v", err)
		}
		if _, err := store.Job(ctx, running.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted job lookup = %v, want ErrNotFound", err)
		}
	})
}
