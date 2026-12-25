package jobstore

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
)

func pauseAtGate(t *testing.T, store *Store, job record.Job, gate jobs.Gate, remainingMS *int64, withCheckpoint bool) (record.Job, record.Run) {
	t.Helper()
	run, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatalf("QueueRun: %v", err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(time.Hour), func(_ record.Run, cand record.Job) bool {
		return cand.ID == job.ID
	}, nil)
	if err != nil || claim == nil || claim.Run.ID != run.ID {
		t.Fatalf("ClaimRun = (%+v, %v)", claim, err)
	}
	var cp *runnerv1.Checkpoint
	if withCheckpoint {
		cp = &runnerv1.Checkpoint{
			FailedStep:   gate.Step,
			HeadSHA:      "deadbeef",
			BaseRef:      "origin/main",
			Patch:        []byte("patch"),
			Worktree:     []byte("wt"),
			ControlFiles: map[string]string{"spec.md": "the spec"},
		}
	}
	pause := jobs.Pause{Step: gate.Step, Message: gate.Message, Details: gate.Details}
	if gate.TimeoutAt != nil {
		pause.Timeout = gate.TimeoutAt.Sub(store.now())
	}
	updated, transitioned, err := store.CompleteRun(t.Context(), record.Completion{
		RunID:      run.ID,
		Status:     runs.Waiting,
		Checkpoint: cp,
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: string(runs.Succeeded)},
			{Name: gate.Step, Kind: "gate", State: string(runs.Waiting)},
		},
	}, jobs.Ending{Gate: &pause, TimeoutLeft: remainingMS}, nil, nil)
	if err != nil || !transitioned {
		t.Fatalf("CompleteRun(runs.Waiting) = (%+v, %v, %v)", updated, transitioned, err)
	}
	return updated, run
}

func TestGatePersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store := New(db)
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	job := createJob(t, store, "api:gate-reopen")
	timeoutAt := now.Add(24 * time.Hour)
	remaining := int64(45 * time.Minute / time.Millisecond)
	paused, run := pauseAtGate(t, store, job, jobs.Gate{
		Step:      "approve-spec",
		Message:   "Build this spec?",
		Details:   "# Spec\nDetails here",
		TimeoutAt: &timeoutAt,
	}, &remaining, true)

	if paused.State != jobs.Waiting || paused.Gate == nil {
		t.Fatalf("paused = %+v", paused)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopenedDB, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedDB.Close()
	reopened := New(reopenedDB)

	got, err := reopened.Job(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != jobs.Waiting {
		t.Fatalf("state = %q, want %q", got.State, jobs.Waiting)
	}
	if got.Gate == nil || got.Gate.Step != "approve-spec" || got.Gate.Message != "Build this spec?" || got.Gate.Details != "# Spec\nDetails here" {
		t.Fatalf("gate = %+v", got.Gate)
	}
	if got.Gate.WaitingSince == nil || !got.Gate.WaitingSince.Equal(now) {
		t.Fatalf("waiting_since = %v, want %v", got.Gate.WaitingSince, now)
	}
	if got.Gate.TimeoutAt == nil || !got.Gate.TimeoutAt.Equal(timeoutAt) {
		t.Fatalf("timeout_at = %v, want %v", got.Gate.TimeoutAt, timeoutAt)
	}
	if got.RemainingTimeoutMillis == nil || *got.RemainingTimeoutMillis != remaining {
		t.Fatalf("remaining_timeout_ms = %v, want %d", got.RemainingTimeoutMillis, remaining)
	}
	cpRunID, cp, err := reopened.LatestCheckpoint(t.Context(), job.ID)
	if err != nil || cpRunID != run.ID || cp == nil || cp.HeadSHA != "deadbeef" {
		t.Fatalf("LatestCheckpoint = (%q, %+v, %v)", cpRunID, cp, err)
	}
}

func TestApproveGateResumesWithCheckpointAndResetsRetries(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	job := createJob(t, store, "api:approve")

	if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "ok", NextStep: "implement"}); !errors.Is(err, jobs.ErrNotWaiting) {
		t.Fatalf("ApproveGate while working = %v, want jobs.ErrNotWaiting", err)
	}

	claim0 := claimRun(t, store, job)
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: claim0.Run.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Working).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}

	timeoutAt := now.Add(72 * time.Hour)
	remaining := int64(30 * time.Minute / time.Millisecond)
	_, gateRun := pauseAtGate(t, store, job, jobs.Gate{
		Step:      "approve-spec",
		Message:   "Build this spec?",
		Details:   "spec body",
		TimeoutAt: &timeoutAt,
	}, &remaining, true)

	if waiting, err := store.Job(ctx, job.ID); err != nil || waiting.Retried[jobs.RunnerLost] != 1 {
		t.Fatalf("retries before approve = %v, err = %v; want one after a lost runner", waiting.Retried, err)
	}

	if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "ship it", NextStep: "   "}); !errors.Is(err, record.ErrInvalidResumeStep) {
		t.Fatalf("ApproveGate empty nextStep = %v, want ErrInvalidResumeStep", err)
	}

	now = now.Add(5 * time.Minute)
	approved, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "ship it", NextStep: "implement"})
	if err != nil {
		t.Fatalf("ApproveGate: %v", err)
	}
	if approved.State != jobs.Working {
		t.Fatalf("state = %q, want %q", approved.State, jobs.Working)
	}
	if approved.Gate == nil {
		t.Fatal("expected decision history in Gate, got nil")
	}
	if approved.Gate.Step != "" || approved.Gate.Message != "" || approved.Gate.Details != "" || approved.Gate.WaitingSince != nil || approved.Gate.TimeoutAt != nil {
		t.Fatalf("active wait fields not cleared: %+v", approved.Gate)
	}
	if approved.Gate.DecidedBy != "alice" || approved.Gate.Decision != jobs.Approved || approved.Gate.Reason != "ship it" || approved.Gate.DecidedAt == nil || !approved.Gate.DecidedAt.Equal(now) {
		t.Fatalf("decision history = %+v", approved.Gate)
	}
	if approved.RemainingTimeoutMillis == nil || *approved.RemainingTimeoutMillis != remaining {
		t.Fatalf("remaining_timeout_ms = %v, want %d", approved.RemainingTimeoutMillis, remaining)
	}

	if approved.Retried != (jobs.Retries{}) {
		t.Fatalf("retries after approve = %v, want none", approved.Retried)
	}
	entries, err := store.Entries(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1]
	if last.Kind != record.EntryComment || last.Author != "alice" || last.Body != `Approved gate "approve-spec": ship it` {
		t.Fatalf("last entry = %+v", last)
	}

	nextRun, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if nextRun.ResumeFromStep != "implement" || nextRun.CheckpointRunID != gateRun.ID {
		t.Fatalf("nextRun = %+v, want resume implement/%s", nextRun, gateRun.ID)
	}
}

