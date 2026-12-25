package jobstore

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func issueJob(t *testing.T, store *Store, number int) record.Job {
	t.Helper()
	// Its key is not "<source>:<issue>", so it is not a tracker's job and owes its tracker nothing.
	issue := request(fmt.Sprintf("issue:%d", number))
	issue.Source, issue.IssueNumber = "github", number
	job, created, err := store.CreateJob(t.Context(), issue)
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

func deliveries(t *testing.T, store *Store, jobID string) []record.Delivery {
	t.Helper()
	rows, err := store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestAnIssueJobOwesItsGreetingAndEachMessageAfterIt(t *testing.T) {
	store := openStore(t)
	job := issueJob(t, store, 9)
	rows := deliveries(t, store, job.ID)
	if len(rows) != 1 || rows[0].Kind != record.DeliverMessage || rows[0].Key != job.ID+":1:message:0" || rows[0].DeliveredAt != nil {
		t.Fatalf("rows = %+v", rows)
	}
	var greeting record.IssueMessage
	if err := rows[0].Decode(&greeting); err != nil || greeting != (record.IssueMessage{Repo: "owner/repo", Number: 9, Body: "Working on this as job " + job.ID + "."}) {
		t.Fatalf("greeting = %+v, err = %v", greeting, err)
	}

	if _, _, err := store.apply(t.Context(), job.ID, jobs.RunEnded{Status: runs.Failed, Ending: jobs.Ending{Reason: "exit 1", PR: &jobs.PR{Number: 42}}}); err != nil {
		t.Fatal(err)
	}
	rows = deliveries(t, store, job.ID)
	if len(rows) != 3 || rows[1].Kind != record.DeliverMessage || rows[2].Kind != record.DeliverWebhook {
		t.Fatalf("rows = %+v", rows)
	}
	seq, err := store.LastEventSeq(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The event's own append is effect 0, so the message is effect 1.
	if want := job.ID + ":2:message:1"; seq != 2 || rows[1].Key != want {
		t.Fatalf("message key = %q, want %q (last seq %d)", rows[1].Key, want, seq)
	}
}

func TestAJobWithNoIssueOwesNoMessage(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "run:web-1")
	if _, _, err := store.apply(t.Context(), job.ID, jobs.RunEnded{Status: runs.Failed, Ending: jobs.Ending{Reason: "exit 1"}}); err != nil {
		t.Fatal(err)
	}
	for _, row := range deliveries(t, store, job.ID) {
		if row.Kind == record.DeliverMessage {
			t.Fatalf("a job with no issue owes %+v", row)
		}
	}
}

func TestANoticeNamesTheJobAndTheGateMessageAndNothingElse(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "run:gate-1")
	_, _, err := store.apply(t.Context(), job.ID, jobs.RunEnded{Status: runs.Waiting, Ending: jobs.Ending{Gate: &jobs.Pause{Step: "approve", Message: "Ship it?", Details: "SECRET_DETAILS", Timeout: time.Hour}, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "SECRET_OUTPUT"}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := deliveries(t, store, job.ID)
	if len(rows) != 1 || rows[0].Kind != record.DeliverWebhook {
		t.Fatalf("rows = %+v", rows)
	}
	var got record.Notice
	if err := rows[0].Decode(&got); err != nil {
		t.Fatal(err)
	}
	want := record.Notice{Reason: jobs.NotifyGate, JobID: job.ID, Title: "Title", Repo: "owner/repo", State: jobs.Waiting, CreatedBy: "alice", GateMessage: "Ship it?"}
	if got != want {
		t.Fatalf("notice = %+v, want %+v", got, want)
	}
	for _, secret := range []string{"SECRET_DETAILS", "SECRET_OUTPUT", "Do the work"} {
		if strings.Contains(string(rows[0].Payload), secret) {
			t.Fatalf("payload leaks %q: %s", secret, rows[0].Payload)
		}
	}
}

func TestTriggerRowsAreKeyedBySourceKey(t *testing.T) {
	store := openStore(t)
	parent := createJob(t, store, "pt-outbox")
	claim := claimRun(t, store, parent)
	trigger := record.Trigger{
		SourceKey: "trigger:" + claim.Run.ID + ":deploy", ParentJobID: parent.ID, Pipeline: "deploy", Repo: parent.Repo,
		Prompt: "Deploy", Vars: map[string]string{"environment": "staging"}, SourceURL: "https://example.test/#/jobs/" + parent.ID, CreatedBy: record.OriginTrigger,
	}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Succeeded},
		jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done"}, StepTriggers: true}, []record.Trigger{trigger}, nil); err != nil {
		t.Fatal(err)
	}
	rows := deliveries(t, store, parent.ID)
	if len(rows) != 1 || rows[0].Kind != record.DeliverTrigger || rows[0].Key != trigger.SourceKey {
		t.Fatalf("rows = %+v", rows)
	}
	var got record.Trigger
	if err := rows[0].Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.SourceKey != trigger.SourceKey || got.Pipeline != "deploy" || got.Vars["environment"] != "staging" || got.CreatedBy != record.OriginTrigger || got.ParentJobID != parent.ID {
		t.Fatalf("trigger = %+v", got)
	}
}

func TestATriggerWithoutASourceKeyOrPipelineIsRefused(t *testing.T) {
	for name, trigger := range map[string]record.Trigger{
		"no source key": {Pipeline: "deploy"},
		"no pipeline":   {SourceKey: "trigger:run:deploy"},
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			parent := createJob(t, store, "pt-invalid")
			claim := claimRun(t, store, parent)
			trigger.ParentJobID = parent.ID
			_, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Succeeded},
				jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done"}, StepTriggers: true}, []record.Trigger{trigger}, nil)
			if err == nil {
				t.Fatal("the invalid trigger was written")
			}
			if got := reload(t, store, parent.ID); got.State != jobs.Working || len(deliveries(t, store, parent.ID)) != 0 {
				t.Fatalf("a refused trigger changed the job: %+v", got)
			}
		})
	}
}

