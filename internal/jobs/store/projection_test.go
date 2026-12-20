package jobstore

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// checkProjection fails unless the job's row and touches are what its events alone
// project, and returns the projection's JSON.
func checkProjection(t *testing.T, store *Store, jobID string) string {
	t.Helper()
	rows, err := store.pool.ListJobEvents(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := project(rows)
	if err != nil {
		t.Fatal(err)
	}
	live, err := readSnapshot(t.Context(), store.pool, jobID)
	if err != nil {
		t.Fatal(err)
	}
	want, err := projected.encode()
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := live.encode(); got != want {
		t.Fatalf("job %s after %d events: the live tables differ from the projection of its log\n  live:      %s\n  projected: %s", jobID, len(rows), got, want)
	}
	return want
}

// everyEvent drives jobs through every event type the log has, checking after each
// change that the job's events alone still project to its live state. It returns the
// job IDs, and the touches' job.
func everyEvent(t *testing.T, store *Store) (ids []string, touched string) {
	t.Helper()
	ctx := t.Context()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	clock := t0
	store.SetClock(func() time.Time { clock = clock.Add(time.Minute); return clock })
	seen := map[eventsv1.Type]bool{}
	track := func(job Job) Job {
		t.Helper()
		checkProjection(t, store, job.ID)
		rows, err := store.pool.ListJobEvents(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			seen[eventsv1.Type(row.Type)] = true
		}
		return job
	}
	start := func(key string) Job {
		t.Helper()
		job := track(createJob(t, store, key))
		ids = append(ids, job.ID)
		return job
	}
	apply := func(job Job, event jobs.Event) {
		t.Helper()
		if _, ok, err := store.Apply(ctx, job.ID, event); err != nil || !ok {
			t.Fatalf("Apply(%s) = %v, %v", event, ok, err)
		}
		track(job)
	}
	listed := func(job Job) Job {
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
		return Job{}
	}

	gated := start("project:gates")
	pauseAtGate(t, store, gated, jobs.Gate{Step: "approve-spec", Message: "Build this?"}, nil, true)
	track(gated)
	if _, err := store.ApproveGate(ctx, gated.ID, "alice", "looks right", "implement", ""); err != nil {
		t.Fatal(err)
	}
	track(gated)
	pauseAtGate(t, store, gated, jobs.Gate{Step: "review", Message: "Ship it?"}, new(int64(60_000)), true)
	track(gated)
	if _, err := store.DenyGate(ctx, gated.ID, "alice", "not like this"); err != nil {
		t.Fatal(err)
	}
	track(gated)

	timed := start("project:timeout")
	timeoutAt := clock.Add(time.Hour)
	pauseAtGate(t, store, timed, jobs.Gate{Step: "approve", Message: "Go?", TimeoutAt: &timeoutAt}, nil, true)
	if _, applied, err := store.ExpireGate(ctx, timed.ID, timeoutAt.Add(time.Minute)); err != nil || !applied {
		t.Fatalf("ExpireGate = %v, %v", applied, err)
	}
	track(timed)

	cancelled := start("project:cancel")
	claimRun(t, store, cancelled)
	track(cancelled)
	if _, err := store.Cancel(ctx, cancelled.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	track(cancelled)

	stuck := start("project:cannot-run")
	apply(stuck, jobs.CannotRun{Reason: `Pipeline "fix" is not in the factory.`})

	unclaimed := start("project:queue-timeout")
	waited, err := store.QueueRun(ctx, unclaimed.ID, "claude", nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TimeOutQueue(ctx, waited.ID, jobs.QueueTimedOut{Timeout: time.Minute, Reason: "no runner was online"}, waited.QueueTimeoutAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	track(unclaimed)

	// A reply waits for the next run of a job whose run is active, so the run that
	// ends runs the job again.
	replied := start("project:reply")
	running := claimRun(t, store, replied).Run
	if _, err := store.Reply(ctx, replied.ID, "bob", "", []jobs.Comment{{Body: "Rename it."}}); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	track(replied)
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: running.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.Done), nil, nil); err != nil {
		t.Fatal(err)
	}
	track(replied)

	// A pull request seen open, then checks pending and merged, then a reply and a rerun.
	// The reply and the rerun release the merged pull request and count the person's time.
	shipped := start("project:ship")
	apply(shipped, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended())
	if _, ok, err := store.SetPRState(ctx, listed(shipped), PRUpdate{Number: 7, State: jobs.PROpen, At: clock, OpenedAt: t0}); err != nil || !ok {
		t.Fatalf("SetPRState = %v, %v", ok, err)
	}
	track(shipped)
	if _, ok, err := store.SetShipping(ctx, listed(shipped), Shipped{Shipping: `{"updates":1}`}); err != nil || !ok {
		t.Fatalf("SetShipping = %v, %v", ok, err)
	}
	track(shipped)
	if _, err := store.Reply(ctx, shipped.ID, "alice", "", []jobs.Comment{{Body: "Rename it."}}); err != nil {
		t.Fatal(err)
	}
	track(shipped)
	touched = shipped.ID
	checkTouches(t, store, shipped.ID, 1)
	apply(shipped, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: `{}`}.Ended())
	if _, ok, err := store.SetShipping(ctx, listed(shipped), Shipped{Merged: true, At: clock, Message: "Merged.", Reviews: &jobs.Reviews{Count: 1, First: &t0}}); err != nil || !ok {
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

	// Checks that fail, and a pull request that merges outside Jidoka.
	failing := start("project:checks-failed")
	apply(failing, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 8, Shipping: `{}`}.Ended())
	if _, ok, err := store.SetShipping(ctx, listed(failing), Shipped{Failed: true, Message: "Check test failed."}); err != nil || !ok {
		t.Fatalf("SetShipping failed = %v, %v", ok, err)
	}
	track(failing)
	merged := start("project:merged")
	apply(merged, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 9}.Ended())
	if _, err := store.RecordMerge(ctx, merged.ID, "alice", "u-alice", "alice", 9, "sha9"); err != nil {
		t.Fatal(err)
	}
	track(merged)
	if _, ok, err := store.SetPRState(ctx, listed(merged), PRUpdate{Number: 9, State: jobs.PRMerged, At: clock, Reviews: &jobs.Reviews{Count: 2}}); err != nil || !ok {
		t.Fatalf("SetPRState merged = %v, %v", ok, err)
	}
	track(merged)

	steward := start("project:steward")
	apply(steward, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 42, Shipping: `{"head":"sha1"}`}.Ended())
	if _, ok, err := store.StewardRequeue(ctx, listed(steward), StewardRequeueRequest{Retry: jobs.RetryPolicy{Retries: 2, Backoff: time.Minute}, Prompt: "Fix the failing check."}); err != nil || !ok {
		t.Fatalf("StewardRequeue = %v, %v", ok, err)
	}
	track(steward)

	reviewed := start("project:reviewed")
	apply(reviewed, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 43, Shipping: `{}`}.Ended())
	if _, ok, err := store.ActOnPRComments(ctx, listed(reviewed), jobs.PRComments{Through: clock, Act: jobs.PRFix, By: "lint[bot]", Bot: true, Findings: "Unused.", Retry: jobs.RetryPolicy{Retries: 1, Backoff: time.Minute}}); err != nil || !ok {
		t.Fatalf("ActOnPRComments of a bot = %v, %v", ok, err)
	}
	track(reviewed)
	apply(reviewed, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 43, Shipping: `{}`}.Ended())
	if got := reload(t, store, reviewed.ID); got.Retried[jobs.ReviewRequested] != 1 || got.PRReadThrough == nil {
		t.Fatalf("after a bot's round: %+v", got.Job)
	}
	if _, ok, err := store.ActOnPRComments(ctx, listed(reviewed), jobs.PRComments{Through: clock, Act: jobs.PRFix, By: "alice", Notes: []jobs.Note{{By: "alice", Comment: jobs.Comment{Body: "Rename it.", Key: jobs.PRCommentKey("github.com", "diff-1")}}}}); err != nil || !ok {
		t.Fatalf("ActOnPRComments of a person = %v, %v", ok, err)
	}
	track(reviewed)

	// A run that fails and retries after a wait, and the retry, whose runner's lease runs out.
	retried := start("project:retried")
	failed := claimRun(t, store, retried).Run
	retry := jobs.RunEnded{Retry: jobs.RetryPolicies{jobs.RunnerLost: {Retries: 1}, jobs.RunFailed: {Retries: 1, Backoff: time.Minute}}}
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: failed.ID, Status: runs.Failed}, retry, nil, nil); err != nil {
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
	if _, moved, err := store.ExpireLease(ctx, lost.Run.ID, retry); err != nil || !moved {
		t.Fatalf("ExpireLease = %v, %v", moved, err)
	}
	if got := track(reload(t, store, retried.ID)); got.Retried != (jobs.Retries{jobs.RunnerLost: 1, jobs.RunFailed: 1}) {
		t.Fatalf("retries = %v, want one after a failed run and one after a lost runner", got.Retried)
	}

	// A run a usage limit stopped, which waits for the limit and resumes at the step that hit it.
	limited := start("project:usage-limit")
	stopped := claimRun(t, store, limited).Run
	limit := &jobs.Limit{Harness: "Claude Code", ResetsAt: clock.Add(3 * time.Hour)}
	waits := jobs.RunEnded{Retry: jobs.RetryPolicies{jobs.UsageLimit: {Retries: 1, MaxWait: 24 * time.Hour}}, UsageLimit: limit, FailedStep: "review", Checkpoint: true}
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: stopped.ID, Status: runs.Failed, FailedStep: "review", Checkpoint: &runnerv1.Checkpoint{FailedStep: "review", HeadSHA: "abc123"}}, waits, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := track(reload(t, store, limited.ID)); got.Retried[jobs.UsageLimit] != 1 || !reflect.DeepEqual(got.UsageLimit, limit) || got.ResumeFromStep != "review" || got.ResumeCheckpointRun != stopped.ID {
		t.Fatalf("job = %+v, want it to wait for the limit and resume at review", got.Job)
	}

	held := start("project:held-push")
	pushed := claimRun(t, store, held).Run
	push := &jobs.PushHeld{Step: "publish", Findings: []string{"changes protected path go.mod"}}
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: pushed.ID, Status: runs.Failed, FailedStep: "publish", Checkpoint: &runnerv1.Checkpoint{FailedStep: "publish", HeadSHA: "abc123"}}, jobs.RunEnded{PushHeld: push}, nil, nil); err != nil {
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
	if got := reload(t, store, held.ID); got.PushHeld != nil || got.PushAllowedBy != "alice" {
		t.Fatalf("allowed push = %+v", got.Job)
	}

	ended := start("project:ended")
	run := claimRun(t, store, ended).Run
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: run.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.Done), nil, nil); err != nil {
		t.Fatal(err)
	}
	track(ended)

	for _, kind := range []eventsv1.Type{
		eventsv1.JobCreated, eventsv1.RunStarted, eventsv1.RunEnded, eventsv1.JobCannotRun, eventsv1.QueueTimedOut, eventsv1.InputAdded,
		eventsv1.GateApproved, eventsv1.GateDenied, eventsv1.GateTimedOut, eventsv1.JobCancelled, eventsv1.JobRunAgain,
		eventsv1.PRSeen, eventsv1.PRMerged, eventsv1.ChecksSeen, eventsv1.StewardRequeued, eventsv1.PRCommented,
	} {
		if !seen[kind] {
			t.Errorf("no job in the walk logged a %s event", kind)
		}
	}
	return ids, touched
}