func TestApproveGateRequiresCheckpoint(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	job := createJob(t, store, "api:approve-no-cp")
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Build?"}, nil, false)

	if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", NextStep: "implement"}); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("ApproveGate without checkpoint = %v, want jobs.ErrNoCheckpoint", err)
	}
	got := reload(t, store, job.ID)
	if got.State != jobs.Waiting {
		t.Fatalf("job state changed on failed ApproveGate: %q", got.State)
	}
}

func TestAnApprovalOfAnEarlierGateIsStale(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	job := createJob(t, store, "api:stale-approval")
	_, first := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec"}, nil, true)
	if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", NextStep: "implement", CheckpointRun: first.ID}); err != nil {
		t.Fatal(err)
	}
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve-prod"}, nil, true)

	if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "bob", NextStep: "implement", CheckpointRun: first.ID}); !errors.Is(err, jobs.ErrStale) {
		t.Fatalf("approve the second gate with the run of the first = %v, want %v", err, jobs.ErrStale)
	}
}

func TestSendBackGateResumesBeforeTheGateFromItsCheckpoint(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	job := createJob(t, store, "api:send-back")
	back := jobs.GateSentBack{By: "alice", Message: "Use the helper.", ToStep: "implement", Comments: []jobs.LineComment{{Path: "main.go", Line: 3, Code: "x := 1", Body: "Rename it."}}}
	if _, err := store.SendBackGate(ctx, job.ID, back); !errors.Is(err, jobs.ErrNotWaiting) {
		t.Fatalf("SendBackGate while working = %v, want jobs.ErrNotWaiting", err)
	}
	remaining := int64(60_000)
	_, first := pauseAtGate(t, store, job, jobs.Gate{Step: "approve", Message: "Ship it?"}, &remaining, true)

	back.CheckpointRun = "run_read_before"
	if _, err := store.SendBackGate(ctx, job.ID, back); !errors.Is(err, jobs.ErrStale) {
		t.Fatalf("SendBackGate for another run's change = %v, want jobs.ErrStale", err)
	}
	back.CheckpointRun = first.ID
	sent, err := store.SendBackGate(ctx, job.ID, back)
	if err != nil {
		t.Fatal(err)
	}
	if sent.State != jobs.Working || sent.Gate.Decision != jobs.SentBack || sent.Gate.DecidedBy != "alice" || sent.RemainingTimeoutMillis != nil {
		t.Fatalf("sent back = %+v, gate %+v", sent.Job, sent.Gate)
	}
	entries, err := store.Entries(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1]
	if last.Kind != record.EntryComment || last.Author != "alice" || last.Body != back.Text("approve") {
		t.Fatalf("last entry = %+v", last)
	}

	_, second := pauseAtGate(t, store, job, jobs.Gate{Step: "approve", Message: "Ship it?"}, nil, true)
	resumed, err := store.Run(ctx, second.ID)
	if err != nil || resumed.ResumeFromStep != "implement" || resumed.CheckpointRunID != first.ID {
		t.Fatalf("the run after the gate = %+v, %v; want it to resume at implement from %s", resumed, err, first.ID)
	}
	if run, _, err := store.LatestCheckpoint(ctx, job.ID); err != nil || run != second.ID {
		t.Fatalf("the gate's checkpoint is of run %s, %v; want %s", run, err, second.ID)
	}
}

