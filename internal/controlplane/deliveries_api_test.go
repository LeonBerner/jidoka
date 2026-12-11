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
	if err != nil {
		t.Fatal(err)
	}
	// The job comes from a GitHub issue, so it owes the issue two comments, the tracker
	// its start and its failure, the webhook its failure, and its forge the drop of its
	// screenshots branch.
	byKind := map[string][]jobstore.Delivery{}
	for _, row := range rows {
		byKind[row.Kind] = append(byKind[row.Kind], row)
	}
	if len(byKind["message"]) != 2 || len(byKind["webhook"]) != 1 || len(byKind["tracker"]) != 2 || len(byKind["screenshots"]) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	greeting, failing, refused := byKind["message"][0], byKind["message"][1], byKind["webhook"][0]
	retryAt := time.Now().Add(time.Minute).UTC().Truncate(time.Second)

	// The greeting, the tracker's updates and the drop arrived. One comment failed once and
	// will be tried again. The webhook was refused for good.
	for _, arrived := range append([]jobstore.Delivery{greeting, byKind["screenshots"][0]}, byKind["tracker"]...) {
		if err := f.store.MarkDelivered(t.Context(), arrived); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.RetryDelivery(t.Context(), failing, "502 Bad Gateway", retryAt); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DropDelivery(t.Context(), refused, "404 Not Found"); err != nil {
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
