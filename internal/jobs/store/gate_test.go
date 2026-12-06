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
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func pauseAtGate(t *testing.T, store *Store, ticket Ticket, gate jobs.Gate, remainingMS *int64, withCheckpoint bool) (Ticket, runstore.Run) {
	t.Helper()
	run, err := store.QueueRun(t.Context(), ticket.ID, runnerv1.StepsHarness, nil)
	if err != nil {
		t.Fatalf("QueueRun: %v", err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(time.Hour), func(_ runstore.Run, cand Ticket) bool {
		return cand.ID == ticket.ID
	})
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
	updated, transitioned, err := store.CompleteRun(t.Context(), runstore.Completion{
		RunID:      run.ID,
		Status:     runs.Waiting,
		Checkpoint: cp,
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: string(runs.Succeeded)},
			{Name: gate.Step, Kind: "gate", State: string(runs.Waiting)},
		},
	}, jobs.RunEnded{Gate: &pause, Budget: remainingMS}, nil, nil)
	if err != nil || !transitioned {
		t.Fatalf("CompleteRun(runs.Waiting) = (%+v, %v, %v)", updated, transitioned, err)
	}
	return updated, run
}

func TestGatePersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tickets.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store := New(db, runstore.New(db))
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	ticket := createTicket(t, store, "api:gate-reopen")
	timeoutAt := now.Add(24 * time.Hour)
	remaining := int64(45 * time.Minute / time.Millisecond)
	paused, run := pauseAtGate(t, store, ticket, jobs.Gate{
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
	reopened := New(reopenedDB, runstore.New(reopenedDB))

	got, err := reopened.Ticket(t.Context(), ticket.ID)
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
	cpRunID, cp, err := reopened.LatestCheckpoint(t.Context(), ticket.ID)
	if err != nil || cpRunID != run.ID || cp == nil || cp.HeadSHA != "deadbeef" {
		t.Fatalf("LatestCheckpoint = (%q, %+v, %v)", cpRunID, cp, err)
	}
}

func TestApproveGateResumesWithCheckpointAndResetsTurns(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	ticket := createTicket(t, store, "api:approve")

	// Approving before waiting returns jobs.ErrNotWaiting.
	if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "ok", "implement"); !errors.Is(err, jobs.ErrNotWaiting) {
		t.Fatalf("ApproveGate while working = %v, want jobs.ErrNotWaiting", err)
	}

	// Simulate an interrupted attempt before the gate so TurnsSinceHuman > 1.
	claim0 := claimRun(t, store, ticket)
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: claim0.Run.ID, Status: runs.Cancelled}, endedAs(jobs.Working), nil, nil); err != nil {
		t.Fatal(err)
	}

	timeoutAt := now.Add(72 * time.Hour)
	remaining := int64(30 * time.Minute / time.Millisecond)
	_, gateRun := pauseAtGate(t, store, ticket, jobs.Gate{
		Step:      "approve-spec",
		Message:   "Build this spec?",
		Details:   "spec body",
		TimeoutAt: &timeoutAt,
	}, &remaining, true)

	if turns, err := store.TurnsSinceHuman(ctx, ticket.ID); err != nil || turns < 2 {
		t.Fatalf("TurnsSinceHuman before approve = (%d, %v), want >= 2", turns, err)
	}
	if err := store.MarkReported(ctx, ticket.ID, jobs.MilestoneGate); err != nil {
		t.Fatal(err)
	}

	// Empty nextStep returns ErrInvalidResumeStep.
	if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "ship it", "   "); !errors.Is(err, ErrInvalidResumeStep) {
		t.Fatalf("ApproveGate empty nextStep = %v, want ErrInvalidResumeStep", err)
	}

	now = now.Add(5 * time.Minute)
	approved, err := store.ApproveGate(ctx, ticket.ID, "alice", "ship it", "implement")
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

	// Human EntryComment was recorded and reset TurnsSinceHuman to 0.
	if turns, err := store.TurnsSinceHuman(ctx, ticket.ID); err != nil || turns != 0 {
		t.Fatalf("TurnsSinceHuman after approve = (%d, %v), want 0", turns, err)
	}
	entries, err := store.Entries(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1]
	if last.Kind != EntryComment || last.Author != "alice" || last.Body != `Approved gate "approve-spec": ship it` {
		t.Fatalf("last entry = %+v", last)
	}

	// Next queued run inherits resume_from_step and checkpoint_run_id.
	nextRun, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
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

	ticket := createTicket(t, store, "api:approve-no-cp")
	pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-spec", Message: "Build?"}, nil, false)

	if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "", "implement"); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("ApproveGate without checkpoint = %v, want jobs.ErrNoCheckpoint", err)
	}
	got := reload(t, store, ticket.ID)
	if got.State != jobs.Waiting {
		t.Fatalf("ticket state changed on failed ApproveGate: %q", got.State)
	}
}