func TestARolledBackEventLeavesNoRow(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "run:rollback-1")
	boom := errors.New("boom")
	err := store.inTx(t.Context(), func(tx transaction) error {
		current, err := loadJobForUpdate(t.Context(), tx, job.ID)
		if err != nil {
			return err
		}
		if _, err = store.decide(t.Context(), tx, current, jobs.CannotRun{Reason: "no pipeline"}, linked{}, store.now()); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if rows := deliveries(t, store, job.ID); len(rows) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Working {
		t.Fatalf("job = %+v", got)
	}
}

func TestAClaimedRowIsNotDueAgainUntilTheClaimEnds(t *testing.T) {
	store := openStore(t)
	job := issueJob(t, store, 9)
	now := time.Now()

	early, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(-time.Hour), time.Minute, 10)
	if err != nil || len(early) != 0 {
		t.Fatalf("a row before its time was claimed: %+v, %v", early, err)
	}
	claimed, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(time.Second), time.Minute, 10)
	if err != nil || len(claimed) != 1 || claimed[0].JobID != job.ID {
		t.Fatalf("claimed = %+v, err = %v", claimed, err)
	}
	if other, err := store.ClaimDeliveries(t.Context(), record.DeliverWebhook, now.Add(time.Second), time.Minute, 10); err != nil || len(other) != 0 {
		t.Fatalf("another kind claimed %+v, %v", other, err)
	}
	again, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(30*time.Second), time.Minute, 10)
	if err != nil || len(again) != 0 {
		t.Fatalf("a held row was claimed again: %+v, %v", again, err)
	}
	lapsed, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(2*time.Minute), time.Minute, 10)
	if err != nil || len(lapsed) != 1 || lapsed[0].ID != claimed[0].ID {
		t.Fatalf("a row whose claim ran out was not claimed: %+v, %v", lapsed, err)
	}
}

func TestTwoWorkersNeverClaimOneRow(t *testing.T) {
	store := openStore(t)
	const jobsCount = 8
	for i := range jobsCount {
		issueJob(t, store, i+1)
	}
	now := time.Now().Add(time.Second)
	var mu sync.Mutex
	taken := map[int64]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now, time.Minute, jobsCount)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, row := range claimed {
				taken[row.ID]++
			}
		}()
	}
	wg.Wait()
	if len(taken) != jobsCount {
		t.Fatalf("claimed %d of %d rows", len(taken), jobsCount)
	}
	for id, times := range taken {
		if times != 1 {
			t.Fatalf("row %d was claimed %d times", id, times)
		}
	}
}

func TestAFailedAttemptIsCountedAndKeptAndADeliveredRowIsDone(t *testing.T) {
	store := openStore(t)
	job := issueJob(t, store, 9)
	now := time.Now().Add(time.Second)
	row, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now, time.Minute, 1)
	if err != nil || len(row) != 1 {
		t.Fatalf("claim = %+v, %v", row, err)
	}

	next := now.Add(4 * time.Second)
	if err := store.RetryDelivery(t.Context(), row[0], "GitHub is down", next); err != nil {
		t.Fatal(err)
	}
	got := deliveries(t, store, job.ID)[0]
	if got.Attempts != 1 || got.LastError != "GitHub is down" || !got.NextAttemptAt.Equal(next) || got.DeliveredAt != nil {
		t.Fatalf("row = %+v, want one attempt due at %s", got, next)
	}

	if err := store.MarkDelivered(t.Context(), row[0]); err != nil {
		t.Fatal(err)
	}
	got = deliveries(t, store, job.ID)[0]
	if got.DeliveredAt == nil || got.LastError != "" || got.Attempts != 1 {
		t.Fatalf("row = %+v", got)
	}
	if due, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(24*time.Hour), time.Minute, 10); err != nil || len(due) != 0 {
		t.Fatalf("a delivered row is due: %+v, %v", due, err)
	}
}