func TestSendBackGateRequiresCheckpoint(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:send-back-no-cp")
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve", Message: "Ship it?"}, nil, false)
	if _, err := store.SendBackGate(t.Context(), job.ID, jobs.GateSentBack{By: "alice", ToStep: "implement"}); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("SendBackGate with no checkpoint = %v, want jobs.ErrNoCheckpoint", err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Waiting {
		t.Fatalf("state = %q after a refusal, want waiting", got.State)
	}
}

func TestDenyGateTransitionsToCancelledWithDecisionHistory(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 11, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	t.Run("with reason", func(t *testing.T) {
		job := createJob(t, store, "api:deny-reason")
		if _, err := store.DenyGate(ctx, job.ID, "alice", "nope"); !errors.Is(err, jobs.ErrNotWaiting) {
			t.Fatalf("DenyGate while working = %v, want jobs.ErrNotWaiting", err)
		}
		remaining := int64(60_000)
		pauseAtGate(t, store, job, jobs.Gate{Step: "approve-prod", Message: "Promote?"}, &remaining, true)

		now = now.Add(time.Minute)
		denied, err := store.DenyGate(ctx, job.ID, "alice", "metrics look bad")
		if err != nil {
			t.Fatalf("DenyGate: %v", err)
		}
		if denied.State != jobs.Cancelled {
			t.Fatalf("state = %q, want %q", denied.State, jobs.Cancelled)
		}
		if denied.RemainingTimeoutMillis != nil {
			t.Fatalf("remaining_timeout_ms = %v, want nil", denied.RemainingTimeoutMillis)
		}
		if denied.Gate == nil || denied.Gate.Step != "" || denied.Gate.WaitingSince != nil || denied.Gate.TimeoutAt != nil {
			t.Fatalf("active wait fields not cleared: %+v", denied.Gate)
		}
		if denied.Gate.DecidedBy != "alice" || denied.Gate.Decision != jobs.Denied || denied.Gate.Reason != "metrics look bad" || denied.Gate.DecidedAt == nil || !denied.Gate.DecidedAt.Equal(now) {
			t.Fatalf("decision history = %+v", denied.Gate)
		}
		msg, err := store.LatestMessage(ctx, job.ID)
		if err != nil || msg != "Denied by alice: metrics look bad" {
			t.Fatalf("LatestMessage = (%q, %v)", msg, err)
		}
	})

	t.Run("without reason", func(t *testing.T) {
		job := createJob(t, store, "api:deny-no-reason")
		pauseAtGate(t, store, job, jobs.Gate{Step: "approve-prod", Message: "Promote?"}, nil, true)

		denied, err := store.DenyGate(ctx, job.ID, "bob", "")
		if err != nil {
			t.Fatalf("DenyGate: %v", err)
		}
		if denied.State != jobs.Cancelled || denied.Gate == nil || denied.Gate.Decision != jobs.Denied || denied.Gate.DecidedBy != "bob" || denied.Gate.Reason != "" {
			t.Fatalf("denied = %+v", denied)
		}
		msg, err := store.LatestMessage(ctx, job.ID)
		if err != nil || msg != "Denied by bob." {
			t.Fatalf("LatestMessage = (%q, %v)", msg, err)
		}
	})
}

func TestCancelAndGuardsWhileWaiting(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	job := createJob(t, store, "api:guards-waiting")
	timeoutAt := now.Add(time.Hour)
	remaining := int64(120_000)
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Build?", TimeoutAt: &timeoutAt}, &remaining, true)

	if _, err := store.Rerun(ctx, job.ID, "alice", ""); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("Rerun while waiting = %v, want jobs.ErrStillWorking", err)
	}
	if _, err := store.RerunFromStep(ctx, job.ID, "alice", "", "implement"); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("RerunFromStep while waiting = %v, want jobs.ErrStillWorking", err)
	}
	if replied, err := store.Reply(ctx, job.ID, "alice", "", []jobs.Comment{{Body: "hello"}}); err != nil || replied.State != jobs.Waiting || !replied.Replied {
		t.Fatalf("Reply while waiting = (%+v, %v), want waiting with the reply waiting", replied.Job, err)
	}
	if err := store.DeleteJob(ctx, job.ID); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("DeleteJob while waiting = %v, want jobs.ErrStillWorking", err)
	}

	cancelled, err := store.Cancel(ctx, job.ID, "carol")
	if err != nil {
		t.Fatalf("Cancel while waiting: %v", err)
	}
	if cancelled.State != jobs.Cancelled {
		t.Fatalf("state = %q, want %q", cancelled.State, jobs.Cancelled)
	}
	if cancelled.Gate != nil {
		t.Fatalf("expected nil Gate after cancel, got %+v", cancelled.Gate)
	}
	if cancelled.RemainingTimeoutMillis != nil {
		t.Fatalf("remaining_timeout_ms = %v, want nil", cancelled.RemainingTimeoutMillis)
	}
	msg, err := store.LatestMessage(ctx, job.ID)
	if err != nil || msg != "Cancelled by carol" {
		t.Fatalf("LatestMessage = (%q, %v)", msg, err)
	}
}

