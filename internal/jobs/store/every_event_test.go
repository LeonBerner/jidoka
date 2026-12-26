package jobstore

import (
	"reflect"
	"strings"
	"testing"
	"time"

	eventsv1 "github.com/LeonBerner/tsune/api/events/v1"
	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/jobstest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/tsune/internal/runs"
)

type loggedJob struct {
	row     sqlitedb.Job
	touches []record.HumanTouch
	events  int
}

func readLogged(t *testing.T, store *Store, jobID string) loggedJob {
	t.Helper()
	row, err := store.pool.GetJob(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	touches, err := store.TouchesOf(t.Context(), []string{jobID})
	if err != nil {
		t.Fatal(err)
	}
	records, err := store.Events(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	return loggedJob{row: row, touches: touches, events: len(records)}
}

func everyEvent(t *testing.T, store *Store) (ids []string) {
	t.Helper()
	ctx := t.Context()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	clock := t0
	store.SetClock(func() time.Time { clock = clock.Add(time.Minute); return clock })
	seen := map[eventsv1.Type]bool{}
	tracked := map[string]loggedJob{}
	track := func(job record.Job) record.Job {
		t.Helper()
		before, now := tracked[job.ID], readLogged(t, store, job.ID)
		if now.events == before.events && !reflect.DeepEqual(now, before) {
			t.Fatalf("job %s changed with no event in its log\n  from: %+v\n  to:   %+v", job.ID, before, now)
		}
		tracked[job.ID] = now
		records, err := store.Events(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range records {
			seen[record.Type] = true
		}
		return job
	}
	start := func(key string) record.Job {
		t.Helper()
		job := track(createJob(t, store, key))
		ids = append(ids, job.ID)
		return job
	}
	apply := func(job record.Job, event jobs.Event) {
		t.Helper()
		if _, ok, err := store.apply(ctx, job.ID, event); err != nil || !ok {
			t.Fatalf("Apply(%s) = %v, %v", event, ok, err)
		}
		track(job)
	}
	listed := func(job record.Job) record.Job {
		t.Helper()
		open, err := store.JobsWithOpenPRs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range open {
			if candidate.ID == job.ID {
				return candidate
			}
		}
		t.Fatalf("job %s has no open pull request", job.ID)
		return record.Job{}
	}

	gated := start("walk:gates")
	pauseAtGate(t, store, gated, jobs.Gate{Step: "approve-spec", Message: "Build this?"}, nil, true)
	track(gated)
	if _, err := store.ApproveGate(ctx, gated.ID, jobs.GateApproved{By: "alice", Reason: "looks right", NextStep: "implement"}); err != nil {
		t.Fatal(err)
	}
	track(gated)
	pauseAtGate(t, store, gated, jobs.Gate{Step: "review", Message: "Ship it?"}, new(int64(60_000)), true)
	track(gated)
	if _, err := store.SendBackGate(ctx, gated.ID, jobs.GateSentBack{By: "alice", Message: "use the helper", ToStep: "implement"}); err != nil {
		t.Fatal(err)
	}
	track(gated)
	pauseAtGate(t, store, gated, jobs.Gate{Step: "review", Message: "Ship it?"}, nil, true)
	track(gated)
	if _, err := store.DenyGate(ctx, gated.ID, jobs.GateDenied{By: "alice", Reason: "not like this"}); err != nil {
		t.Fatal(err)
	}
	track(gated)

	timed := start("walk:timeout")
	timeoutAt := clock.Add(time.Hour)
	pauseAtGate(t, store, timed, jobs.Gate{Step: "approve", Message: "Go?", TimeoutAt: &timeoutAt}, nil, true)
	if _, applied, err := store.ExpireGate(ctx, timed.ID, timeoutAt.Add(time.Minute)); err != nil || !applied {
		t.Fatalf("ExpireGate = %v, %v", applied, err)
	}
	track(timed)

	cancelled := start("walk:cancel")
	claimRun(t, store, cancelled)
	track(cancelled)
	if _, err := store.Cancel(ctx, cancelled.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	track(cancelled)

	stuck := start("walk:cannot-run")
	apply(stuck, jobs.CannotRun{Reason: `Pipeline "fix" is not in the factory.`})

	unclaimed := start("walk:queue-timeout")
	waited, err := store.QueueRun(ctx, unclaimed.ID, "claude", nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TimeOutQueue(ctx, waited.ID, time.Minute, "no runner was online", waited.QueueTimeoutAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	track(unclaimed)

	replied := start("walk:reply")
	running := claimRun(t, store, replied).Run
	if _, err := store.Reply(ctx, replied.ID, "bob", "", []jobs.Comment{{Body: "Rename it."}}); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	track(replied)
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: running.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.Done).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	track(replied)

	shipped := start("walk:ship")
	apply(shipped, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended())
	if _, ok, err := store.SetPRState(ctx, listed(shipped), record.PRUpdate{Number: 7, State: jobs.PROpen, At: clock, OpenedAt: t0}); err != nil || !ok {
		t.Fatalf("SetPRState = %v, %v", ok, err)
	}
	track(shipped)
	if _, ok, err := store.SetShipping(ctx, listed(shipped), record.Shipped{Shipping: `{"updates":1}`}); err != nil || !ok {
		t.Fatalf("SetShipping = %v, %v", ok, err)
	}
	track(shipped)
	if _, err := store.Reply(ctx, shipped.ID, "alice", "", []jobs.Comment{{Body: "Rename it."}}); err != nil {
		t.Fatal(err)
	}
	track(shipped)
	checkTouches(t, store, shipped.ID, 1)
	apply(shipped, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended())
	if _, ok, err := store.SetShipping(ctx, listed(shipped), record.Shipped{Merged: true, At: clock, Message: "Merged.", Reviews: &jobs.Reviews{Count: 1, First: &t0}}); err != nil || !ok {
		t.Fatalf("SetShipping merged = %v, %v", ok, err)
	}
	track(shipped)
	if _, err := store.Rerun(ctx, shipped.ID, "bob", ""); err != nil {
		t.Fatal(err)
	}
	track(shipped)
	if got := reload(t, store, shipped.ID); got.PreviousPRNumber != 7 || got.PRNumber != 0 {
		t.Fatalf("rerun kept the merged pull request: %+v", got.Job)
	}
	checkTouches(t, store, shipped.ID, 1)

	failing := start("walk:checks-failed")
	apply(failing, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 8, Shipping: `{}`}.Ended())
	if _, ok, err := store.SetShipping(ctx, listed(failing), record.Shipped{Failed: true, Message: "Check test failed."}); err != nil || !ok {
		t.Fatalf("SetShipping failed = %v, %v", ok, err)
	}
	track(failing)
	merged := start("walk:merged")
	apply(merged, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 9}.Ended())
	if _, err := store.RecordMerge(ctx, merged.ID, "alice", "u-alice", "alice", 9, "sha9"); err != nil {
		t.Fatal(err)
	}
	track(merged)
	if _, ok, err := store.SetPRState(ctx, listed(merged), record.PRUpdate{Number: 9, State: jobs.PRMerged, At: clock, Reviews: &jobs.Reviews{Count: 2}}); err != nil || !ok {
		t.Fatalf("SetPRState merged = %v, %v", ok, err)
	}
	track(merged)

	steward := start("walk:steward")
	apply(steward, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 42, Shipping: `{"head":"sha1"}`}.Ended())
	if _, ok, err := store.StewardRequeue(ctx, listed(steward), record.StewardRequeueRequest{Retry: jobs.RetryPolicy{Retries: 2, Backoff: time.Minute}, Prompt: "Fix the failing check."}); err != nil || !ok {
		t.Fatalf("StewardRequeue = %v, %v", ok, err)
	}
	track(steward)

	reviewed := start("walk:reviewed")
	apply(reviewed, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 43, Shipping: `{}`}.Ended())
	if _, ok, err := store.ActOnPRComments(ctx, listed(reviewed), jobs.CommentBatch{Through: clock, Act: jobs.PRFix, By: "lint[bot]", Bot: true, Findings: "Unused.", Retry: jobs.RetryPolicy{Retries: 1, Backoff: time.Minute}}); err != nil || !ok {
		t.Fatalf("ActOnPRComments of a bot = %v, %v", ok, err)
	}
	track(reviewed)
	apply(reviewed, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 43, Shipping: `{}`}.Ended())
	if got := reload(t, store, reviewed.ID); got.Retried[jobs.ReviewRequested] != 1 || got.PRReadThrough == nil {
		t.Fatalf("after a bot's round: %+v", got.Job)
	}
	if _, ok, err := store.ActOnPRComments(ctx, listed(reviewed), jobs.CommentBatch{Through: clock, Act: jobs.PRFix, By: "alice", Notes: []jobs.Note{{By: "alice", Comment: jobs.Comment{Body: "Rename it.", Key: jobs.PRCommentKey("github.com", "diff-1")}}}}); err != nil || !ok {
		t.Fatalf("ActOnPRComments of a person = %v, %v", ok, err)
	}
	track(reviewed)

	retried := start("walk:retried")
	failed := claimRun(t, store, retried).Run
	retry := jobs.RunEnded{Ending: jobs.Ending{Retry: jobs.RetryPolicies{jobs.RunnerLost: {Retries: 1}, jobs.RunFailed: {Retries: 1, Backoff: time.Minute}}}}
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: failed.ID, Status: runs.Failed}, retry.Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	track(retried)
	if _, err := store.QueueRun(ctx, retried.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	lost, err := store.ClaimRun(ctx, "runner-1", []string{"claude"}, clock.Add(time.Minute), nil, nil)
	if err != nil || lost == nil {
		t.Fatalf("ClaimRun = %v, %v", lost, err)
	}
	clock = clock.Add(time.Hour)
	if _, moved, err := store.ExpireLease(ctx, lost.Run.ID, retry.Ending); err != nil || !moved {
		t.Fatalf("ExpireLease = %v, %v", moved, err)
	}
	if got := track(reload(t, store, retried.ID)); got.Retried != (jobs.Retries{jobs.RunnerLost: 1, jobs.RunFailed: 1}) {
		t.Fatalf("retries = %v, want one after a failed run and one after a lost runner", got.Retried)
	}

	limited := start("walk:usage-limit")
	stopped := claimRun(t, store, limited).Run
	limit := &jobs.Limit{Harness: "Claude Code", ResetsAt: clock.Add(3 * time.Hour)}
	waits := jobs.RunEnded{Ending: jobs.Ending{Retry: jobs.RetryPolicies{jobs.UsageLimit: {Retries: 1, MaxWait: 24 * time.Hour}}, UsageLimit: limit, FailedStep: "review", Checkpoint: true}}
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: stopped.ID, Status: runs.Failed, FailedStep: "review", Checkpoint: &runnerv1.Checkpoint{FailedStep: "review", HeadSHA: "abc123"}}, waits.Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := track(reload(t, store, limited.ID)); got.Retried[jobs.UsageLimit] != 1 || !reflect.DeepEqual(got.UsageLimit, limit) || got.ResumeFromStep != "review" || got.ResumeCheckpointRun != stopped.ID {
		t.Fatalf("job = %+v, want it to wait for the limit and resume at review", got.Job)
	}

	held := start("walk:held-push")
	pushed := claimRun(t, store, held).Run
	push := &jobs.PushHeld{Step: "publish", Findings: []string{"changes protected path go.mod"}}
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: pushed.ID, Status: runs.Failed, FailedStep: "publish", Checkpoint: &runnerv1.Checkpoint{FailedStep: "publish", HeadSHA: "abc123"}}, jobs.Ending{PushHeld: push}, nil, nil); err != nil {
		t.Fatal(err)
	}
	track(held)
	if got := reload(t, store, held.ID); !reflect.DeepEqual(got.PushHeld, push) {
		t.Fatalf("held push = %+v, want %+v", got.PushHeld, push)
	}
	if _, err := store.AllowHeldPush(ctx, held.ID, "alice", "", "publish"); err != nil {
		t.Fatal(err)
	}
	track(held)
	if got := reload(t, store, held.ID); got.PushHeld != nil || got.PushAllowedBy != "alice" || !reflect.DeepEqual(got.PushAllowed, push.Findings) {
		t.Fatalf("allowed push = %+v", got.Job)
	}

	ended := start("walk:ended")
	run := claimRun(t, store, ended).Run
	if _, _, err := store.CompleteRun(ctx, record.Completion{RunID: run.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.Done).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	track(ended)

	for _, kind := range []eventsv1.Type{
		eventsv1.JobCreated, eventsv1.RunStarted, eventsv1.RunEnded, eventsv1.JobCannotRun, eventsv1.QueueTimedOut, eventsv1.InputAdded,
		eventsv1.GateApproved, eventsv1.GateDenied, eventsv1.GateSentBack, eventsv1.GateTimedOut, eventsv1.JobCancelled, eventsv1.JobRunAgain,
		eventsv1.PRSeen, eventsv1.PRMerged, eventsv1.ChecksSeen, eventsv1.StewardRequeued, eventsv1.PRCommented,
	} {
		if !seen[kind] {
			t.Errorf("no job in the walk logged a %s event", kind)
		}
	}
	return ids
}

func checkTouches(t *testing.T, store *Store, jobID string, want int) {
	t.Helper()
	touches, err := store.TouchesOf(t.Context(), []string{jobID})
	if err != nil || len(touches) != want {
		t.Fatalf("touches of %s = %v, %v, want %d", jobID, touches, err, want)
	}
}

func TestEveryChangeToAJobAppendsAnEvent(t *testing.T) {
	everyEvent(t, openStore(t))
}

func TestARunStartsAsAnEventOnItsJob(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "walk:started")
	before := reload(t, store, job.ID)
	claim := claimRun(t, store, job)

	records, err := store.Events(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := records[len(records)-1]
	if last.Type != eventsv1.RunStarted || !strings.Contains(string(last.Body), claim.Run.ID) {
		t.Fatalf("last event = %s %s, want run.started naming %s", last.Type, last.Body, claim.Run.ID)
	}
	if !claim.Job.UpdatedAt.After(before.UpdatedAt) || claim.Job.UpdatedAt != reload(t, store, job.ID).UpdatedAt {
		t.Fatalf("claim's updated_at = %v, job's was %v", claim.Job.UpdatedAt, before.UpdatedAt)
	}
}