func TestDenyGateTransitionsToCancelledWithDecisionHistory(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 11, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	t.Run("with reason", func(t *testing.T) {
		ticket := createTicket(t, store, "api:deny-reason")
		if _, err := store.DenyGate(ctx, ticket.ID, "alice", "nope"); !errors.Is(err, jobs.ErrNotWaiting) {
			t.Fatalf("DenyGate while working = %v, want jobs.ErrNotWaiting", err)
		}
		remaining := int64(60_000)
		pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-prod", Message: "Promote?"}, &remaining, true)

		now = now.Add(time.Minute)
		denied, err := store.DenyGate(ctx, ticket.ID, "alice", "metrics look bad")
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
		msg, err := store.LatestMessage(ctx, ticket.ID)
		if err != nil || msg != "Denied by alice: metrics look bad" {
			t.Fatalf("LatestMessage = (%q, %v)", msg, err)
		}
	})

	t.Run("without reason", func(t *testing.T) {
		ticket := createTicket(t, store, "api:deny-no-reason")
		pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-prod", Message: "Promote?"}, nil, true)

		denied, err := store.DenyGate(ctx, ticket.ID, "bob", "")
		if err != nil {
			t.Fatalf("DenyGate: %v", err)
		}
		if denied.State != jobs.Cancelled || denied.Gate == nil || denied.Gate.Decision != jobs.Denied || denied.Gate.DecidedBy != "bob" || denied.Gate.Reason != "" {
			t.Fatalf("denied = %+v", denied)
		}
		msg, err := store.LatestMessage(ctx, ticket.ID)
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

	ticket := createTicket(t, store, "api:guards-waiting")
	timeoutAt := now.Add(time.Hour)
	remaining := int64(120_000)
	pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-spec", Message: "Build?", TimeoutAt: &timeoutAt}, &remaining, true)

	// Rerun, RerunFromStep, Reply, and DeleteTicket all return jobs.ErrStillWorking while waiting.
	if _, err := store.Rerun(ctx, ticket.ID, "alice"); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("Rerun while waiting = %v, want jobs.ErrStillWorking", err)
	}
	if _, err := store.RerunFromStep(ctx, ticket.ID, "alice", "implement"); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("RerunFromStep while waiting = %v, want jobs.ErrStillWorking", err)
	}
	if _, err := store.Reply(ctx, ticket.ID, "alice", []jobs.Comment{{Body: "hello"}}); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("Reply while waiting = %v, want jobs.ErrStillWorking", err)
	}
	if err := store.DeleteTicket(ctx, ticket.ID); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("DeleteTicket while waiting = %v, want jobs.ErrStillWorking", err)
	}

	// Cancel cancels a waiting job and clears active wait fields.
	cancelled, err := store.Cancel(ctx, ticket.ID, "carol")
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
	msg, err := store.LatestMessage(ctx, ticket.ID)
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
		first, created, err := store.CreateTicket(ctx, req1)
		if err != nil || !created {
			t.Fatalf("create first = (%+v, %v, %v)", first, created, err)
		}
		pauseAtGate(t, store, first, jobs.Gate{Step: "approve", Message: "Go?"}, nil, true)

		req2 := request("gh:issue:2")
		req2.IssueNumber = 42
		dup, created, err := store.CreateTicket(ctx, req2)
		if err != nil || created || dup.ID != first.ID {
			t.Fatalf("second ticket for waiting issue = (%+v, %v, %v), want existing %s", dup, created, err, first.ID)
		}
		active, err := store.ActiveTicketFor(ctx, "owner/repo", 42)
		if err != nil || active.ID != first.ID {
			t.Fatalf("ActiveTicketFor waiting issue = (%+v, %v)", active, err)
		}
	})

	t.Run("schedule", func(t *testing.T) {
		req1 := request("sched:1")
		req1.Source = "schedule:deploy"
		first, created, err := store.CreateTicket(ctx, req1)
		if err != nil || !created {
			t.Fatalf("create first = (%+v, %v, %v)", first, created, err)
		}
		// A schedule's job never waits for a person without a timeout.
		timeoutAt := store.now().Add(time.Hour)
		pauseAtGate(t, store, first, jobs.Gate{Step: "approve", Message: "Deploy?", TimeoutAt: &timeoutAt}, nil, true)

		req2 := request("sched:2")
		req2.Source = "schedule:deploy"
		dup, created, err := store.CreateTicket(ctx, req2)
		if err != nil || created || dup.ID != first.ID {
			t.Fatalf("second ticket for waiting schedule = (%+v, %v, %v), want existing %s", dup, created, err, first.ID)
		}

		// A pr_ready ticket on the same schedule cannot return to working via AddInput while another is waiting.
		prReq := request("sched:pr")
		prReq.Source = "schedule:deploy-pr"
		prTicket, _, err := store.CreateTicket(ctx, prReq)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Apply(ctx, prTicket.ID, endedAsPR(jobs.PRReady, 9)); err != nil {
			t.Fatal(err)
		}
		waitingReq := request("sched:waiting")
		waitingReq.Source = "schedule:deploy-pr"
		waitingTicket, created, err := store.CreateTicket(ctx, waitingReq)
		if err != nil || !created {
			t.Fatalf("create waiting schedule ticket = (%+v, %v, %v)", waitingTicket, created, err)
		}
		pauseAtGate(t, store, waitingTicket, jobs.Gate{Step: "approve", Message: "Deploy?", TimeoutAt: &timeoutAt}, nil, true)

		if _, added, err := store.AddInput(ctx, prTicket.ID, Input{
			Kind:      EntryComment,
			Author:    "alice",
			Body:      "Follow up",
			SourceKey: "sched:pr:comment",
		}); !errors.Is(err, jobs.ErrStillWorking) || added {
			t.Fatalf("AddInput while another schedule ticket is waiting = (added=%v, err=%v), want (false, jobs.ErrStillWorking)", added, err)
		}
	})
}