func TestWaitingIncludedInActiveUniqueIndexes(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	t.Run("issue", func(t *testing.T) {
		req1 := request("gh:issue:1")
		req1.IssueNumber = 42
		first, created, err := store.CreateJob(ctx, req1)
		if err != nil || !created {
			t.Fatalf("create first = (%+v, %v, %v)", first, created, err)
		}
		pauseAtGate(t, store, first, jobs.Gate{Step: "approve", Message: "Go?"}, nil, true)

		req2 := request("gh:issue:2")
		req2.IssueNumber = 42
		dup, created, err := store.CreateJob(ctx, req2)
		if err != nil || created || dup.ID != first.ID {
			t.Fatalf("second job for waiting issue = (%+v, %v, %v), want existing %s", dup, created, err, first.ID)
		}
		active, err := store.ActiveJobFor(ctx, "owner/repo", 42)
		if err != nil || active.ID != first.ID {
			t.Fatalf("ActiveJobFor waiting issue = (%+v, %v)", active, err)
		}
	})

	t.Run("schedule", func(t *testing.T) {
		req1 := request("sched:1")
		req1.Source = "schedule:deploy"
		first, created, err := store.CreateJob(ctx, req1)
		if err != nil || !created {
			t.Fatalf("create first = (%+v, %v, %v)", first, created, err)
		}
		// A schedule's job never waits for a person without a timeout.
		timeoutAt := store.now().Add(time.Hour)
		pauseAtGate(t, store, first, jobs.Gate{Step: "approve", Message: "Deploy?", TimeoutAt: &timeoutAt}, nil, true)

		req2 := request("sched:2")
		req2.Source = "schedule:deploy"
		dup, created, err := store.CreateJob(ctx, req2)
		if err != nil || created || dup.ID != first.ID {
			t.Fatalf("second job for waiting schedule = (%+v, %v, %v), want existing %s", dup, created, err, first.ID)
		}

		prReq := request("sched:pr")
		prReq.Source = "schedule:deploy-pr"
		prJob, _, err := store.CreateJob(ctx, prReq)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.apply(ctx, prJob.ID, jobstest.EndedAsPR(jobs.PRReady, 9)); err != nil {
			t.Fatal(err)
		}
		waitingReq := request("sched:waiting")
		waitingReq.Source = "schedule:deploy-pr"
		waitingJob, created, err := store.CreateJob(ctx, waitingReq)
		if err != nil || !created {
			t.Fatalf("create waiting schedule job = (%+v, %v, %v)", waitingJob, created, err)
		}
		pauseAtGate(t, store, waitingJob, jobs.Gate{Step: "approve", Message: "Deploy?", TimeoutAt: &timeoutAt}, nil, true)

		if _, err := store.Reply(ctx, prJob.ID, "alice", "", []jobs.Comment{{Body: "Follow up", Key: "sched:pr:comment"}}); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("Reply while another schedule job is waiting = %v, want jobs.ErrStillWorking", err)
		}
	})
}