func checkTouches(t *testing.T, store *Store, jobID string, want int) {
	t.Helper()
	touches, err := store.pool.ListJobTouches(t.Context(), jobID)
	if err != nil || len(touches) != want {
		t.Fatalf("touches of %s = %v, %v, want %d", jobID, touches, err, want)
	}
}

// Every change to a job's row or touches is in the same transaction as an event whose
// snapshot holds the result. So the board, the job page and the stats can be rebuilt from
// the log alone.
func TestEveryJobProjectsFromItsEventsAlone(t *testing.T) {
	everyEvent(t, openStore(t))
}

func TestARunStartsAsAnEventOnItsJob(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "project:started")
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

func TestRebuildProjectionsRestoresRowsAndTouchesFromTheLog(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	ids, touched := everyEvent(t, store)

	original := map[string]string{}
	for _, id := range ids {
		original[id] = checkProjection(t, store, id)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.q().ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	// Scramble the rows and the touches of some jobs, delete the row of one, and
	// leave the rest alone.
	scrambled := []string{ids[0], ids[1], ids[2], ids[3]}
	for _, id := range scrambled[:3] {
		exec(`UPDATE jobs SET state='failed', title='scrambled', pr_number=99, gate_step='nowhere', steward_retries=5 WHERE id=?`, id)
	}
	exec(`DELETE FROM jobs WHERE id=?`, scrambled[3])
	exec(`DELETE FROM human_touches WHERE job_id=?`, touched)
	exec(`INSERT INTO human_touches(job_id, kind, author, at) VALUES(?, 'reply', 'mallory', '2026-01-01T00:00:00Z')`, ids[4])
	changed := len(scrambled) + 2
	// A job whose log predates snapshots is left as it is, even when it is wrong.
	old := ids[len(ids)-1]
	exec(`UPDATE job_events SET job='' WHERE job_id=?`, old)
	exec(`UPDATE jobs SET title='left alone' WHERE id=?`, old)

	got, err := store.RebuildProjections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Rebuilt{Jobs: len(ids), Changed: changed, Skipped: 1}); got != want {
		t.Fatalf("RebuildProjections = %+v, want %+v", got, want)
	}
	for _, id := range ids {
		live, err := readSnapshot(ctx, store.pool, id)
		if err != nil {
			t.Fatal(err)
		}
		encoded, _ := live.encode()
		if id == old {
			if live.Job.Title != "left alone" {
				t.Errorf("job %s, whose log predates snapshots, was rebuilt: title = %q", id, live.Job.Title)
			}
			continue
		}
		if encoded != original[id] {
			t.Errorf("job %s was not restored\n  got:  %s\n  want: %s", id, encoded, original[id])
		}
	}

	again, err := store.RebuildProjections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Rebuilt{Jobs: len(ids), Skipped: 1}); again != want {
		t.Fatalf("a second RebuildProjections = %+v, want %+v", again, want)
	}
}

