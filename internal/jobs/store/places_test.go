package jobstore

import (
	"fmt"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// The jobs name the project in another case than oneAtOnce does.
var oneAtOnce = record.ProjectCaps{"owner/repo": 1}

func queuedJob(t *testing.T, store *Store, key, repo string) record.Job {
	t.Helper()
	job, created, err := store.CreateJob(t.Context(), record.NewJob{Source: "api", Repo: repo, Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "alice", SourceKey: key})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	return job
}

func claimedJob(t *testing.T, store *Store, caps record.ProjectCaps) string {
	t.Helper()
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, caps)
	if err != nil {
		t.Fatal(err)
	}
	if claim == nil {
		return ""
	}
	return claim.Job.ID
}

func TestAProjectAtItsCapHoldsBackItsNextJobButNoOtherProjects(t *testing.T) {
	store := openStore(t)
	first := queuedJob(t, store, "api:1", "Owner/Repo")
	second := queuedJob(t, store, "api:2", "Owner/Repo")
	other := queuedJob(t, store, "api:3", "owner/other")

	if got := claimedJob(t, store, oneAtOnce); got != first.ID {
		t.Fatalf("claimed %q, want the oldest job %s", got, first.ID)
	}
	if got := claimedJob(t, store, oneAtOnce); got != other.ID {
		t.Fatalf("claimed %q, want %s of the project with no cap, not %s", got, other.ID, second.ID)
	}
	if got := claimedJob(t, store, oneAtOnce); got != "" {
		t.Fatalf("claimed %s while its project was at its cap", got)
	}
	if wait, err := store.WaitsForPlace(t.Context(), reload(t, store, second.ID), oneAtOnce); err != nil || wait == nil || *wait != (record.PlaceWait{Repo: "Owner/Repo", Cap: 1, Held: 1}) {
		t.Fatalf("the waiting job waits for %+v (err %v), want the cap of 1 with its one place held", wait, err)
	}
	if wait, err := store.WaitsForPlace(t.Context(), reload(t, store, first.ID), oneAtOnce); err != nil || wait != nil {
		t.Fatalf("the job that holds the place waits for %+v (err %v)", wait, err)
	}

	history, err := store.RunsOf(t.Context(), first.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	completeRun(t, store, history[0].ID, jobs.PRReady)
	if reload(t, store, first.ID).HoldsPlace {
		t.Fatal("a job with its pull request ready still holds its place")
	}
	if got := claimedJob(t, store, oneAtOnce); got != second.ID {
		t.Fatalf("claimed %q once the first job stopped working, want %s", got, second.ID)
	}
}

func TestTheLaterRunsOfAJobThatHoldsAPlaceAreClaimedAtTheCap(t *testing.T) {
	store := openStore(t)
	holder := queuedJob(t, store, "api:1", "owner/repo")
	if got := claimedJob(t, store, oneAtOnce); got != holder.ID {
		t.Fatalf("claimed %q, want %s", got, holder.ID)
	}
	waiting := queuedJob(t, store, "api:2", "owner/repo")
	history, err := store.RunsOf(t.Context(), holder.ID)
	if err != nil {
		t.Fatal(err)
	}
	judged := jobs.RunEnded{Status: runs.Succeeded, Ending: jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened it."}, PR: &jobs.PR{Number: 7}, MergeGateHead: "abc123"}}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: history[0].ID, Status: runs.Succeeded}, judged.Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	gateRun, err := store.QueueRun(t.Context(), holder.ID, "claude", nil, 0)
	if err != nil || gateRun.Head != "abc123" {
		t.Fatalf("merge gate run = %+v, err = %v", gateRun, err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, oneAtOnce)
	if err != nil || claim == nil || claim.Run.ID != gateRun.ID {
		t.Fatalf("claim = %+v, err = %v; want the merge gate run %s", claim, err, gateRun.ID)
	}

	completeRun(t, store, gateRun.ID, jobs.Working)
	if _, err := store.QueueRun(t.Context(), holder.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	if got := claimedJob(t, store, oneAtOnce); got != holder.ID {
		t.Fatalf("claimed %q, want the retry of %s", got, holder.ID)
	}
	if got := claimedJob(t, store, oneAtOnce); got != "" {
		t.Fatalf("claimed %s; %s waits for the place", got, waiting.ID)
	}
}

func TestClaimsAtOnceNeverTakeMoreThanAProjectsCap(t *testing.T) {
	store := openStore(t)
	const queued, limit = 12, 3
	for i := range queued {
		queuedJob(t, store, fmt.Sprintf("api:%d", i), "owner/repo")
	}
	caps := record.ProjectCaps{"owner/repo": limit}
	var mu sync.Mutex
	claimed := 0
	var wait sync.WaitGroup
	for runner := range 8 {
		wait.Go(func() {
			for {
				claim, err := store.ClaimRun(t.Context(), fmt.Sprintf("runner-%d", runner), []string{"claude"}, time.Now().Add(time.Minute), nil, caps)
				if err != nil {
					t.Error(err)
					return
				}
				if claim == nil {
					return
				}
				mu.Lock()
				claimed++
				mu.Unlock()
			}
		})
	}
	wait.Wait()
	if claimed != limit {
		t.Fatalf("claimed %d runs of a project capped at %d", claimed, limit)
	}
	if wait, err := store.WaitsForPlace(t.Context(), createJob(t, store, "late"), caps); err != nil || wait == nil || wait.Held != limit {
		t.Fatalf("a new job waits for %+v (err %v), want every one of the %d places held", wait, err, limit)
	}
}