func TestExpireGatesTransitionsExpiredOnlyAtomically(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return t0 })

	expiredTicket := createTicket(t, store, "api:expire-1")
	tExp := t0.Add(24 * time.Hour)
	pauseAtGate(t, store, expiredTicket, jobs.Gate{Step: "approve-prod", Message: "Promote?", TimeoutAt: &tExp}, nil, true)

	futureTicket := createTicket(t, store, "api:expire-future")
	tFuture := t0.Add(48 * time.Hour)
	pauseAtGate(t, store, futureTicket, jobs.Gate{Step: "approve-prod", Message: "Promote?", TimeoutAt: &tFuture}, nil, true)

	noTimeoutTicket := createTicket(t, store, "api:expire-none")
	pauseAtGate(t, store, noTimeoutTicket, jobs.Gate{Step: "approve-prod", Message: "Promote?"}, nil, true)

	// Sweep before deadline expires nothing.
	got, err := store.ExpireGates(ctx, t0.Add(23*time.Hour))
	if err != nil || len(got) != 0 {
		t.Fatalf("ExpireGates before deadline = (%+v, %v), want empty", got, err)
	}

	// Sweep at exact deadline expires only expiredTicket.
	got, err = store.ExpireGates(ctx, tExp)
	if err != nil || len(got) != 1 || got[0].ID != expiredTicket.ID {
		t.Fatalf("ExpireGates at deadline = (%+v, %v)", got, err)
	}
	if got[0].State != jobs.Cancelled {
		t.Fatalf("expired state = %q, want %q", got[0].State, jobs.Cancelled)
	}
	if got[0].Gate == nil || got[0].Gate.Decision != jobs.TimedOut || got[0].Gate.DecidedAt == nil || !got[0].Gate.DecidedAt.Equal(tExp) || got[0].Gate.WaitingSince != nil || got[0].Gate.TimeoutAt != nil {
		t.Fatalf("expired gate = %+v", got[0].Gate)
	}
	msg, err := store.LatestMessage(ctx, expiredTicket.ID)
	if err != nil || msg != "Gate timed out after 24h." {
		t.Fatalf("LatestMessage = (%q, %v), want %q", msg, err, "Gate timed out after 24h.")
	}

	// Other two tickets remain waiting.
	if reload(t, store, futureTicket.ID).State != jobs.Waiting {
		t.Fatal("futureTicket should still be waiting")
	}
	if reload(t, store, noTimeoutTicket.ID).State != jobs.Waiting {
		t.Fatal("noTimeoutTicket should still be waiting")
	}

	// Second sweep at same timestamp is idempotent.
	again, err := store.ExpireGates(ctx, tExp)
	if err != nil || len(again) != 0 {
		t.Fatalf("second ExpireGates = (%+v, %v), want empty", again, err)
	}
}

