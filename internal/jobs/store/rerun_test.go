package jobstore

import (
	"errors"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestRerunReopensAnEndedJob(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:rerun")
	if _, err := store.Rerun(t.Context(), job.ID, "alice", ""); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("working: err = %v", err)
	}
	if _, _, err := store.Apply(t.Context(), job.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	again, err := store.Rerun(t.Context(), job.ID, "alice", "")
	if err != nil || again.State != jobs.Working {
		t.Fatalf("job = %+v, err = %v", again, err)
	}
	entries, _ := store.Entries(t.Context(), job.ID)
	last := entries[len(entries)-1]
	if last.Kind != EntryComment || last.Author != "alice" {
		t.Fatalf("entry = %+v", last)
	}
	if _, err := store.Rerun(t.Context(), "j_missing", "alice", ""); err != ErrNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

// ENG-132: a run cancelled while running is only told to stop at its next
// heartbeat. Running the job again before then must not revive it.
func TestACancelledRunNeverLandsOnTheRerun(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:cancel-rerun")
	old := claimRun(t, store, job).Run
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Rerun(t.Context(), job.ID, "alice", ""); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("rerun while the cancelled run is still going: err = %v", err)
	}
	if stop, err := store.RenewLease(t.Context(), old.ID, time.Now().Add(time.Minute)); err != nil || !stop {
		t.Fatalf("stop = %v, err = %v", stop, err)
	}

	// Even with the job working again, the cancelled run stays cancelled.
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET state=? WHERE id=?`, jobs.Working, job.ID); err != nil {
		t.Fatal(err)
	}
	if stop, err := store.RenewLease(t.Context(), old.ID, time.Now().Add(time.Minute)); err != nil || !stop {
		t.Fatalf("revived: stop = %v, err = %v", stop, err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: old.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.PRReady), nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Job(t.Context(), job.ID); got.State != jobs.Working {
		t.Fatalf("the cancelled run's result landed: state = %s", got.State)
	}
	if got, _ := store.runs.Get(t.Context(), old.ID); got.Status != runs.Cancelled {
		t.Fatalf("old run status = %s", got.Status)
	}
}

func TestRerunWaitsForTheCancelledRunToEnd(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:cancel-wait")
	old := claimRun(t, store, job).Run
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: old.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err := store.Rerun(t.Context(), job.ID, "alice", "")
	if err != nil || again.State != jobs.Working {
		t.Fatalf("job = %+v, err = %v", again, err)
	}
	next := claimRun(t, store, again).Run
	if stop, err := store.RenewLease(t.Context(), next.ID, time.Now().Add(time.Minute)); err != nil || stop {
		t.Fatalf("the rerun was told to stop: stop = %v, err = %v", stop, err)
	}
	completeRun(t, store, next.ID, jobs.PRReady)
	if got, _ := store.Job(t.Context(), job.ID); got.State != jobs.PRReady {
		t.Fatalf("state = %s", got.State)
	}
}

func TestReplyAfterAMergeForgetsTheMergedPullRequest(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:reply-merged")
	run := claimRun(t, store, job).Run
	merged := time.Now().Add(-time.Hour)
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: run.ID, Status: runs.Succeeded}, jobs.RunEnded{
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "merged"},
		PR:     &jobs.PR{Number: 7, Merged: true, ChangedAt: merged},
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err := store.Rerun(t.Context(), job.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if again.PRNumber != 0 || again.MergedAt != nil || again.PRState != "" || again.PreviousPRNumber != 7 {
		t.Fatalf("stale pull request: number = %d, previous = %d, merged_at = %v, state = %q", again.PRNumber, again.PreviousPRNumber, again.MergedAt, again.PRState)
	}
	// A subsequent rerun after failing with no PR preserves PreviousPRNumber.
	second := claimRun(t, store, again).Run
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: second.ID, Status: runs.Failed}, failedWith("boom"), nil, nil); err != nil {
		t.Fatal(err)
	}
	third, err := store.Rerun(t.Context(), job.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if third.PRNumber != 0 || third.PreviousPRNumber != 7 {
		t.Fatalf("after second rerun: number = %d, previous = %d", third.PRNumber, third.PreviousPRNumber)
	}
}

func TestReplyToAnOpenPullRequestKeepsIt(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:reply-open")
	run := claimRun(t, store, job).Run
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: run.ID, Status: runs.Succeeded}, jobstest.EndedAsPR(jobs.PRReady, 7), nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err := store.Reply(t.Context(), job.ID, "alice", "", []jobs.Comment{{Body: "Rename it."}})
	if err != nil {
		t.Fatal(err)
	}
	if again.PRNumber != 7 {
		t.Fatalf("pr_number = %d", again.PRNumber)
	}
}

// issueJobs makes job A, ended as failed, and job B on the same issue in state
// held, or on another issue when other is set.
func issueJobs(t *testing.T, store *Store, held jobs.State, other bool) (a, b Job) {
	t.Helper()
	first := request("api:issue-a")
	first.IssueNumber = 42
	a, _, err := store.CreateJob(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply(t.Context(), a.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	second := request("api:issue-b")
	second.IssueNumber = 42
	if other {
		second.IssueNumber = 43
	}
	b, created, err := store.CreateJob(t.Context(), second)
	if err != nil || !created {
		t.Fatalf("B: created = %v, err = %v", created, err)
	}
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET state=? WHERE id=?`, held, b.ID); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestRunAgainRefusesWhenAnotherJobHoldsTheIssue(t *testing.T) {
	again := map[string]func(*Store, string) (Job, error){
		"rerun":     func(s *Store, id string) (Job, error) { return s.Rerun(t.Context(), id, "alice", "") },
		"from step": func(s *Store, id string) (Job, error) { return s.RerunFromStep(t.Context(), id, "alice", "", "build") },
		"reply": func(s *Store, id string) (Job, error) {
			return s.Reply(t.Context(), id, "alice", "", []jobs.Comment{{Body: "again"}})
		},
	}
	for name, run := range again {
		for _, held := range []jobs.State{jobs.Working, jobs.Waiting, jobs.PRReady} {
			t.Run(name+" "+string(held), func(t *testing.T) {
				store := openStore(t)
				a, b := issueJobs(t, store, held, false)
				before, _ := store.Entries(t.Context(), a.ID)
				_, err := run(store, a.ID)
				var taken *jobs.IssueTakenError
				if !errors.Is(err, jobs.ErrIssueTaken) || !errors.As(err, &taken) || taken.JobID != b.ID {
					t.Fatalf("err = %v, want ErrIssueTaken naming %s", err, b.ID)
				}
				got, _ := store.Job(t.Context(), a.ID)
				after, _ := store.Entries(t.Context(), a.ID)
				if got.State != jobs.Failed || len(after) != len(before) {
					t.Fatalf("A changed: state = %s, entries %d -> %d", got.State, len(before), len(after))
				}
			})
		}
	}
}

func TestRunAgainGoesAheadWhenNoOtherJobHoldsTheIssue(t *testing.T) {
	for name, endedB := range map[string]bool{"B ended": true, "another issue": false} {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			state := jobs.Working
			if endedB {
				state = jobs.Cancelled
			}
			a, _ := issueJobs(t, store, state, !endedB)
			got, err := store.Reply(t.Context(), a.ID, "alice", "", []jobs.Comment{{Body: "again"}})
			if err != nil || got.State != jobs.Working {
				t.Fatalf("job = %+v, err = %v", got, err)
			}
		})
	}
}
