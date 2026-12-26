package jobstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/jobstest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

const (
	mergesOnceChecksPass = `{"since":"2026-11-23T09:00:00Z","head":"abc123"}`
	leftToAPerson        = `{"since":"2026-11-23T09:00:00Z","head":"abc123","hold":"the merge gate requires human review"}`
)

func inReview(t *testing.T, store *Store, key, watch string) record.Job {
	t.Helper()
	job := createJob(t, store, key)
	if _, _, err := store.apply(t.Context(), job.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, Shipping: watch}.Ended()); err != nil {
		t.Fatal(err)
	}
	return reload(t, store, job.ID)
}

func requireDeleted(t *testing.T, store *Store, job record.Job) {
	t.Helper()
	if err := store.DeleteJob(t.Context(), job.ID); err != nil {
		t.Fatalf("the delete is refused: %v", err)
	}
	if _, err := store.Job(t.Context(), job.ID); !errors.Is(err, record.ErrNotFound) {
		t.Errorf("the deleted job: err = %v, want not found", err)
	}
}

func TestAJobThatTsuneWillStillMergeIsNotDeleted(t *testing.T) {
	for name, watch := range map[string]string{
		"its checks still run":              mergesOnceChecksPass,
		"it is in the merge queue":          `{"since":"2026-11-23T09:00:00Z","head":"abc123","queued":"abc123"}`,
		"its merge got no answer":           `{"since":"2026-11-23T09:00:00Z","head":"abc123","merge_sent":"abc123"}`,
		"the update of its branch goes on":  `{"since":"2026-11-23T09:00:00Z","head":"abc123","old_head":"def456","updates":1}`,
		"it waits for another job to merge": mergesOnceChecksPass,
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			job := inReview(t, store, "api:waits", watch)
			if name == "it waits for another job to merge" {
				var taken bool
				var err error
				if job, taken, err = store.SetShipping(t.Context(), job, record.Shipped{Shipping: watch, Awaits: "j_first"}); err != nil || !taken {
					t.Fatalf("taken = %v, err = %v", taken, err)
				}
			}
			if err := store.DeleteJob(t.Context(), job.ID); !errors.Is(err, jobs.ErrWaitsForChecks) {
				t.Fatalf("the delete: err = %v, want %v", err, jobs.ErrWaitsForChecks)
			}
			if after := reload(t, store, job.ID); after.State != jobs.PRReady || after.Shipping != job.Shipping || after.AwaitsMerge != job.AwaitsMerge {
				t.Errorf("the job is %+v, want it as it was, %+v", after, job)
			}
			if still, err := store.StillShipping(t.Context(), job); err != nil || !still {
				t.Errorf("Tsune still merges the pull request = %v, err = %v, want true", still, err)
			}
			if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
				t.Fatal(err)
			}
			requireDeleted(t, store, job)
		})
	}
}

func TestAJobWhosePullRequestWaitsForAPersonIsDeleted(t *testing.T) {
	for name, watch := range map[string]string{
		"it has no watch":                  "",
		"its watch leaves it to a person":  leftToAPerson,
		"nobody can read what is recorded": "not a watch",
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			requireDeleted(t, store, inReview(t, store, "api:person", watch))
		})
	}
}

func TestAJobIsDeletedOnceTsuneNoLongerWaitsToMergeIt(t *testing.T) {
	for name, shipped := range map[string]record.Shipped{
		"Tsune merged it":           {Merged: true},
		"a check failed":            {Failed: true},
		"Tsune left it to a person": {Shipping: leftToAPerson},
	} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			job := inReview(t, store, "api:over", mergesOnceChecksPass)
			if err := store.DeleteJob(t.Context(), job.ID); !errors.Is(err, jobs.ErrWaitsForChecks) {
				t.Fatalf("the delete before: err = %v, want %v", err, jobs.ErrWaitsForChecks)
			}
			shipped.At = store.now()
			if _, taken, err := store.SetShipping(t.Context(), job, shipped); err != nil || !taken {
				t.Fatalf("taken = %v, err = %v", taken, err)
			}
			requireDeleted(t, store, job)
		})
	}
}

func TestADeleteSeesAWaitThatStartsAtTheSameMoment(t *testing.T) {
	store := openStore(t)
	job := inReview(t, store, "api:race", leftToAPerson)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	locked, commit := make(chan struct{}), make(chan struct{})
	changed, deleted := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := store.applyLocked(ctx, job.ID, store.now(), func(_ transaction, current record.Job) (jobs.Event, error) {
			close(locked)
			<-commit
			return jobs.ChecksSeen{Listed: current.Generation(), Watch: mergesOnceChecksPass, At: store.now()}, nil
		})
		changed <- err
	}()
	<-locked
	go func() { deleted <- store.DeleteJob(ctx, job.ID) }()
	select {
	case err := <-deleted:
		t.Errorf("the delete did not wait for the change of the job: err = %v", err)
		deleted <- err
	case <-time.After(200 * time.Millisecond):
	}
	close(commit)

	if err := <-changed; err != nil {
		t.Fatalf("the change of the job: %v", err)
	}
	if err := <-deleted; !errors.Is(err, jobs.ErrWaitsForChecks) {
		t.Fatalf("the delete: err = %v, want %v", err, jobs.ErrWaitsForChecks)
	}
	if after := reload(t, store, job.ID); after.Shipping != mergesOnceChecksPass {
		t.Errorf("the job watches %q, want the wait that started", after.Shipping)
	}
}
