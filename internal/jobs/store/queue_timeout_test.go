package jobstore

import (
	"errors"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// A run queued with a queue timeout keeps the time it must be taken by. Once
// that passes, timing it out cancels the run and fails its job in one
// transaction, and the job's tracker and the webhook hear of the failure
// through the outbox, as of any other.
func TestARunNoRunnerTookInTimeFailsItsJobAndTellsItsTracker(t *testing.T) {
	store := openStore(t)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	job := trackerJob(t, store, "issue-1")
	run, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if deadline := now.Add(30 * time.Minute); run.QueueTimeoutAt == nil || !run.QueueTimeoutAt.Equal(deadline) {
		t.Fatalf("the run must be taken by %v, want %s", run.QueueTimeoutAt, deadline)
	}
	timedOut := jobs.QueueTimedOut{Timeout: 30 * time.Minute, Reason: "no online runner has label gpu"}
	if _, err := store.TimeOutQueue(t.Context(), run.ID, timedOut, run.QueueTimeoutAt.Add(-time.Second)); !errors.Is(err, runstore.ErrNotQueued) {
		t.Fatalf("timing out a run before its timeout = %v, want %v", err, runstore.ErrNotQueued)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Working {
		t.Fatalf("job = %s, want working", got.State)
	}

	now = *run.QueueTimeoutAt
	failed, err := store.TimeOutQueue(t.Context(), run.ID, timedOut, now)
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != jobs.Failed {
		t.Fatalf("job = %s, want failed", failed.State)
	}
	if ended, err := store.runs.Get(t.Context(), run.ID); err != nil || ended.Status != runs.Cancelled || ended.EndedAt == nil || !ended.EndedAt.Equal(now) {
		t.Fatalf("run = %+v, err = %v", ended, err)
	}
	reason := "No runner took the run within its 30m queue timeout, because no online runner has label gpu."
	if messages := wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestoneFailed); messages[1].Text != reason {
		t.Fatalf("the tracker is told %q, want %q", messages[1].Text, reason)
	}
	webhooks := 0
	for _, row := range deliveries(t, store, job.ID) {
		if row.Kind == DeliverWebhook {
			webhooks++
		}
	}
	if webhooks != 1 {
		t.Fatalf("the webhook is owed %d notices, want one", webhooks)
	}
	if _, err := store.TimeOutQueue(t.Context(), run.ID, timedOut, now); !errors.Is(err, runstore.ErrNotQueued) {
		t.Fatalf("timing out the run again = %v, want %v", err, runstore.ErrNotQueued)
	}
}

// A run a runner claimed is no longer queued, so its queue timeout passing
// changes nothing.
func TestAClaimedRunCannotTimeOutInTheQueue(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	run, err := store.QueueRun(t.Context(), job.ID, "claude", nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TimeOutQueue(t.Context(), run.ID, jobs.QueueTimedOut{Timeout: time.Minute}, time.Now().Add(time.Hour)); !errors.Is(err, runstore.ErrNotQueued) {
		t.Fatalf("timing out a claimed run = %v, want %v", err, runstore.ErrNotQueued)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Working {
		t.Fatalf("job = %s, want working", got.State)
	}
}
