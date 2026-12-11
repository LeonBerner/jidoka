package jobstore

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// deliveriesOf are a job's outbox rows of one kind, oldest first.
func deliveriesOf(t *testing.T, store *Store, jobID, kind string) []Delivery {
	t.Helper()
	return slices.DeleteFunc(deliveries(t, store, jobID), func(row Delivery) bool { return row.Kind != kind })
}

// A job that ends owes the drop of its screenshots, in the transaction of the event that ends
// it, keyed by that event. It names the job's repository, and the branch comes from the job.
func TestAJobThatEndsOwesTheDropOfItsScreenshots(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "screenshots:end")
	if rows := deliveriesOf(t, store, job.ID, DeliverScreenshots); len(rows) != 0 {
		t.Fatalf("a working job owes %+v", rows)
	}
	claim := claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.Failed)

	rows := deliveriesOf(t, store, job.ID, DeliverScreenshots)
	seq, err := store.LastEventSeq(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !strings.HasPrefix(rows[0].Key, fmt.Sprintf("%s:%d:%s:", job.ID, seq, DeliverScreenshots)) || rows[0].DeliveredAt != nil {
		t.Fatalf("rows = %+v, want one keyed by event %d", rows, seq)
	}
	var message ScreenshotsMessage
	if err := rows[0].Decode(&message); err != nil || message != (ScreenshotsMessage{Repo: "owner/repo"}) {
		t.Fatalf("message = %+v, err = %v", message, err)
	}

	// Run again, it may push screenshots again, so ending again owes a second drop.
	if _, err := store.Rerun(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	claim = claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.Done)
	if rows := deliveriesOf(t, store, job.ID, DeliverScreenshots); len(rows) != 2 || rows[0].Key == rows[1].Key {
		t.Fatalf("rows = %+v, want one for each end", rows)
	}
}

// A job whose pull request is open keeps its screenshots, which the pull request shows, also
// once it is cancelled. The pull request's close owes the drop.
func TestAJobKeepsItsScreenshotsWhileItsPullRequestIsOpen(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "screenshots:open")
	claim := claimRun(t, store, job)
	ended := jobs.RunEnded{Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened a fix."}, PR: &jobs.PR{Number: 7}}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}, ended, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Cancelled || !got.HasOpenPR() {
		t.Fatalf("job = %s with pull request %d %q, want cancelled with it open", got.State, got.PRNumber, got.PRState)
	}
	if rows := deliveriesOf(t, store, job.ID, DeliverScreenshots); len(rows) != 0 {
		t.Fatalf("a job whose pull request is open owes %+v", rows)
	}

	seen := jobs.PRSeen{Listed: reload(t, store, job.ID).Generation(), Number: 7, State: jobs.PRClosed, At: time.Now()}
	if _, applied, err := store.Apply(t.Context(), job.ID, seen); err != nil || !applied {
		t.Fatalf("applied = %v, err = %v", applied, err)
	}
	if rows := deliveriesOf(t, store, job.ID, DeliverScreenshots); len(rows) != 1 {
		t.Fatalf("rows = %+v, want one once the pull request closed", rows)
	}
}
