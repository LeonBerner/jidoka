package jobstore

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// changes records what OnChange reports to a test, in order.
func changes(store *Store) *[]string {
	var seen []string
	store.OnChange(func(job, run string) { seen = append(seen, job+"/"+run) })
	return &seen
}

func TestOnChangeNamesEachCommittedChangeToAJobAndItsRuns(t *testing.T) {
	store := openStore(t)
	seen := changes(store)

	job := createJob(t, store, "api:hook")
	if got := fmt.Sprint(*seen); got != fmt.Sprint([]string{job.ID + "/"}) {
		t.Fatalf("after create: %v", got)
	}

	*seen = nil
	queued, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(*seen), fmt.Sprint([]string{job.ID + "/" + queued.ID}); got != want {
		t.Fatalf("after queue: %v, want %v", got, want)
	}

	*seen = nil
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	// The run changed, and the job's log gained the run's start.
	if got, want := fmt.Sprint(*seen), fmt.Sprint([]string{job.ID + "/" + queued.ID, job.ID + "/"}); got != want {
		t.Fatalf("after claim: %v, want %v", got, want)
	}

	*seen = nil
	completeRun(t, store, claim.Run.ID, jobs.Done)
	want := []string{job.ID + "/" + queued.ID, job.ID + "/"}
	if got := *seen; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after complete: %v, want %v", got, want)
	}

	*seen = nil
	if err := store.DeleteJob(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(*seen), fmt.Sprint([]string{job.ID + "/"}); got != want {
		t.Fatalf("after delete: %v, want %v", got, want)
	}
}

func TestOnChangeNamesAnEventAppendedByADecision(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:cancel")
	seen := changes(store)
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(*seen), fmt.Sprint([]string{job.ID + "/"}); got != want {
		t.Fatalf("after cancel: %v, want %v", got, want)
	}
}

func TestOnChangeIsNeverCalledForARolledBackTransaction(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:rollback")
	seen := changes(store)

	// A change the transaction marked, then undid.
	failure := errors.New("undo")
	if err := store.inTx(t.Context(), func(tx transaction) error {
		tx.changed(job.ID, "r1")
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("err = %v", err)
	}

	// Refused calls that fail after they took the job's row.
	if err := store.DeleteJob(t.Context(), job.ID); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("DeleteJob of a working job = %v", err)
	}
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	*seen = nil
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0); !errors.Is(err, jobs.ErrNotWorking) {
		t.Fatalf("QueueRun of a cancelled job = %v", err)
	}
	if len(*seen) != 0 {
		t.Fatalf("OnChange was called for rolled-back transactions: %v", *seen)
	}
}
