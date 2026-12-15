package jobstore

import (
	"fmt"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// trackerJob is a job the way the poller makes one: its source and origin are the tracker's name,
// and its request key is "<tracker>:<issue>".
func trackerJob(t *testing.T, store *Store, issue string) Job {
	t.Helper()
	req := request("linear:" + issue)
	req.Source, req.Origin = "linear", "linear"
	job, created, err := store.CreateJob(t.Context(), req)
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

// told lists what a job owes its tracker, oldest first.
func told(t *testing.T, store *Store, jobID string) []TrackerMessage {
	t.Helper()
	var messages []TrackerMessage
	for _, row := range deliveries(t, store, jobID) {
		if row.Kind != DeliverTracker {
			continue
		}
		var message TrackerMessage
		if err := row.Decode(&message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	return messages
}

func milestones(messages []TrackerMessage) []jobs.Milestone {
	names := make([]jobs.Milestone, len(messages))
	for i, message := range messages {
		names[i] = message.Milestone
	}
	return names
}

func wantMilestones(t *testing.T, store *Store, jobID string, want ...jobs.Milestone) []TrackerMessage {
	t.Helper()
	messages := told(t, store, jobID)
	if fmt.Sprint(milestones(messages)) != fmt.Sprint(want) {
		t.Fatalf("job told %v, want %v", milestones(messages), want)
	}
	return messages
}

func TestATrackerJobOwesItsIssueTheStartWhenItIsCreated(t *testing.T) {
	store := openStore(t)
	job := trackerJob(t, store, "issue-1")
	rows := deliveries(t, store, job.ID)
	if len(rows) != 1 || rows[0].Kind != DeliverTracker || rows[0].Key != job.ID+":1:tracker:0" {
		t.Fatalf("rows = %+v", rows)
	}
	want := TrackerMessage{Source: "linear", Issue: "issue-1", Milestone: jobs.MilestoneStarted, Repo: "owner/repo"}
	if got := told(t, store, job.ID)[0]; got != want {
		t.Fatalf("message = %+v, want %+v", got, want)
	}
}

func TestAJobThatDidNotComeFromATrackerOwesNoTracker(t *testing.T) {
	store := openStore(t)
	for _, key := range []string{"run:web-1", "schedule:nightly", "trigger:run:deploy"} {
		job := createJob(t, store, key)
		if _, _, err := store.Apply(t.Context(), job.ID, jobstest.EndedAs(jobs.Failed)); err != nil {
			t.Fatal(err)
		}
		if messages := told(t, store, job.ID); len(messages) != 0 {
			t.Fatalf("%s owes its tracker %+v", key, messages)
		}
	}
}

// Each move that reaches a milestone writes one row for it, and a job that reaches it again,
// after it runs again, writes it again. This is every milestone the poller used to reconcile.
func TestATrackerJobOwesEachMilestoneItReaches(t *testing.T) {
	store := openStore(t)
	apply := func(job Job, event jobs.Event) {
		t.Helper()
		if _, _, err := store.Apply(t.Context(), job.ID, event); err != nil {
			t.Fatalf("%s: %v", event, err)
		}
	}
	gate := jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: "approve", Message: "Ship it?", Details: "SECRET", Timeout: time.Hour}}

	t.Run("a gate says its message and never its details", func(t *testing.T) {
		job := trackerJob(t, store, "gate")
		apply(job, gate)
		messages := wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestoneGate)
		if messages[1].Text != "Ship it?" {
			t.Fatalf("gate message = %+v", messages[1])
		}
		// Approving does not tell the tracker anything. The next gate does.
		apply(job, jobs.GateApproved{By: "ana", NextStep: "implement", CheckpointRun: "run_1"})
		apply(job, gate)
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestoneGate, jobs.MilestoneGate)
	})

	t.Run("a pull request, its merge, and a rerun that opens another", func(t *testing.T) {
		job := trackerJob(t, store, "pr")
		apply(job, jobstest.EndedAsPR(jobs.PRReady, 7))
		messages := wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestonePR)
		if messages[1].PR != 7 || messages[1].Repo != "owner/repo" {
			t.Fatalf("pull request message = %+v", messages[1])
		}
		apply(job, jobs.PRSeen{Listed: reload(t, store, job.ID).Generation(), Number: 7, State: jobs.PRMerged, At: time.Now()})
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestonePR, jobs.MilestoneMerged)
		// A rerun tells the start again, and its own pull request is a new milestone.
		apply(job, jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun})
		apply(job, jobstest.EndedAsPR(jobs.PRReady, 8))
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestonePR, jobs.MilestoneMerged, jobs.MilestoneStarted, jobs.MilestonePR)
	})

	t.Run("a pull request closed without merging", func(t *testing.T) {
		job := trackerJob(t, store, "closed")
		apply(job, jobstest.EndedAsPR(jobs.PRReady, 9))
		apply(job, jobs.PRSeen{Listed: reload(t, store, job.ID).Generation(), Number: 9, State: jobs.PRClosed, At: time.Now()})
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestonePR, jobs.MilestoneClosed)
	})

	t.Run("an open pull request is not told again when the job runs on it", func(t *testing.T) {
		job := trackerJob(t, store, "open")
		apply(job, jobstest.EndedAsPR(jobs.PRReady, 10))
		apply(job, jobs.RunAgain{By: "ana", Touch: jobs.TouchReply})
		apply(job, jobstest.EndedAsPR(jobs.PRReady, 10))
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestonePR, jobs.MilestoneStarted)
	})

	t.Run("a job with no pull request says its result", func(t *testing.T) {
		job := trackerJob(t, store, "finished")
		apply(job, jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Nothing to change."}})
		messages := wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestoneFinished)
		if messages[1].Text != "Nothing to change." {
			t.Fatalf("result = %+v", messages[1])
		}
	})

	t.Run("a failure says why", func(t *testing.T) {
		job := trackerJob(t, store, "failed")
		apply(job, jobs.RunEnded{Status: runs.Failed, Reason: "exit 1"})
		messages := wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestoneFailed)
		if messages[1].Text != "The run ended without a report: exit 1" {
			t.Fatalf("failure = %+v", messages[1])
		}
		apply(job, jobs.RunAgain{By: "ana", Touch: jobs.TouchReply})
		apply(job, jobs.RunEnded{Status: runs.Failed, Reason: "exit 2"})
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestoneFailed, jobs.MilestoneStarted, jobs.MilestoneFailed)
	})

	t.Run("a cancelled job says nothing", func(t *testing.T) {
		job := trackerJob(t, store, "cancelled")
		if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
			t.Fatal(err)
		}
		wantMilestones(t, store, job.ID, jobs.MilestoneStarted)
	})
}