func TestExpireGateTimesOutOneJobOnceItsGatePassed(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return t0 })
	job := createJob(t, store, "api:expire-one")
	other := createJob(t, store, "api:expire-other")
	noTimeout := createJob(t, store, "api:expire-none")
	deadline := t0.Add(24 * time.Hour)
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve", Message: "Go?", TimeoutAt: &deadline}, nil, true)
	pauseAtGate(t, store, other, jobs.Gate{Step: "approve", Message: "Go?", TimeoutAt: &deadline}, nil, true)
	pauseAtGate(t, store, noTimeout, jobs.Gate{Step: "approve", Message: "Go?"}, nil, true)

	if got, applied, err := store.ExpireGate(ctx, job.ID, deadline.Add(-time.Second)); err != nil || applied || got.State != jobs.Waiting {
		t.Fatalf("before the deadline: job = %+v, applied = %v, err = %v", got, applied, err)
	}
	got, applied, err := store.ExpireGate(ctx, job.ID, deadline)
	if err != nil || !applied || got.State != jobs.Cancelled {
		t.Fatalf("at the deadline: job = %+v, applied = %v, err = %v", got, applied, err)
	}
	if got.Gate == nil || got.Gate.Decision != jobs.TimedOut || got.Gate.DecidedAt == nil || !got.Gate.DecidedAt.Equal(deadline) || got.Gate.WaitingSince != nil || got.Gate.TimeoutAt != nil {
		t.Fatalf("timed-out gate = %+v", got.Gate)
	}
	if msg, err := store.LatestMessage(ctx, job.ID); err != nil || msg != "Gate timed out after 24h." {
		t.Fatalf("LatestMessage = (%q, %v), want %q", msg, err, "Gate timed out after 24h.")
	}
	if _, applied, err := store.ExpireGate(ctx, job.ID, deadline); err != nil || applied {
		t.Fatalf("again: applied = %v, err = %v", applied, err)
	}
	if reload(t, store, other.ID).State != jobs.Waiting {
		t.Fatal("the other job's gate timed out too")
	}
	if got, applied, err := store.ExpireGate(ctx, noTimeout.ID, deadline.Add(time.Hour)); err != nil || applied || got.State != jobs.Waiting {
		t.Fatalf("a gate with no timeout: job = %+v, applied = %v, err = %v", got, applied, err)
	}
}

