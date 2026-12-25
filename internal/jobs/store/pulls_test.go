package jobstore

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func TestAPRResultFromBeforeARerunIsIgnored(t *testing.T) {
	store := openStore(t)
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	job := createJob(t, store, "k1")
	ctx := context.Background()
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err := store.JobsWithOpenPRs(ctx)
	if err != nil || len(listed) != 1 {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	now = now.Add(time.Minute)
	if _, err := store.Rerun(ctx, job.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.apply(ctx, job.ID, jobstest.EndedAsPR(jobs.PRReady, 8)); err != nil {
		t.Fatal(err)
	}
	if _, same, err := store.SetPRState(ctx, listed[0], record.PRUpdate{Number: 7, State: jobs.PRMerged, At: now}); err != nil || same {
		t.Fatalf("same = %v, err = %v", same, err)
	}
	got, err := store.Job(ctx, job.ID)
	if err != nil || got.State != jobs.PRReady || got.PRNumber != 8 || got.PRState != jobs.PROpen {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
}

func TestALookAtChecksFromBeforeARerunIsIgnored(t *testing.T) {
	store := openStore(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	job := createJob(t, store, "k1")
	ctx := context.Background()
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{"since":"x"}`}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err := store.JobsWithOpenPRs(ctx)
	if err != nil || len(listed) != 1 || listed[0].Shipping != `{"since":"x"}` {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	now = now.Add(time.Minute)
	if _, err := store.Rerun(ctx, job.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.apply(ctx, job.ID, jobstest.EndedAsPR(jobs.PRReady, 8)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SetShipping(ctx, listed[0], record.Shipped{Merged: true, At: now, Message: "Merged"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Job(ctx, job.ID)
	if err != nil || got.State != jobs.PRReady || got.PRNumber != 8 || got.MergedAt != nil || got.Shipping != "" {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
}

func TestSetShippingKeepsTheWatchOrEndsTheJob(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		shipped record.Shipped
		state   jobs.State
		keep    string
	}{
		"waiting": {record.Shipped{Shipping: `{"updates":1}`}, jobs.PRReady, `{"updates":1}`},
		"left":    {record.Shipped{Message: "Left open"}, jobs.PRReady, ""},
		"merged":  {record.Shipped{Merged: true, At: time.Now(), Message: "Merged"}, jobs.Done, ""},
		"failed":  {record.Shipped{Failed: true, Message: "Failed"}, jobs.Failed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			job := createJob(t, store, "k1")
			if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended()); err != nil {
				t.Fatal(err)
			}
			listed, err := store.JobsWithOpenPRs(ctx)
			if err != nil || len(listed) != 1 {
				t.Fatalf("listed = %+v, err = %v", listed, err)
			}
			if _, _, err := store.SetShipping(ctx, listed[0], test.shipped); err != nil {
				t.Fatal(err)
			}
			got, err := store.Job(ctx, job.ID)
			if err != nil || got.State != test.state || got.Shipping != test.keep || (test.shipped.Merged != (got.MergedAt != nil)) {
				t.Fatalf("job = %+v, err = %v", got, err)
			}
			if message, _ := store.LatestMessage(ctx, job.ID); message != test.shipped.Message {
				t.Fatalf("message = %q", message)
			}
		})
	}
}

func TestSetPRStateReturnsTheJobAsItNowStands(t *testing.T) {
	store := openStore(t)
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	job := createJob(t, store, "k1")
	ctx := context.Background()
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err := store.JobsWithOpenPRs(ctx)
	if err != nil || len(listed) != 1 {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	current, same, err := store.SetPRState(ctx, listed[0], record.PRUpdate{Number: 8, State: jobs.PROpen, At: now.Add(time.Minute)})
	if err != nil || !same || current.PRNumber != 8 || current.PRStateAt == nil || !current.PRStateAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("current = %+v, same = %v, err = %v", current, same, err)
	}
	if _, _, err := store.SetShipping(ctx, current, record.Shipped{Shipping: `{"updates":1}`}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Job(ctx, job.ID); err != nil || got.Shipping != `{"updates":1}` {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
}

func TestMergeGateVerdictsPersistAcrossLevelsAndClearOnRerun(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		decision string
		risk     string
		reason   string
	}{
		{"low", "approve", "low", "Adds unit tests only."},
		{"medium", "approve", "medium", "Adds new API response fields."},
		{"high", "human_review", "high", "Drops a database table."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := openStore(t)
			now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
			store.SetClock(func() time.Time { return now })
			job := createJob(t, store, "k-"+tc.name)

			if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{
				State:     jobs.PRReady,
				PRNumber:  15,
				Shipping:  `{}`,
				MergeGate: &jobs.MergeGate{Decision: tc.decision, Risk: tc.risk, Reason: tc.reason},
			}.Ended()); err != nil {
				t.Fatal(err)
			}

			got, err := store.Job(ctx, job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.MergeGateDecision != tc.decision || got.MergeGateRisk != tc.risk || got.MergeGateReason != tc.reason {
				t.Fatalf("Job() = %+v, want %s/%s/%q", got, tc.decision, tc.risk, tc.reason)
			}

			listed, err := store.ListJobs(ctx, record.JobFilter{})
			if err != nil || len(listed) != 1 || listed[0].MergeGateDecision != tc.decision || listed[0].MergeGateRisk != tc.risk || listed[0].MergeGateReason != tc.reason {
				t.Fatalf("ListJobs() = %+v, err = %v", listed, err)
			}

			if _, _, err := store.SetShipping(ctx, got, record.Shipped{Merged: true, At: now.Add(time.Minute), Message: "Merged"}); err != nil {
				t.Fatal(err)
			}
			merged, err := store.Job(ctx, job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if merged.State != jobs.Done || merged.MergeGateDecision != tc.decision || merged.MergeGateRisk != tc.risk || merged.MergeGateReason != tc.reason {
				t.Fatalf("merged job lost merge-gate verdict: %+v", merged)
			}

			rerun, err := store.Rerun(ctx, job.ID, "alice", "")
			if err != nil {
				t.Fatal(err)
			}
			if rerun.MergeGateDecision != "" || rerun.MergeGateRisk != "" || rerun.MergeGateReason != "" {
				t.Fatalf("rerun kept stale merge-gate verdict: %+v", rerun)
			}
		})
	}
}

func TestStewardRequeuePersistsCountAcrossRestartsAndSkipsHumanTouches(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "jobs.db")
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store := New(db)
	store.SetClock(func() time.Time { return now })

	job := createJob(t, store, "k-steward")
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{
		State:     jobs.PRReady,
		PRNumber:  42,
		Shipping:  `{"head":"sha1"}`,
		MergeGate: &jobs.MergeGate{Decision: "approve", Risk: "low", Reason: "Safe."},
	}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err := store.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Minute)
	updated, requeued, err := store.StewardRequeue(ctx, listed, record.StewardRequeueRequest{
		Retry:  jobs.RetryPolicy{Retries: 2, Backoff: time.Minute},
		Prompt: `PR Steward (attempt 1/2): check "test" failed.`,
	})
	if err != nil || !requeued {
		t.Fatalf("attempt 1: requeued = %v, err = %v", requeued, err)
	}
	if updated.State != jobs.Working || updated.Shipping != "" || updated.PRNumber != 42 || updated.Retried[jobs.ChecksFailed] != 1 || updated.MergeGateDecision != "" {
		t.Fatalf("updated = %+v", updated)
	}
	if retryAt := now.Add(time.Minute); updated.RetryAt == nil || !updated.RetryAt.Equal(retryAt) {
		t.Fatalf("retry at = %v, want %s", updated.RetryAt, retryAt)
	}
	entries, err := store.Entries(ctx, job.ID)
	if err != nil || len(entries) < 2 {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	last := entries[len(entries)-1]
	if last.Kind != record.EntryCI || last.Author != "jidoka" || last.Body != `PR Steward (attempt 1/2): check "test" failed.` {
		t.Fatalf("last entry = %+v", last)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = New(db)
	store.SetClock(func() time.Time { return now })

	reloaded, err := store.Job(ctx, job.ID)
	if err != nil || reloaded.Retried[jobs.ChecksFailed] != 1 || reloaded.RetryAt == nil || !reloaded.RetryAt.Equal(*updated.RetryAt) {
		t.Fatalf("reloaded = %+v, err = %v", reloaded, err)
	}

	now = now.Add(time.Minute)
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{
		State:    jobs.PRReady,
		PRNumber: 42,
		Shipping: `{"head":"sha2"}`,
	}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err = store.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Minute)
	updated, requeued, err = store.StewardRequeue(ctx, listed, record.StewardRequeueRequest{
		Retry:  jobs.RetryPolicy{Retries: 2},
		Prompt: `PR Steward (attempt 2/2): check "test" failed.`,
	})
	if err != nil || !requeued || updated.Retried[jobs.ChecksFailed] != 2 {
		t.Fatalf("attempt 2: updated = %+v, requeued = %v, err = %v", updated, requeued, err)
	}

	now = now.Add(time.Minute)
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{
		State:    jobs.PRReady,
		PRNumber: 42,
		Shipping: `{"head":"sha3"}`,
	}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err = store.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, requeued, err = store.StewardRequeue(ctx, listed, record.StewardRequeueRequest{
		Retry:  jobs.RetryPolicy{Retries: 2},
		Prompt: "should not requeue",
	})
	if err != nil || requeued {
		t.Fatalf("beyond cap: requeued = %v, err = %v", requeued, err)
	}

	now = now.Add(time.Minute)
	if _, _, err := store.SetShipping(ctx, listed, record.Shipped{Merged: true, At: now, Message: "Merged"}); err != nil {
		t.Fatal(err)
	}
	if touches, err := store.TouchesOf(ctx, []string{job.ID}); err != nil || len(touches) != 0 {
		t.Fatalf("human touches inflated by steward: %+v, err = %v", touches, err)
	}

	rerun, err := store.Rerun(ctx, job.ID, "alice", "")
	if err != nil || rerun.Retried[jobs.ChecksFailed] != 0 {
		t.Fatalf("human rerun = %+v, err = %v", rerun, err)
	}
}

func TestStewardRequeueIgnoresStaleGeneration(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	job := createJob(t, store, "k-stale")
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended()); err != nil {
		t.Fatal(err)
	}
	listed, err := store.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Minute)
	if _, err := store.Rerun(ctx, job.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended()); err != nil {
		t.Fatal(err)
	}

	_, requeued, err := store.StewardRequeue(ctx, listed, record.StewardRequeueRequest{Retry: jobs.RetryPolicy{Retries: 2}, Prompt: "stale"})
	if err != nil || requeued {
		t.Fatalf("stale generation: requeued = %v, err = %v", requeued, err)
	}
	got, err := store.Job(ctx, job.ID)
	if err != nil || got.Retried[jobs.ChecksFailed] != 0 || got.State != jobs.PRReady {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
}

func TestStewardRequeueDefersOnScheduleContention(t *testing.T) {
	ctx := t.Context()
	store := openStore(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	firstReq := request("sched:steward:1")
	firstReq.Source = "schedule:nightly"
	first, created, err := store.CreateJob(ctx, firstReq)
	if err != nil || !created {
		t.Fatalf("create first schedule job: created=%v err=%v", created, err)
	}
	if _, _, err := store.apply(ctx, first.ID, jobstest.RunEnd{
		State:    jobs.PRReady,
		PRNumber: 42,
		Shipping: `{"head":"sha1"}`,
	}.Ended()); err != nil {
		t.Fatal(err)
	}
	dropReports(t, store, first.ID)
	listed, err := store.Job(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}

	secondReq := request("sched:steward:2")
	secondReq.Source = "schedule:nightly"
	second, created, err := store.CreateJob(ctx, secondReq)
	if err != nil || !created || second.ID == first.ID {
		t.Fatalf("create second schedule job: second=%+v created=%v err=%v", second, created, err)
	}

	now = now.Add(time.Minute)
	deferred, requeued, err := store.StewardRequeue(ctx, listed, record.StewardRequeueRequest{
		Retry:  jobs.RetryPolicy{Retries: 2},
		Prompt: `PR Steward (attempt 1/2): check "test" failed.`,
	})
	if err != nil || requeued {
		t.Fatalf("StewardRequeue during schedule contention: deferred=%+v requeued=%v err=%v, want requeued=false err=nil", deferred, requeued, err)
	}
	if deferred.ID != first.ID || deferred.State != jobs.PRReady || deferred.Shipping != `{"head":"sha1"}` || deferred.Retried[jobs.ChecksFailed] != 0 {
		t.Fatalf("deferred job = %+v", deferred)
	}
	entries, err := store.Entries(ctx, first.ID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries after deferred StewardRequeue = %+v, err=%v", entries, err)
	}

	if _, _, err := store.apply(ctx, second.ID, moveTo(jobs.Done)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	updated, requeued, err := store.StewardRequeue(ctx, listed, record.StewardRequeueRequest{
		Retry:  jobs.RetryPolicy{Retries: 2},
		Prompt: `PR Steward (attempt 1/2): check "test" failed.`,
	})
	if err != nil || !requeued {
		t.Fatalf("StewardRequeue after contention cleared: updated=%+v requeued=%v err=%v", updated, requeued, err)
	}
	if updated.State != jobs.Working || updated.Shipping != "" || updated.Retried[jobs.ChecksFailed] != 1 {
		t.Fatalf("updated = %+v", updated)
	}
	entries, err = store.Entries(ctx, first.ID)
	if err != nil || len(entries) != 2 || entries[1].Kind != record.EntryCI {
		t.Fatalf("entries after successful StewardRequeue = %+v, err=%v", entries, err)
	}
}

func TestJobsWithOpenPRsIncludesFailedAndCancelledOpenPRs(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	nextJob := func(key string) record.Job {
		now = now.Add(time.Second)
		return createJob(t, store, key)
	}

	prReady := nextJob("k-pr-ready")
	if _, _, err := store.apply(ctx, prReady.ID, jobstest.EndedAsPR(jobs.PRReady, 10)); err != nil {
		t.Fatal(err)
	}

	failedOpen := nextJob("k-failed-open")
	if _, _, err := store.apply(ctx, failedOpen.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 11, Shipping: `{}`}.Ended()); err != nil {
		t.Fatal(err)
	}
	failedListed, err := store.Job(ctx, failedOpen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SetShipping(ctx, failedListed, record.Shipped{Failed: true, Message: "check failed"}); err != nil {
		t.Fatal(err)
	}

	failedUnset := nextJob("k-failed-unset")
	if _, _, err := store.apply(ctx, failedUnset.ID, jobstest.RunEnd{State: jobs.Failed, PRNumber: 12, Message: "run failed"}.Ended()); err != nil {
		t.Fatal(err)
	}

	cancelledOpen := nextJob("k-cancelled-open")
	if _, _, err := store.apply(ctx, cancelledOpen.ID, jobstest.EndedAsPR(jobs.PRReady, 13)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Cancel(ctx, cancelledOpen.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	failedNoPR := nextJob("k-failed-no-pr")
	if _, _, err := store.apply(ctx, failedNoPR.ID, jobstest.RunEnd{State: jobs.Failed, Message: "no pr"}.Ended()); err != nil {
		t.Fatal(err)
	}

	cancelledNoPR := nextJob("k-cancelled-no-pr")
	if _, err := store.Cancel(ctx, cancelledNoPR.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	workingWithPR := nextJob("k-working-pr")
	if _, _, err := store.apply(ctx, workingWithPR.ID, jobstest.EndedAsPR(jobs.PRReady, 14)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Rerun(ctx, workingWithPR.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}

	doneMerged := nextJob("k-done-merged")
	mergedAt := now
	if _, _, err := store.apply(ctx, doneMerged.ID, jobstest.RunEnd{State: jobs.Done, PRNumber: 15, MergedAt: &mergedAt}.Ended()); err != nil {
		t.Fatal(err)
	}

	open, err := store.JobsWithOpenPRs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]string, len(open))
	for i, job := range open {
		gotIDs[i] = job.ID
	}
	wantIDs := []string{prReady.ID, failedOpen.ID, failedUnset.ID, cancelledOpen.ID}
	if len(gotIDs) != len(wantIDs) {
		t.Fatalf("JobsWithOpenPRs() = %v, want %v", gotIDs, wantIDs)
	}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("JobsWithOpenPRs()[%d] = %s, want %s (all: %v)", i, gotIDs[i], wantIDs[i], gotIDs)
		}
	}

	for _, created := range []record.Job{prReady, failedOpen, failedUnset, cancelledOpen, failedNoPR, cancelledNoPR, workingWithPR, doneMerged} {
		job, err := store.Job(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if want := slices.Contains(wantIDs, job.ID); job.HasOpenPR() != want {
			t.Fatalf("%s (%s, pr %d %q): HasOpenPR() = %v, want %v", job.ID, job.State, job.PRNumber, job.PRState, !want, want)
		}
	}

	live, err := store.LiveJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(live)
	wantLive := append([]string{workingWithPR.ID}, wantIDs...)
	slices.Sort(wantLive)
	if !slices.Equal(live, wantLive) {
		t.Fatalf("LiveJobs() = %v, want %v", live, wantLive)
	}
}

func TestSetPRStateReconcilesFailedAndCancelledJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("failed merged transitions to done with reviews and leaves open list", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		job := createJob(t, store, "k-failed-merged")
		if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 710, Shipping: `{}`}.Ended()); err != nil {
			t.Fatal(err)
		}
		ready, err := store.Job(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.SetShipping(ctx, ready, record.Shipped{Failed: true, Message: "CI failed"}); err != nil {
			t.Fatal(err)
		}

		open, err := store.JobsWithOpenPRs(ctx)
		if err != nil || len(open) != 1 || open[0].ID != job.ID || open[0].State != jobs.Failed {
			t.Fatalf("open = %+v, err = %v", open, err)
		}

		opened := now.Add(-2 * time.Hour)
		reviewed := now.Add(-time.Hour)
		merged := now.Add(30 * time.Minute)
		updated, same, err := store.SetPRState(ctx, open[0], record.PRUpdate{
			Number:   710,
			State:    jobs.PRMerged,
			At:       merged,
			OpenedAt: opened,
			Reviews:  &jobs.Reviews{Count: 2, First: &reviewed},
		})
		if err != nil || !same {
			t.Fatalf("SetPRState: same = %v, err = %v", same, err)
		}
		if updated.State != jobs.Done || updated.PRState != jobs.PRMerged || updated.PRStateAt == nil || !updated.PRStateAt.Equal(merged) || updated.MergedAt == nil || !updated.MergedAt.Equal(merged) || updated.Shipping != "" {
			t.Fatalf("updated = %+v", updated)
		}
		landed, err := store.MergedSince(ctx, time.Time{}, jobs.EveryRepo())
		if err != nil || len(landed) != 1 || landed[0].HumanReviews != 2 || landed[0].FirstReviewAt == nil || !landed[0].FirstReviewAt.Equal(reviewed) {
			t.Fatalf("merged = %+v, err = %v", landed, err)
		}
		remaining, err := store.JobsWithOpenPRs(ctx)
		if err != nil || len(remaining) != 0 {
			t.Fatalf("remaining = %+v, err = %v", remaining, err)
		}
	})

	t.Run("failed closed stays failed and leaves open list", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		job := createJob(t, store, "k-failed-closed")
		if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 65, Shipping: `{}`}.Ended()); err != nil {
			t.Fatal(err)
		}
		ready, err := store.Job(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.SetShipping(ctx, ready, record.Shipped{Failed: true, Message: "CI failed"}); err != nil {
			t.Fatal(err)
		}

		open, err := store.JobsWithOpenPRs(ctx)
		if err != nil || len(open) != 1 {
			t.Fatalf("open = %+v, err = %v", open, err)
		}

		closed := now.Add(15 * time.Minute)
		updated, same, err := store.SetPRState(ctx, open[0], record.PRUpdate{Number: 65, State: jobs.PRClosed, At: closed})
		if err != nil || !same {
			t.Fatalf("SetPRState: same = %v, err = %v", same, err)
		}
		if updated.State != jobs.Failed || updated.PRState != jobs.PRClosed || updated.PRStateAt == nil || !updated.PRStateAt.Equal(closed) || updated.MergedAt != nil {
			t.Fatalf("updated = %+v", updated)
		}
		remaining, err := store.JobsWithOpenPRs(ctx)
		if err != nil || len(remaining) != 0 {
			t.Fatalf("remaining = %+v, err = %v", remaining, err)
		}
		if _, same, err := store.SetPRState(ctx, open[0], record.PRUpdate{Number: 65, State: jobs.PRClosed, At: closed}); err != nil || same {
			t.Fatalf("repeat SetPRState: same = %v, err = %v", same, err)
		}
	})

	for name, prState := range map[string]jobs.PRState{
		"cancelled merged": jobs.PRMerged,
		"cancelled closed": jobs.PRClosed,
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
			store.SetClock(func() time.Time { return now })

			job := createJob(t, store, "k-"+name)
			if _, _, err := store.apply(ctx, job.ID, jobstest.EndedAsPR(jobs.PRReady, 77)); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
				t.Fatal(err)
			}

			open, err := store.JobsWithOpenPRs(ctx)
			if err != nil || len(open) != 1 || open[0].State != jobs.Cancelled {
				t.Fatalf("open = %+v, err = %v", open, err)
			}

			at := now.Add(20 * time.Minute)
			updated, same, err := store.SetPRState(ctx, open[0], record.PRUpdate{Number: 77, State: prState, At: at})
			if err != nil || !same {
				t.Fatalf("SetPRState: same = %v, err = %v", same, err)
			}
			wantMerged := prState == jobs.PRMerged
			if updated.State != jobs.Cancelled || updated.PRState != prState || updated.PRStateAt == nil || !updated.PRStateAt.Equal(at) || (updated.MergedAt != nil) != wantMerged {
				t.Fatalf("updated = %+v", updated)
			}
			if wantMerged && !updated.MergedAt.Equal(at) {
				t.Fatalf("merged_at = %v, want %v", updated.MergedAt, at)
			}
			remaining, err := store.JobsWithOpenPRs(ctx)
			if err != nil || len(remaining) != 0 {
				t.Fatalf("remaining = %+v, err = %v", remaining, err)
			}
		})
	}

	t.Run("cancelled while listed as pr_ready is treated as changed", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
		store.SetClock(func() time.Time { return now })

		job := createJob(t, store, "k-race-cancel")
		if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 88, Shipping: `{}`}.Ended()); err != nil {
			t.Fatal(err)
		}
		open, err := store.JobsWithOpenPRs(ctx)
		if err != nil || len(open) != 1 {
			t.Fatalf("open = %+v, err = %v", open, err)
		}
		if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		got, same, err := store.SetPRState(ctx, open[0], record.PRUpdate{Number: 88, State: jobs.PROpen, At: now.Add(time.Minute)})
		if err != nil || same || got.State != jobs.Cancelled {
			t.Fatalf("got = %+v, same = %v, err = %v", got, same, err)
		}
	})
}

func TestJobsOfPRsFindsTheJobsThatRecordedAPullRequest(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { now = now.Add(time.Minute); return now })
	opened := func(key, repo string, number int) record.Job {
		t.Helper()
		asked := request(key)
		asked.Repo = repo
		job, _, err := store.CreateJob(ctx, asked)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.apply(ctx, job.ID, jobstest.RunEnd{State: jobs.Done, PRNumber: number, MergedAt: &now}.Ended()); err != nil {
			t.Fatal(err)
		}
		return job
	}
	again := opened("again", "owner/repo", 7)
	if _, err := store.Rerun(ctx, again.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.apply(ctx, again.ID, jobstest.EndedAsPR(jobs.PRReady, 9)); err != nil {
		t.Fatal(err)
	}
	other := opened("other", "owner/repo", 8)
	opened("elsewhere", "owner/elsewhere", 7)
	onIssue := request("issue")
	onIssue.IssueNumber = 7
	if _, _, err := store.CreateJob(ctx, onIssue); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		repo    string
		numbers []int
		want    []string
	}{
		{"owner/repo", []int{7}, []string{again.ID}},
		{"Owner/Repo", []int{9}, []string{again.ID}},
		{"owner/repo", []int{8, 7}, []string{again.ID, other.ID}},
		{"owner/repo", []int{1}, nil},
		{"owner/repo", nil, nil},
	} {
		found, err := store.JobsOfPRs(ctx, test.repo, test.numbers)
		var ids []string
		for _, job := range found {
			ids = append(ids, job.ID)
		}
		if err != nil || !slices.Equal(ids, test.want) {
			t.Errorf("JobsOfPRs(%s, %v) = %v, %v; want %v", test.repo, test.numbers, ids, err, test.want)
		}
	}
}