// A rebuild writes the log's last snapshot, so it must write every column of it.
func TestRestoreWritesEveryColumnOfARow(t *testing.T) {
	store := openStore(t)
	var row sqlitedb.Job
	value := reflect.ValueOf(&row).Elem()
	for i := range value.NumField() {
		name, field := value.Type().Field(i).Name, value.Field(i)
		switch field.Interface().(type) {
		case string:
			field.SetString(strings.ToLower(name))
		case int64:
			field.SetInt(int64(i + 1))
		case float64:
			field.SetFloat(float64(i) + 0.5)
		case sql.NullString:
			field.Set(reflect.ValueOf(sql.NullString{String: strings.ToLower(name), Valid: true}))
		case sql.NullInt64:
			field.Set(reflect.ValueOf(sql.NullInt64{Int64: int64(i + 1), Valid: true}))
		default:
			t.Fatalf("jobs.%s has type %s, which this test does not fill", name, field.Type())
		}
	}
	row.Seq = 0
	want := snapshot{Job: row, Touches: []sqlitedb.HumanTouch{{JobID: row.ID, Kind: "rerun", Author: "bob", At: "2026-01-01T00:00:00Z"}}}

	if err := store.inTx(t.Context(), func(tx transaction) error { return restore(t.Context(), tx, want) }); err != nil {
		t.Fatal(err)
	}
	got, err := readSnapshot(t.Context(), store.pool, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored %+v, want %+v", got, want)
	}
}