func TestConcurrentApproveAndExpireSingleWinner(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return t0 })

	ticket := createTicket(t, store, "api:gate-race")
	tExp := t0.Add(time.Hour)
	pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve", Message: "Go?", TimeoutAt: &tExp}, nil, true)

	var approvedCount atomic.Int32
	var expiredCount atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, 4)

	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := store.ApproveGate(ctx, ticket.ID, "alice", "go", "implement")
		if err == nil {
			approvedCount.Add(1)
		} else if !errors.Is(err, jobs.ErrNotWaiting) {
			errCh <- fmt.Errorf("ApproveGate: %w", err)
		}
	}()
	go func() {
		defer wg.Done()
		expired, err := store.ExpireGates(ctx, tExp)
		if err != nil {
			errCh <- fmt.Errorf("ExpireGates: %w", err)
			return
		}
		expiredCount.Add(int32(len(expired)))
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

func TestWaitingTicketCountsBoardAndStatsSuccessRate(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	// 1 succeeded ticket, 1 waiting ticket (via runs.Waiting), 1 failed ticket, 1 active ticket.
	succeeded := createTicket(t, store, "api:stats-ok")
	timedRun(t, store, &now, succeeded, runs.Succeeded, jobs.Done, 1, 5)

	waiting := createTicket(t, store, "api:stats-wait")
	pauseAtGate(t, store, waiting, jobs.Gate{Step: "approve", Message: "Go?"}, nil, true)

	failed := createTicket(t, store, "api:stats-fail")
	timedRun(t, store, &now, failed, runs.Failed, jobs.Failed, 1, 2)

	_ = createTicket(t, store, "api:stats-active")

	// Stats: JobCounts.Waiting == 1 (not in Done), and runs.Waiting does NOT count as failed in SuccessRate.
	stats, err := store.Stats(ctx, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	wantJobs := JobCounts{Total: 4, Active: 1, Waiting: 1, Done: 1, Failed: 1}
	if stats.Jobs != wantJobs {
		t.Fatalf("stats.Jobs = %+v, want %+v", stats.Jobs, wantJobs)
	}
	if stats.Runs.Succeeded != 1 || stats.Runs.Failed != 1 || stats.Runs.Total != 3 {
		t.Fatalf("stats.Runs = %+v, want total=3 succeeded=1 failed=1", stats.Runs)
	}
	if stats.SuccessRate == nil || *stats.SuccessRate != 0.5 {
		t.Fatalf("SuccessRate = %v, want 0.5 (runs.Waiting must not count as failed)", stats.SuccessRate)
	}

	// TicketCounts and ListBoardTickets treat waiting as active/needs_person, NOT Done.
	page, err := store.ListBoardTickets(ctx, TicketFilter{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	wantCounts := TicketCounts{Queued: 1, Waiting: 1, Done: 1, Failed: 1, NeedsPerson: 1}
	if page.Counts != wantCounts {
		t.Fatalf("board counts = %+v, want %+v", page.Counts, wantCounts)
	}
	// DoneLimit is 1, and there are 2 finished tickets (done + failed), so DoneTotal == 2.
	// The 2 active tickets (1 working + 1 waiting) must BOTH be returned uncapped!
	if page.DoneTotal == nil || *page.DoneTotal != 2 {
		t.Fatalf("DoneTotal = %v, want 2", page.DoneTotal)
	}
	foundWaiting := false
	for _, tk := range page.Tickets {
		if tk.ID == waiting.ID {
			foundWaiting = true
		}
	}
	if !foundWaiting {
		t.Fatalf("waiting ticket %s missing from ListBoardTickets: %+v", waiting.ID, page.Tickets)
	}
}

func TestCompleteRunRemainingTimeoutOnReturnToWorking(t *testing.T) {
	ctx := t.Context()

	t.Run("runs.Succeeded with queued input clears remaining timeout and preserves gate history", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		ticket := createTicket(t, store, "api:gate-queued-input")
		remaining := (15 * time.Minute).Milliseconds()
		_, gateRun := pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-spec", Message: "Build?"}, &remaining, true)

		now = now.Add(5 * time.Minute)
		approvedAt := now
		if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "looks good", "implement"); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}

		resumedRun, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
		if err != nil {
			t.Fatalf("QueueRun resumed: %v", err)
		}
		if resumedRun.ResumeFromStep != "implement" || resumedRun.CheckpointRunID != gateRun.ID {
			t.Fatalf("resumedRun = %+v, want resume implement/%s", resumedRun, gateRun.ID)
		}
		claim, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, now.Add(time.Hour), func(_ runstore.Run, cand Ticket) bool {
			return cand.ID == ticket.ID
		})
		if err != nil || claim == nil || claim.Run.ID != resumedRun.ID {
			t.Fatalf("ClaimRun resumed = (%+v, %v)", claim, err)
		}

		// Queue unconsumed input while the resumed run is executing.
		if _, added, err := store.AddInput(ctx, ticket.ID, Input{
			Kind:      EntryReview,
			Author:    "bob",
			Body:      "Please rename this helper",
			SourceKey: "review:queued-during-resumed-run",
		}); err != nil || !added {
			t.Fatalf("AddInput = (added=%v, err=%v)", added, err)
		}

		updated, transitioned, err := store.CompleteRun(ctx, runstore.Completion{
			RunID:  resumedRun.ID,
			Status: runs.Succeeded,
		}, endedAsPR(jobs.PRReady, 42), nil, nil)
		if err != nil || !transitioned {
			t.Fatalf("CompleteRun = (%+v, %v, %v)", updated, transitioned, err)
		}
		if updated.State != jobs.Working {
			t.Fatalf("state = %q, want %q", updated.State, jobs.Working)
		}
		if updated.RemainingTimeoutMillis != nil {
			t.Fatalf("RemainingTimeoutMillis = %d, want nil", *updated.RemainingTimeoutMillis)
		}
		if updated.Gate == nil || updated.Gate.Decision != jobs.Approved || updated.Gate.DecidedBy != "alice" || updated.Gate.Reason != "looks good" || updated.Gate.DecidedAt == nil || !updated.Gate.DecidedAt.Equal(approvedAt) {
			t.Fatalf("gate decision history = %+v, want preserved approval", updated.Gate)
		}

		followUp, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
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

			ticket := createTicket(t, store, "api:gate-terminal-"+string(status))
			remaining := (15 * time.Minute).Milliseconds()
			pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-spec", Message: "Build?"}, &remaining, true)

			if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "ok", "implement"); err != nil {
				t.Fatalf("ApproveGate: %v", err)
			}
			run, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
			if err != nil {
				t.Fatalf("QueueRun: %v", err)
			}
			if _, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, now.Add(time.Hour), func(_ runstore.Run, cand Ticket) bool {
				return cand.ID == ticket.ID
			}); err != nil {
				t.Fatalf("ClaimRun: %v", err)
			}

			updated, transitioned, err := store.CompleteRun(ctx, runstore.Completion{
				RunID:  run.ID,
				Status: status,
			}, failedWith("Tests fail."), nil, nil)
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

		ticket := createTicket(t, store, "api:gate-interrupted")
		remaining := (15 * time.Minute).Milliseconds()
		_, gateRun := pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-spec", Message: "Build?"}, &remaining, true)

		if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "ok", "implement"); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}
		for i, reportStatus := range []runs.State{runs.Cancelled, runs.Cancelled} {
			run, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
			if err != nil {
				t.Fatalf("attempt %d QueueRun: %v", i, err)
			}
			if run.ResumeFromStep != "implement" || run.CheckpointRunID != gateRun.ID {
				t.Fatalf("attempt %d run resume = (%q, %q), want (implement, %s)", i, run.ResumeFromStep, run.CheckpointRunID, gateRun.ID)
			}
			if _, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, now.Add(time.Hour), func(_ runstore.Run, cand Ticket) bool {
				return cand.ID == ticket.ID
			}); err != nil {
				t.Fatalf("attempt %d ClaimRun: %v", i, err)
			}
			updated, transitioned, err := store.CompleteRun(ctx, runstore.Completion{
				RunID:  run.ID,
				Status: reportStatus,
			}, endedAs(jobs.Working), nil, nil)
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
		replacement, err := store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, nil)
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

		ticket := createTicket(t, store, "api:gate-second-pause")
		remaining1 := (15 * time.Minute).Milliseconds()
		pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-spec", Message: "Spec?"}, &remaining1, true)

		if _, err := store.ApproveGate(ctx, ticket.ID, "alice", "ok", "implement"); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}
		remaining2 := (5 * time.Minute).Milliseconds()
		paused2, _ := pauseAtGate(t, store, ticket, jobs.Gate{Step: "approve-prod", Message: "Prod?"}, &remaining2, true)
		if paused2.State != jobs.Waiting {
			t.Fatalf("state = %q, want %q", paused2.State, jobs.Waiting)
		}
		if paused2.RemainingTimeoutMillis == nil || *paused2.RemainingTimeoutMillis != remaining2 {
			t.Fatalf("RemainingTimeoutMillis = %v, want %d", paused2.RemainingTimeoutMillis, remaining2)
		}
	})
}