func TestConcurrentApproveAndExpireSingleWinner(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return t0 })

	job := createJob(t, store, "api:gate-race")
	tExp := t0.Add(time.Hour)
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve", Message: "Go?", TimeoutAt: &tExp}, nil, true)

	var approvedCount atomic.Int32
	var expiredCount atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, 4)

	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "go", NextStep: "implement"})
		if err == nil {
			approvedCount.Add(1)
		} else if !errors.Is(err, jobs.ErrNotWaiting) {
			errCh <- fmt.Errorf("ApproveGate: %w", err)
		}
	}()
	go func() {
		defer wg.Done()
		_, applied, err := store.ExpireGate(ctx, job.ID, tExp)
		if err != nil {
			errCh <- fmt.Errorf("ExpireGate: %w", err)
			return
		}
		if applied {
			expiredCount.Add(1)
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if approvedCount.Load()+expiredCount.Load() != 1 {
		t.Fatalf("approved=%d expired=%d, want exactly one winner", approvedCount.Load(), expiredCount.Load())
	}
}

func finishJob(t *testing.T, store *Store, job record.Job, status runs.State, state jobs.State) {
	t.Helper()
	claim := claimRun(t, store, job)
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: status}, jobstest.EndedAs(state).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWaitingJobCountsOnTheBoard(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	succeeded := createJob(t, store, "api:board-ok")
	finishJob(t, store, succeeded, runs.Succeeded, jobs.Done)

	waiting := createJob(t, store, "api:board-wait")
	pauseAtGate(t, store, waiting, jobs.Gate{Step: "approve", Message: "Go?"}, nil, true)

	failed := createJob(t, store, "api:board-fail")
	finishJob(t, store, failed, runs.Failed, jobs.Failed)

	_ = createJob(t, store, "api:board-active")

	page, err := store.ListBoardJobs(ctx, record.JobFilter{}, jobs.EveryRepo(), 1)
	if err != nil {
		t.Fatal(err)
	}
	wantCounts := record.FilterCounts{Queued: 1, Waiting: 1, Done: 1, Failed: 1, NeedsPerson: 1}
	if page.Counts != wantCounts {
		t.Fatalf("board counts = %+v, want %+v", page.Counts, wantCounts)
	}
	if page.DoneTotal == nil || *page.DoneTotal != 2 {
		t.Fatalf("DoneTotal = %v, want 2", page.DoneTotal)
	}
	foundWaiting := false
	for _, tk := range page.Jobs {
		if tk.ID == waiting.ID {
			foundWaiting = true
		}
	}
	if !foundWaiting {
		t.Fatalf("waiting job %s missing from ListBoardJobs: %+v", waiting.ID, page.Jobs)
	}
}

func TestCompleteRunRemainingTimeoutOnReturnToWorking(t *testing.T) {
	ctx := t.Context()

	t.Run("runs.Succeeded with a reply waiting clears remaining timeout and runs the job afresh", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		job := createJob(t, store, "api:gate-queued-input")
		remaining := (15 * time.Minute).Milliseconds()
		_, gateRun := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Build?"}, &remaining, true)

		now = now.Add(5 * time.Minute)
		if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "looks good", NextStep: "implement"}); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}

		resumedRun, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatalf("QueueRun resumed: %v", err)
		}
		if resumedRun.ResumeFromStep != "implement" || resumedRun.CheckpointRunID != gateRun.ID {
			t.Fatalf("resumedRun = %+v, want resume implement/%s", resumedRun, gateRun.ID)
		}
		claim, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, now.Add(time.Hour), func(_ record.Run, cand record.Job) bool {
			return cand.ID == job.ID
		}, nil)
		if err != nil || claim == nil || claim.Run.ID != resumedRun.ID {
			t.Fatalf("ClaimRun resumed = (%+v, %v)", claim, err)
		}

		if _, err := store.Reply(ctx, job.ID, "bob", "", []jobs.Comment{{Body: "Please rename this helper"}}); err != nil {
			t.Fatalf("Reply: %v", err)
		}

		updated, transitioned, err := store.CompleteRun(ctx, record.Completion{
			RunID:  resumedRun.ID,
			Status: runs.Succeeded,
		}, jobstest.EndedAsPR(jobs.PRReady, 42).Ending, nil, nil)
		if err != nil || !transitioned {
			t.Fatalf("CompleteRun = (%+v, %v, %v)", updated, transitioned, err)
		}
		if updated.State != jobs.Working {
			t.Fatalf("state = %q, want %q", updated.State, jobs.Working)
		}
		if updated.RemainingTimeoutMillis != nil {
			t.Fatalf("RemainingTimeoutMillis = %d, want nil", *updated.RemainingTimeoutMillis)
		}
		if updated.Gate != nil {
			t.Fatalf("job = %+v, want no gate left, as a reply after the run would leave it", updated.Job)
		}

		followUp, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatalf("QueueRun follow-up: %v", err)
		}
		if followUp.ResumeFromStep != "" || followUp.CheckpointRunID != "" {
			t.Fatalf("followUp resume = (%q, %q), want empty", followUp.ResumeFromStep, followUp.CheckpointRunID)
		}
	})

	for _, status := range []runs.State{runs.Failed, runs.TimedOut} {
		t.Run(string(status)+" fails the job and clears remaining timeout", func(t *testing.T) {
			store := openStore(t)
			now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
			store.SetClock(func() time.Time { return now })

			job := createJob(t, store, "api:gate-terminal-"+string(status))
			remaining := (15 * time.Minute).Milliseconds()
			pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Build?"}, &remaining, true)

			if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "ok", NextStep: "implement"}); err != nil {
				t.Fatalf("ApproveGate: %v", err)
			}
			run, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
			if err != nil {
				t.Fatalf("QueueRun: %v", err)
			}
			if _, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, now.Add(time.Hour), func(_ record.Run, cand record.Job) bool {
				return cand.ID == job.ID
			}, nil); err != nil {
				t.Fatalf("ClaimRun: %v", err)
			}

			updated, transitioned, err := store.CompleteRun(ctx, record.Completion{
				RunID:  run.ID,
				Status: status,
			}, failedWith("Tests fail.").Ending, nil, nil)
			if err != nil || !transitioned {
				t.Fatalf("CompleteRun(%s) = (%+v, %v, %v)", status, updated, transitioned, err)
			}
			if updated.State != jobs.Failed {
				t.Fatalf("state = %q, want %q", updated.State, jobs.Failed)
			}
			if updated.RemainingTimeoutMillis != nil {
				t.Fatalf("RemainingTimeoutMillis = %d, want nil", *updated.RemainingTimeoutMillis)
			}
			if updated.ResumeFromStep != "" || updated.ResumeCheckpointRun != "" {
				t.Fatalf("resume = (%q, %q), want empty", updated.ResumeFromStep, updated.ResumeCheckpointRun)
			}
		})
	}

	t.Run("runs.Interrupted preserves remaining timeout and resume metadata", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		job := createJob(t, store, "api:gate-interrupted")
		remaining := (15 * time.Minute).Milliseconds()
		_, gateRun := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Build?"}, &remaining, true)

		if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "ok", NextStep: "implement"}); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}
		for i, reportStatus := range []runs.State{runs.Cancelled, runs.Cancelled} {
			run, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
			if err != nil {
				t.Fatalf("attempt %d QueueRun: %v", i, err)
			}
			if run.ResumeFromStep != "implement" || run.CheckpointRunID != gateRun.ID {
				t.Fatalf("attempt %d run resume = (%q, %q), want (implement, %s)", i, run.ResumeFromStep, run.CheckpointRunID, gateRun.ID)
			}
			if _, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, now.Add(time.Hour), func(_ record.Run, cand record.Job) bool {
				return cand.ID == job.ID
			}, nil); err != nil {
				t.Fatalf("attempt %d ClaimRun: %v", i, err)
			}
			updated, transitioned, err := store.CompleteRun(ctx, record.Completion{
				RunID:  run.ID,
				Status: reportStatus,
			}, jobstest.EndedAs(jobs.Working).Ending, nil, nil)
			if err != nil || !transitioned {
				t.Fatalf("attempt %d CompleteRun(%s) = (%+v, %v, %v)", i, reportStatus, updated, transitioned, err)
			}
			if updated.State != jobs.Working {
				t.Fatalf("attempt %d state = %q, want %q", i, updated.State, jobs.Working)
			}
			if updated.RemainingTimeoutMillis == nil || *updated.RemainingTimeoutMillis != remaining {
				t.Fatalf("attempt %d RemainingTimeoutMillis = %v, want %d", i, updated.RemainingTimeoutMillis, remaining)
			}
		}
		replacement, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatalf("replacement QueueRun: %v", err)
		}
		if replacement.ResumeFromStep != "implement" || replacement.CheckpointRunID != gateRun.ID {
			t.Fatalf("replacement resume = (%q, %q), want (implement, %s)", replacement.ResumeFromStep, replacement.CheckpointRunID, gateRun.ID)
		}
	})

	t.Run("runs.Waiting on resumed run updates remaining timeout", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		job := createJob(t, store, "api:gate-second-pause")
		remaining1 := (15 * time.Minute).Milliseconds()
		pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Spec?"}, &remaining1, true)

		if _, err := store.ApproveGate(ctx, job.ID, jobs.GateApproved{By: "alice", Reason: "ok", NextStep: "implement"}); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}
		remaining2 := (5 * time.Minute).Milliseconds()
		paused2, _ := pauseAtGate(t, store, job, jobs.Gate{Step: "approve-prod", Message: "Prod?"}, &remaining2, true)
		if paused2.State != jobs.Waiting {
			t.Fatalf("state = %q, want %q", paused2.State, jobs.Waiting)
		}
		if paused2.RemainingTimeoutMillis == nil || *paused2.RemainingTimeoutMillis != remaining2 {
			t.Fatalf("RemainingTimeoutMillis = %v, want %d", paused2.RemainingTimeoutMillis, remaining2)
		}
	})
}