func TestProjectIsTheLastSnapshotOfTheLog(t *testing.T) {
	snap := func(title string) string {
		encoded, err := snapshot{Job: sqlitedb.Job{ID: "j_1", Title: title}}.encode()
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	log := []sqlitedb.JobEvent{{JobID: "j_1", Seq: 1, Job: snap("first")}, {JobID: "j_1", Seq: 2, Job: snap("second")}}
	got, err := project(log)
	if err != nil || got.Job.Title != "second" {
		t.Fatalf("project = %+v, %v, want the second snapshot", got, err)
	}

	old := []sqlitedb.JobEvent{{JobID: "j_old", Seq: 1, Job: snap("first")}, {JobID: "j_old", Seq: 2}}
	if _, err := project(old); err == nil || !strings.Contains(err.Error(), "j_old") {
		t.Fatalf("project of a log that predates snapshots = %v, want an error naming the job", err)
	}
	if _, err := project(nil); err == nil {
		t.Fatal("project of no events returned no error")
	}
	renamed := []sqlitedb.JobEvent{{JobID: "j_1", Seq: 1, Job: `{"job":{"OldColumn":"x"},"touches":[]}`}}
	if _, err := project(renamed); err == nil || !strings.Contains(fmt.Sprint(err), "OldColumn") {
		t.Fatalf("project of a snapshot with a column the row no longer has = %v, want an error naming it", err)
	}
}
