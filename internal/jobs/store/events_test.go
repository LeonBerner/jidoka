package jobstore

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func eventTypes(records []eventsv1.Record) []eventsv1.Type {
	types := make([]eventsv1.Type, len(records))
	for i, record := range records {
		types[i] = record.Type
	}
	return types
}

func TestAJobsEventsRecordItsLifeInOrderAndKeepEveryGate(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })

	job := createJob(t, store, "api:life")
	pauseAtGate(t, store, job, jobs.Gate{Step: "approve-spec", Message: "Build this spec?"}, nil, true)
	if _, err := store.ApproveGate(ctx, job.ID, "alice", "looks right", "implement"); err != nil {
		t.Fatal(err)
	}
	pauseAtGate(t, store, job, jobs.Gate{Step: "review", Message: "Ship it?"}, nil, true)
	if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Rerun(ctx, job.ID, "bob"); err != nil {
		t.Fatal(err)
	}

	records, err := store.Events(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []eventsv1.Type{
		eventsv1.JobCreated, eventsv1.RunStarted, eventsv1.RunEnded, eventsv1.GateApproved,
		eventsv1.RunStarted, eventsv1.RunEnded, eventsv1.JobCancelled, eventsv1.JobRunAgain,
	}
	if got := eventTypes(records); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	for i, record := range records {
		if record.Seq != int64(i+1) || record.Version != 1 || !record.At.Equal(now) {
			t.Errorf("record %d = seq %d, version %d, at %v", i, record.Seq, record.Version, record.At)
		}
	}
	actors := []string{"alice", "jidoka", "jidoka", "alice", "jidoka", "jidoka", "alice", "bob"}
	for i, record := range records {
		if record.Actor != actors[i] {
			t.Errorf("record %d actor = %q, want %q", i, record.Actor, actors[i])
		}
	}

	// The job columns hold only the last gate, but the log holds both.
	var approved eventsv1.Approved
	if err := json.Unmarshal(records[3].Body, &approved); err != nil {
		t.Fatal(err)
	}
	if approved.Step != "approve-spec" || approved.Reason != "looks right" || approved.NextStep != "implement" || approved.From != "waiting" || approved.To != "working" {
		t.Errorf("gate.approved = %+v", approved)
	}
	var second eventsv1.Ended
	if err := json.Unmarshal(records[5].Body, &second); err != nil {
		t.Fatal(err)
	}
	if second.Gate == nil || second.Gate.Step != "review" || second.Status != "waiting" || second.Run == "" {
		t.Errorf("second run.ended = %+v", second)
	}
}

func TestEventsAppendedAtTheSameTimeNeverLeaveAGapOrADuplicate(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	job := createJob(t, store, "api:concurrent")

	const writers = 24
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := store.AddInput(ctx, job.ID, Input{Kind: EntryComment, Author: "alice", Body: "more", SourceKey: fmt.Sprintf("comment:%d", i)})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("AddInput: %v", err)
		}
	}

	records, err := store.Events(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != writers+1 {
		t.Fatalf("%d events, want %d", len(records), writers+1)
	}
	for i, record := range records {
		if record.Seq != int64(i+1) {
			t.Fatalf("event %d has seq %d: the sequence has a gap or a duplicate", i, record.Seq)
		}
	}
}

func TestADeletedJobLeavesNoEvents(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	job := createJob(t, store, "api:deleted")
	if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	records, err := store.Events(ctx, job.ID)
	if err != nil || len(records) != 0 {
		t.Fatalf("Events after delete = %v, %v", records, err)
	}
}
