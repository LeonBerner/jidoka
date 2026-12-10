package jobstore

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func testCheckpoint(step string) *runnerv1.Checkpoint {
	return &runnerv1.Checkpoint{
		FailedStep:   step,
		HeadSHA:      "abc123",
		BaseRef:      "origin/main",
		BaseSHA:      "000base",
		Patch:        []byte("diff --git a/a b/a\n"),
		Worktree:     []byte("worktree"),
		ControlFiles: map[string]string{"spec.md": "# Spec\n"},
	}
}

func assertCheckpointExists(t *testing.T, store *Store, runID string, want bool) {
	t.Helper()
	_, err := store.runs.Checkpoint(t.Context(), runID)
	if want && err != nil {
		t.Fatalf("RunCheckpoint(%s) = %v, want checkpoint to exist", runID, err)
	}
	if !want && !errors.Is(err, runstore.ErrNotFound) {
		t.Fatalf("RunCheckpoint(%s) = %v, want ErrNotFound", runID, err)
	}
}

func TestSupersededCheckpointsCleanedUpImmediately(t *testing.T) {
	ctx := t.Context()

	t.Run("resumed step rerun succeeds into done or pr_ready or mid-run working", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			finalState  jobs.State
			addMidInput bool
		}{
			{name: "done", finalState: jobs.Done},
			{name: "pr_ready", finalState: jobs.PRReady},
			{name: "mid-run input working", finalState: jobs.PRReady, addMidInput: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				store := openStore(t)
				job, run1, run2 := setupResumedRun(t, store, "api:cleanup:"+tc.name)
				// Create a sibling job with an active failed checkpoint to ensure isolation.
				sibling := createJob(t, store, "api:sibling:"+tc.name)
				sibClaim := claimRun(t, store, sibling)
				if _, _, err := store.CompleteRun(ctx, runstore.Completion{
					RunID:      sibClaim.Run.ID,
					Status:     runs.Failed,
					FailedStep: "review",
					Checkpoint: testCheckpoint("review"),
				}, endedAs(jobs.Failed), nil, nil); err != nil {
					t.Fatal(err)
				}

				assertCheckpointExists(t, store, run1.ID, true)
				if tc.addMidInput {
					if _, added, err := store.AddInput(ctx, job.ID, Input{
						Kind:      EntryComment,
						Author:    "bob",
						Body:      "Follow up",
						SourceKey: "api:mid:" + tc.name,
					}); err != nil || !added {
						t.Fatalf("AddInput = (%v, %v)", added, err)
					}
				}
				if _, _, err := store.CompleteRun(ctx, runstore.Completion{
					RunID:  run2.ID,
					Status: runs.Succeeded,
					Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Done"},
				}, runEnd{State: tc.finalState, PRNumber: 12}.ended(), nil, nil); err != nil {
					t.Fatal(err)
				}
				assertCheckpointExists(t, store, run1.ID, false)
				assertCheckpointExists(t, store, sibClaim.Run.ID, true)
			})
		}
	})

	t.Run("approved gate resumed run succeeds clears gate checkpoint", func(t *testing.T) {
		store := openStore(t)
		job := createJob(t, store, "api:gate-approve-cleanup")
		_, gateRun := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Ship?"}, nil, true)
		assertCheckpointExists(t, store, gateRun.ID, true)

		if _, err := store.ApproveGate(ctx, job.ID, "alice", "go", "implement"); err != nil {
			t.Fatal(err)
		}
		// Checkpoint must still exist while resumed run is queued/running.
		assertCheckpointExists(t, store, gateRun.ID, true)

		resumed, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(time.Hour), nil, nil)
		if err != nil || claim == nil || claim.Run.ID != resumed.ID {
			t.Fatalf("ClaimRun = (%+v, %v)", claim, err)
		}
		assertCheckpointExists(t, store, gateRun.ID, true)

		// Interrupted resumed run preserves gate checkpoint for automatic retry.
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{
			RunID:  resumed.ID,
			Status: runs.Cancelled,
		}, endedAs(jobs.Working), nil, nil); err != nil {
			t.Fatal(err)
		}
		assertCheckpointExists(t, store, gateRun.ID, true)

		retryRun, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if retryRun.CheckpointRunID != gateRun.ID {
			t.Fatalf("retryRun.CheckpointRunID = %q, want %q", retryRun.CheckpointRunID, gateRun.ID)
		}
		claim2, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(time.Hour), nil, nil)
		if err != nil || claim2 == nil || claim2.Run.ID != retryRun.ID {
			t.Fatalf("ClaimRun retry = (%+v, %v)", claim2, err)
		}
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{
			RunID:  retryRun.ID,
			Status: runs.Succeeded,
		}, endedAs(jobs.Done), nil, nil); err != nil {
			t.Fatal(err)
		}
		assertCheckpointExists(t, store, gateRun.ID, false)
	})

	t.Run("second gate or second failure supersedes earlier checkpoint while preserving latest", func(t *testing.T) {
		store := openStore(t)
		job := createJob(t, store, "api:two-gates")
		_, gate1Run := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Spec?"}, nil, true)
		assertCheckpointExists(t, store, gate1Run.ID, true)

		if _, err := store.ApproveGate(ctx, job.ID, "alice", "ok", "implement"); err != nil {
			t.Fatal(err)
		}
		_, gate2Run := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-prod", Message: "Prod?"}, nil, true)
		assertCheckpointExists(t, store, gate1Run.ID, false)
		assertCheckpointExists(t, store, gate2Run.ID, true)

		if _, err := store.ApproveGate(ctx, job.ID, "alice", "ok", "deploy"); err != nil {
			t.Fatal(err)
		}
		run3, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(time.Hour), nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{
			RunID:      run3.ID,
			Status:     runs.Failed,
			FailedStep: "deploy",
			Checkpoint: testCheckpoint("deploy"),
		}, endedAs(jobs.Failed), nil, nil); err != nil {
			t.Fatal(err)
		}
		assertCheckpointExists(t, store, gate2Run.ID, false)
		assertCheckpointExists(t, store, run3.ID, true)
		// LatestCheckpoint still returns run3 for step rerun.
		cpRunID, cp, err := store.LatestCheckpoint(ctx, job.ID)
		if err != nil || cpRunID != run3.ID || cp.FailedStep != "deploy" {
			t.Fatalf("LatestCheckpoint = (%q, %+v, %v)", cpRunID, cp, err)
		}
	})

	t.Run("cancel, deny gate, expire gate, apply done/cancelled, and PR merge delete checkpoints", func(t *testing.T) {
		t.Run("cancel waiting job", func(t *testing.T) {
			store := openStore(t)
			job := createJob(t, store, "api:cancel-wait")
			_, gateRun := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Spec?"}, nil, true)
			if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
				t.Fatal(err)
			}
			assertCheckpointExists(t, store, gateRun.ID, false)
		})

		t.Run("deny gate", func(t *testing.T) {
			store := openStore(t)
			job := createJob(t, store, "api:deny-gate")
			_, gateRun := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Spec?"}, nil, true)
			if _, err := store.DenyGate(ctx, job.ID, "alice", "no"); err != nil {
				t.Fatal(err)
			}
			assertCheckpointExists(t, store, gateRun.ID, false)
		})

		t.Run("expire gate", func(t *testing.T) {
			store := openStore(t)
			now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
			store.SetClock(func() time.Time { return now })
			job := createJob(t, store, "api:expire-gate")
			timeout := now.Add(time.Hour)
			_, gateRun := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Spec?", TimeoutAt: &timeout}, nil, true)
			if _, applied, err := store.ExpireGate(ctx, job.ID, timeout.Add(time.Minute)); err != nil || !applied {
				t.Fatalf("ExpireGate = (%v, %v)", applied, err)
			}
			assertCheckpointExists(t, store, gateRun.ID, false)
		})

		t.Run("Apply to done", func(t *testing.T) {
			store := openStore(t)
			job := createJob(t, store, "api:apply-done")
			claim := claimRun(t, store, job)
			if _, _, err := store.CompleteRun(ctx, runstore.Completion{
				RunID:      claim.Run.ID,
				Status:     runs.Failed,
				FailedStep: "review",
				Checkpoint: testCheckpoint("review"),
			}, endedAs(jobs.Failed), nil, nil); err != nil {
				t.Fatal(err)
			}
			assertCheckpointExists(t, store, claim.Run.ID, true)
			if _, applied, err := store.Apply(ctx, job.ID, jobs.PRSeen{Listed: reload(t, store, job.ID).Generation(), State: jobs.PRMerged, At: store.now()}); err != nil || !applied {
				t.Fatalf("Apply = (%v, %v)", applied, err)
			}
			assertCheckpointExists(t, store, claim.Run.ID, false)
		})

		t.Run("SetPRState merges failed job to done", func(t *testing.T) {
			store := openStore(t)
			now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
			store.SetClock(func() time.Time { return now })
			job := createJob(t, store, "api:failed-pr-merge")
			claim := claimRun(t, store, job)
			if _, _, err := store.CompleteRun(ctx, runstore.Completion{
				RunID:      claim.Run.ID,
				Status:     runs.Failed,
				FailedStep: "merge-gate",
				Checkpoint: testCheckpoint("merge-gate"),
			}, endedAsPR(jobs.Failed, 77), nil, nil); err != nil {
				t.Fatal(err)
			}
			assertCheckpointExists(t, store, claim.Run.ID, true)
			openJobs, err := store.JobsWithOpenPRs(ctx)
			if err != nil || len(openJobs) != 1 {
				t.Fatalf("JobsWithOpenPRs = (%d, %v)", len(openJobs), err)
			}
			updated, same, err := store.SetPRState(ctx, openJobs[0], PRUpdate{Number: 77, State: jobs.PRMerged, At: now.Add(time.Minute)})
			if err != nil || !same || updated.State != jobs.Done {
				t.Fatalf("SetPRState = (%+v, %v, %v)", updated, same, err)
			}
			assertCheckpointExists(t, store, claim.Run.ID, false)
		})
	})
}