func TestTheRowsOfATrackerJobHaveDistinctKeys(t *testing.T) {
	store := openStore(t)
	job := trackerJob(t, store, "keys")
	// One event that reaches two milestones keys each by its place in the event's effects.
	if _, _, err := store.Apply(t.Context(), job.ID, jobs.RunEnded{
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merged it."},
		PR:     &jobs.PR{Number: 7, Merged: true, ChangedAt: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	wantMilestones(t, store, job.ID, jobs.MilestoneStarted, jobs.MilestonePR, jobs.MilestoneMerged)
	keys := map[string]bool{}
	for _, row := range deliveries(t, store, job.ID) {
		if keys[row.Key] {
			t.Fatalf("key %q is on two rows", row.Key)
		}
		keys[row.Key] = true
	}
}

func TestTrackerRowsAreClaimedInOrderPerJob(t *testing.T) {
	store := openStore(t)
	first, second := trackerJob(t, store, "first"), trackerJob(t, store, "second")
	for _, job := range []Job{first, second} {
		if _, _, err := store.Apply(t.Context(), job.ID, jobs.RunEnded{Status: runs.Failed, Reason: "exit 1"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Add(time.Second)
	claim := func() []Delivery {
		t.Helper()
		rows, err := store.ClaimDeliveries(t.Context(), DeliverTracker, now, time.Minute, 10)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}

	// Each job has its start and its failure. Only the start of each is due.
	rows := claim()
	if len(rows) != 2 {
		t.Fatalf("claimed %d rows, want the start of each job", len(rows))
	}
	for _, row := range rows {
		var message TrackerMessage
		if err := row.Decode(&message); err != nil || message.Milestone != jobs.MilestoneStarted {
			t.Fatalf("claimed %+v, %v", row, err)
		}
	}
	// A start that failed holds the failure behind it.
	if err := store.RetryDelivery(t.Context(), rows[0], "down", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkDelivered(t.Context(), rows[1]); err != nil {
		t.Fatal(err)
	}
	rows = claim()
	if len(rows) != 1 || rows[0].JobID == "" {
		t.Fatalf("claimed %+v, want only the failure of the job whose start was delivered", rows)
	}
	var message TrackerMessage
	if err := rows[0].Decode(&message); err != nil || message.Milestone != jobs.MilestoneFailed {
		t.Fatalf("claimed %+v, %v", message, err)
	}
}
