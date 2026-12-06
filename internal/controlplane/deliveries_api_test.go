package controlplane

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestGetJobShowsWhatItCouldNotSendAndLeavesOutWhatArrived(t *testing.T) {
	f := newFixture(t)
	job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "github", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default",
		CreatedBy: "alice", SourceKey: "github:issue:9", IssueNumber: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.Apply(t.Context(), job.ID, jobs.RunEnded{Status: runs.Failed, Reason: "exit 1"}); err != nil {
		t.Fatal(err)
	}
	rows, err := f.store.Deliveries(t.Context(), job.ID)
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	greeting, failing, refused := rows[0], rows[1], rows[2]
	retryAt := time.Now().Add(time.Minute).UTC().Truncate(time.Second)

	// The greeting arrived. One comment failed once and will be tried again. The webhook was refused for good.
	if err := f.store.MarkDelivered(t.Context(), greeting.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.RetryDelivery(t.Context(), failing.ID, "502 Bad Gateway", retryAt); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DropDelivery(t.Context(), refused.ID, "404 Not Found"); err != nil {
		t.Fatal(err)
	}

	got := f.jobDetail(t, job.ID).Deliveries
	if len(got) != 2 {
		t.Fatalf("deliveries = %v, want the retried one and the refused one", got)
	}
	retried, dropped := got[0], got[1]
	if retried.Kind != "message" || retried.Attempts != 1 || retried.LastError != "502 Bad Gateway" || retried.GivenUp || !retried.NextAttemptAt.AsTime().Equal(retryAt) {
		t.Fatalf("retried = %v", retried)
	}
	if dropped.Kind != "webhook" || dropped.LastError != "404 Not Found" || !dropped.GivenUp || dropped.NextAttemptAt != nil {
		t.Fatalf("dropped = %v", dropped)
	}
}

func TestGetJobHasNoDeliveriesForAJobThatSendsNothing(t *testing.T) {
	f := newFixture(t)
	job := f.assign(t, "no-outbox")
	if got := f.jobDetail(t, job.ID).Deliveries; len(got) != 0 {
		t.Fatalf("deliveries = %v", got)
	}
}