func TestRetentionPrunesBlobsAndKeepsActiveJobs(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	now := base
	store.SetClock(func() time.Time { return now })

	populateRunBlobs := func(t *testing.T, key string, runStatus runs.State, jobState jobs.State, withCheckpoint bool, gate *jobs.Gate) (Job, string) {
		t.Helper()
		job := createJob(t, store, key)
		if _, err := store.QueueRun(ctx, job.ID, "claude", nil, 0); err != nil {
			t.Fatalf("QueueRun(%s): %v", key, err)
		}
		claim, err := store.ClaimRun(ctx, "runner-1", []string{"claude"}, now.Add(time.Hour), func(_ runstore.Run, cand Job) bool {
			return cand.ID == job.ID
		}, nil)
		if err != nil || claim == nil {
			t.Fatalf("ClaimRun(%s) = (%+v, %v)", key, claim, err)
		}
		if _, err := store.runs.IngestEvents(ctx, claim.Run.ID, []json.RawMessage{
			json.RawMessage(`{"sequence":1,"time":"2026-10-01T12:00:01Z","type":"step.started","message":"name=work"}`),
			json.RawMessage(`{"sequence":2,"time":"2026-10-01T12:00:02Z","type":"step.finished","message":"name=work"}`),
		}); err != nil {
			t.Fatalf("IngestRunEvents: %v", err)
		}
		var cp *runnerv1.Checkpoint
		if withCheckpoint {
			cp = testCheckpoint("work")
		}
		tokens := int64(500)
		cost := 0.25
		// A runner cannot report a lost runner: it stops, and the job decides it was lost.
		reportStatus, ended := runStatus, endedAs(jobs.Failed)
		if runStatus == runs.Interrupted {
			reportStatus = runs.Cancelled
		}
		switch jobState {
		case jobs.Done, jobs.Failed, jobs.Working:
			ended = endedAs(jobState)
		case jobs.PRReady:
			ended = endedAsPR(jobState, 10)
		case jobs.Waiting:
			ended = endedAs(jobs.Waiting)
			ended.Gate = &jobs.Pause{Step: gate.Step, Message: gate.Message}
		case jobs.Cancelled:
			ended = endedAs(jobs.Failed)
			// Cancelling the job stops its running run, which then ends cancelled.
			if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
				t.Fatalf("Cancel(%s): %v", key, err)
			}
		}
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{
			RunID:      claim.Run.ID,
			Status:     reportStatus,
			FailedStep: "work",
			Tokens:     &tokens,
			Cost:       &cost,
			Patch:      []byte("diff --git a/x b/x\n"),
			Checkpoint: cp,
			Stages: []runnerv1.StageResult{
				{Name: "work", Kind: "step", State: string(runStatus), DurationMillis: 250, Tokens: &tokens, Cost: &cost},
			},
		}, ended, nil, nil); err != nil {
			t.Fatalf("CompleteRun(%s): %v", key, err)
		}
		return job, claim.Run.ID
	}

	// Day 0: create aged jobs in every state.
	// 1. Old done job (>30d at day 31). Also insert a legacy pre-existing checkpoint row
	// directly to simulate checkpoints left over before immediate cleanup shipped.
	oldDone, oldDoneRun := populateRunBlobs(t, "old-done", runs.Succeeded, jobs.Done, false, nil)
	if _, err := store.q().ExecContext(ctx, `INSERT INTO run_checkpoints(run,failed_step,head_sha,base_ref,base_sha,patch,worktree,control_files) VALUES(?,?,?,?,?,?,?,?)`,
		oldDoneRun, "work", "abc", "main", "base", []byte("legacy-cp"), []byte(nil), ""); err != nil {
		t.Fatalf("insert legacy checkpoint: %v", err)
	}

	// 2. Old cancelled job (>30d at day 31).
	oldCancelled, oldCancelledRun := populateRunBlobs(t, "old-cancelled", runs.Failed, jobs.Cancelled, false, nil)

	// 3. Old failed job with checkpoint (>30d at day 31; checkpoint >7d at day 10).
	oldFailed, oldFailedRun := populateRunBlobs(t, "old-failed", runs.Failed, jobs.Failed, true, nil)

	// 4. Active waiting gate job (>30d at day 31) - MUST NEVER BE PRUNED.
	waitingSince := now
	_, oldWaitingRun := populateRunBlobs(t, "old-waiting", runs.Waiting, jobs.Waiting, true, &jobs.Gate{
		Step:         "approve-spec",
		Message:      "Approve?",
		WaitingSince: &waitingSince,
	})

	// 5. Active pr_ready job (>30d at day 31) - MUST NEVER BE PRUNED.
	_, oldPRReadyRun := populateRunBlobs(t, "old-pr-ready", runs.Succeeded, jobs.PRReady, false, nil)

	// 6. Active working job with an old finished run + active queued run (>30d) - MUST NEVER BE PRUNED.
	oldWorking, oldWorkingRun := populateRunBlobs(t, "old-working", runs.Interrupted, jobs.Working, true, nil)
	if _, err := store.QueueRun(ctx, oldWorking.ID, "claude", nil, 0); err != nil {
		t.Fatalf("QueueRun active working: %v", err)
	}

	// Day 20: create a mid-age failed job (11 days old at day 31 -> checkpoint >7d, blobs <30d).
	now = base.Add(20 * 24 * time.Hour)
	_, midFailedRun := populateRunBlobs(t, "mid-failed", runs.Failed, jobs.Failed, true, nil)

	// Day 28: create a recent failed job (3 days old at day 31 -> checkpoint <7d, blobs <30d).
	now = base.Add(28 * 24 * time.Hour)
	_, recentFailedRun := populateRunBlobs(t, "recent-failed", runs.Failed, jobs.Failed, true, nil)

	// Advance to Day 31 and run ApplyRetention with default policy (30d blobs, 7d checkpoints).
	now = base.Add(31 * 24 * time.Hour)
	res, err := store.ApplyRetention(ctx, Retention{})
	if err != nil {
		t.Fatalf("ApplyRetention: %v", err)
	}

	// Expect:
	// - Events pruned for oldDoneRun (2), oldCancelledRun (2), oldFailedRun (2) = 6
	// - Patches pruned for oldDoneRun (1), oldCancelledRun (1), oldFailedRun (1) = 3
	// - Progress pruned for oldDoneRun (1), oldCancelledRun (1), oldFailedRun (1) = 3
	// - Checkpoints pruned for oldDoneRun (1 legacy), oldFailedRun (1), midFailedRun (1) = 3
	if res.ActivityEvents != 6 || res.Patches != 3 || res.Progress != 3 || res.Checkpoints != 3 {
		t.Fatalf("Expired = %+v, want {ActivityEvents:6 Patches:3 Progress:3 Checkpoints:3}", res)
	}

	countRow := func(table, runID string) int {
		t.Helper()
		var n int
		if err := store.q().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE run=?`, runID).Scan(&n); err != nil {
			t.Fatalf("count %s(%s): %v", table, runID, err)
		}
		return n
	}

	// Pruned aged terminal runs have 0 blobs, while jobs, runs, and run_stages remain intact.
	for _, runID := range []string{oldDoneRun, oldCancelledRun, oldFailedRun} {
		for _, table := range []string{"run_activity_events", "run_patches", "run_progress", "run_checkpoints"} {
			if n := countRow(table, runID); n != 0 {
				t.Fatalf("%s for pruned run %s = %d, want 0", table, runID, n)
			}
		}
		if n := countRow("run_stages", runID); n != 1 {
			t.Fatalf("run_stages for pruned run %s = %d, want 1 (must remain intact)", runID, n)
		}
	}
	for _, jobID := range []string{oldDone.ID, oldCancelled.ID, oldFailed.ID} {
		if _, err := store.Job(ctx, jobID); err != nil {
			t.Fatalf("job %s missing after prune: %v", jobID, err)
		}
		runs, err := store.runs.ForJob(ctx, jobID)
		if err != nil || len(runs) != 1 || len(runs[0].Stages) != 1 {
			t.Fatalf("Runs(%s) = (%+v, %v), want 1 run with 1 stage", jobID, runs, err)
		}
	}

	// Mid-age failed run (11d): checkpoint pruned (>7d), events/patch/progress preserved (<30d).
	if n := countRow("run_checkpoints", midFailedRun); n != 0 {
		t.Fatalf("midFailedRun checkpoint = %d, want 0", n)
	}
	if n := countRow("run_activity_events", midFailedRun); n != 2 {
		t.Fatalf("midFailedRun events = %d, want 2", n)
	}
	if n := countRow("run_patches", midFailedRun); n != 1 {
		t.Fatalf("midFailedRun patch = %d, want 1", n)
	}
	if n := countRow("run_progress", midFailedRun); n != 1 {
		t.Fatalf("midFailedRun progress = %d, want 1", n)
	}

	// Recent failed run (3d): everything preserved.
	if n := countRow("run_checkpoints", recentFailedRun); n != 1 {
		t.Fatalf("recentFailedRun checkpoint = %d, want 1", n)
	}
	if n := countRow("run_activity_events", recentFailedRun); n != 2 {
		t.Fatalf("recentFailedRun events = %d, want 2", n)
	}

	// Active jobs (waiting, pr_ready, working) >30d: EVERYTHING preserved.
	for _, tc := range []struct {
		name           string
		runID          string
		wantCheckpoint int
	}{
		{"waiting", oldWaitingRun, 1},
		{"pr_ready", oldPRReadyRun, 0},
		{"working", oldWorkingRun, 1},
	} {
		if n := countRow("run_activity_events", tc.runID); n != 2 {
			t.Fatalf("active %s run events = %d, want 2", tc.name, n)
		}
		if n := countRow("run_patches", tc.runID); n != 1 {
			t.Fatalf("active %s run patch = %d, want 1", tc.name, n)
		}
		if n := countRow("run_progress", tc.runID); n != 1 {
			t.Fatalf("active %s run progress = %d, want 1", tc.name, n)
		}
		if n := countRow("run_checkpoints", tc.runID); n != tc.wantCheckpoint {
			t.Fatalf("active %s run checkpoint = %d, want %d", tc.name, n, tc.wantCheckpoint)
		}
	}

	// Dashboard metrics (Usage & Stats) remain intact over the pruned period.
	usage, err := store.runs.Usage(ctx, 60)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	var totalRuns int
	var totalTokens int64
	for _, day := range usage.Days {
		totalRuns += day.Succeeded + day.Failed + day.Cancelled
		totalTokens += day.Tokens
	}
	if totalRuns < 7 || totalTokens < 4000 {
		t.Fatalf("Usage totals after prune = (runs=%d, tokens=%d), expected historical totals intact", totalRuns, totalTokens)
	}
	since := now.AddDate(0, 0, -60)
	created, err := store.MovedSince(ctx, since, "")
	if err != nil {
		t.Fatalf("MovedSince: %v", err)
	}
	ended, err := store.runs.Ended(ctx, since)
	if err != nil {
		t.Fatalf("Ended: %v", err)
	}
	if len(created) != 8 || len(ended) < 7 {
		t.Fatalf("after prune: %d jobs and %d ended runs, expected historical counts intact", len(created), len(ended))
	}

	// Running prune again immediately is a no-op.
	res2, err := store.ApplyRetention(ctx, Retention{})
	if err != nil || res2.Total() != 0 {
		t.Fatalf("second ApplyRetention = (%+v, %v), want zero", res2, err)
	}

	// Custom shorter TTL prunes recentFailedRun too.
	res3, err := store.ApplyRetention(ctx, Retention{
		Blobs:       2 * 24 * time.Hour,
		Checkpoints: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("ApplyRetention(custom): %v", err)
	}
	if res3.ActivityEvents != 4 || res3.Patches != 2 || res3.Progress != 2 || res3.Checkpoints != 1 {
		t.Fatalf("custom Expired = %+v, want {ActivityEvents:4 Patches:2 Progress:2 Checkpoints:1}", res3)
	}
	// Even with aggressive TTL, active waiting/pr_ready/working runs remain untouched.
	if n := countRow("run_checkpoints", oldWaitingRun); n != 1 {
		t.Fatalf("active waiting checkpoint pruned under custom TTL")
	}
	if n := countRow("run_activity_events", oldPRReadyRun); n != 2 {
		t.Fatalf("active pr_ready events pruned under custom TTL")
	}
}

func TestRetentionEmptiesOldSnapshotsButEachJobsNewest(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	now := base
	store.SetClock(func() time.Time { return now })
	ended := func(key string, end jobs.RunEnded) Job {
		t.Helper()
		job := createJob(t, store, key)
		claim := claimRun(t, store, job)
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: claim.Run.ID, Status: end.Status}, end, nil, nil); err != nil {
			t.Fatal(err)
		}
		return job
	}
	finished := ended("finished", endedAs(jobs.Done))
	inReview := ended("in-review", endedAsPR(jobs.PRReady, 7))
	now = base.Add(20 * 24 * time.Hour)
	recent := ended("recent", endedAs(jobs.Done))
	logs := map[string][]sqlitedb.JobEvent{}
	for _, job := range []Job{finished, inReview, recent} {
		events, err := store.pool.ListJobEvents(ctx, job.ID)
		if err != nil || len(events) < 3 {
			t.Fatalf("log of %s = (%d events, %v)", job.ID, len(events), err)
		}
		logs[job.ID] = events
	}

	now = base.Add(31 * 24 * time.Hour)
	expired, err := store.ApplyRetention(ctx, Retention{})
	if want := int64(len(logs[finished.ID]) - 1); err != nil || expired.Snapshots != want {
		t.Fatalf("ApplyRetention = (%+v, %v), want %d snapshots emptied", expired, err, want)
	}
	// The finished job keeps every fact of its log, gapless, and the snapshot of
	// its newest event only.
	got, err := store.pool.ListJobEvents(ctx, finished.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(logs[finished.ID])
	for i := range want[:len(want)-1] {
		want[i].Job = ""
	}
	if !slices.Equal(got, want) {
		t.Fatalf("finished job's log = %+v\nwant %+v", got, want)
	}
	// The job in review is protected, and the recent job is younger than the window.
	for _, job := range []Job{inReview, recent} {
		if got, err := store.pool.ListJobEvents(ctx, job.ID); err != nil || !slices.Equal(got, logs[job.ID]) {
			t.Fatalf("log of %s changed: %v", job.ID, err)
		}
	}
	if rebuilt, err := store.RebuildProjections(ctx); err != nil || rebuilt != (Rebuilt{Jobs: 3}) {
		t.Fatalf("RebuildProjections = (%+v, %v), want every job to project as it stands", rebuilt, err)
	}
	if again, err := store.ApplyRetention(ctx, Retention{}); err != nil || again.Snapshots != 0 {
		t.Fatalf("second ApplyRetention = (%+v, %v), want no snapshot left to empty", again, err)
	}
}