func TestADroppedRowKeepsWhyAndIsNeverDueAgain(t *testing.T) {
	store := openStore(t)
	job := issueJob(t, store, 9)
	row, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, time.Now().Add(time.Second), time.Minute, 1)
	if err != nil || len(row) != 1 {
		t.Fatalf("claim = %+v, %v", row, err)
	}
	if err := store.DropDelivery(t.Context(), row[0], "issue was deleted"); err != nil {
		t.Fatal(err)
	}
	got := deliveries(t, store, job.ID)[0]
	if got.DeliveredAt == nil || got.LastError != "issue was deleted" {
		t.Fatalf("row = %+v", got)
	}
	if due, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, time.Now().Add(24*time.Hour), time.Minute, 10); err != nil || len(due) != 0 {
		t.Fatalf("a dropped row is due: %+v, %v", due, err)
	}
}

func TestALateRetryOrDropLeavesTheNextClaimStanding(t *testing.T) {
	for name, late := range map[string]func(*Store, record.Delivery) error{
		"retry": func(store *Store, row record.Delivery) error {
			return store.RetryDelivery(t.Context(), row, "timed out", row.NextAttemptAt.Add(time.Second))
		},
		"drop": func(store *Store, row record.Delivery) error {
			return store.DropDelivery(t.Context(), row, "issue was deleted")
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			job := issueJob(t, store, 9)
			now := time.Now().Add(time.Second)
			first, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now, time.Minute, 1)
			if err != nil || len(first) != 1 {
				t.Fatalf("first claim = %+v, %v", first, err)
			}
			second, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(time.Minute), time.Minute, 1)
			if err != nil || len(second) != 1 {
				t.Fatalf("second claim = %+v, %v", second, err)
			}

			if err := late(store, first[0]); err != nil {
				t.Fatal(err)
			}
			if got := deliveries(t, store, job.ID)[0]; got.Attempts != 0 || got.LastError != "" || got.DeliveredAt != nil || !got.NextAttemptAt.Equal(second[0].NextAttemptAt) {
				t.Fatalf("row = %+v, want it as the second claim left it", got)
			}
			if third, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now.Add(time.Minute+time.Second), time.Minute, 1); err != nil || len(third) != 0 {
				t.Fatalf("a third worker claimed %+v, %v while the second claim stands", third, err)
			}
			if err := store.MarkDelivered(t.Context(), second[0]); err != nil {
				t.Fatal(err)
			}
			if got := deliveries(t, store, job.ID)[0]; got.DeliveredAt == nil || got.LastError != "" {
				t.Fatalf("row = %+v, want the second worker's delivery recorded", got)
			}
		})
	}
}

func TestDeleteJobDeletesItsRows(t *testing.T) {
	store := openStore(t)
	job := issueJob(t, store, 9)
	if _, _, err := store.apply(t.Context(), job.ID, jobs.RunEnded{Status: runs.Failed, Ending: jobs.Ending{Reason: "exit 1"}}); err != nil {
		t.Fatal(err)
	}
	if len(deliveries(t, store, job.ID)) == 0 {
		t.Fatal("the job owes nothing")
	}
	if err := store.DeleteJob(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if rows := deliveries(t, store, job.ID); len(rows) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestSettlingADeliveryReportsItsJobAsChanged(t *testing.T) {
	store := openStore(t)
	job := issueJob(t, store, 9)
	now := time.Now().Add(time.Second)
	row, err := store.ClaimDeliveries(t.Context(), record.DeliverMessage, now, time.Minute, 1)
	if err != nil || len(row) != 1 {
		t.Fatalf("claim = %+v, %v", row, err)
	}
	seen := changes(store)
	settle := []func() error{
		func() error { return store.RetryDelivery(t.Context(), row[0], "GitHub is down", now.Add(time.Second)) },
		func() error { return store.DropDelivery(t.Context(), row[0], "issue was deleted") },
		func() error { return store.MarkDelivered(t.Context(), row[0]) },
	}
	for i, write := range settle {
		*seen = nil
		if err := write(); err != nil {
			t.Fatal(err)
		}
		if got, want := fmt.Sprint(*seen), fmt.Sprint([]string{job.ID + "/"}); got != want {
			t.Fatalf("write %d reported %v, want %v", i, got, want)
		}
	}
}
