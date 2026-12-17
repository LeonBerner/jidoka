package sources

import (
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

func pauseJobAtGate(t *testing.T, p *polling, job jobstore.Job, message, details string) {
	t.Helper()
	run, err := p.store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := p.store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, p.now.Add(time.Hour), nil, nil)
	if err != nil || claim == nil || claim.Run.ID != run.ID {
		t.Fatalf("claim = (%+v, %v)", claim, err)
	}
	if _, _, err := p.store.CompleteRun(t.Context(), runstore.Completion{
		RunID:      run.ID,
		Status:     runs.Waiting,
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "abc123"},
	}, jobs.RunEnded{Gate: &jobs.Pause{Step: "approve-spec", Message: message, Details: details}}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRepliesWaitWhileTheJobWaitsAtAGate(t *testing.T) {
	p := newFakePolling(t)
	job := p.startedBy(t, p.tracker.assign)
	pauseJobAtGate(t, p, job, "Build this spec?", "SECRET AGENT SPEC OUTPUT")

	// A person comments on the issue while the job is waiting at a gate.
	p.now = p.now.Add(time.Minute)
	p.tracker.reply("a1", "octo", "Also add metrics", p.now)
	p.poll(t)

	// The reply waits: the job stays at its gate.
	got, err := p.store.Job(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != jobs.Waiting || got.Gate == nil || got.Gate.Step != "approve-spec" {
		t.Fatalf("job after reply while waiting = %+v", got)
	}

	// Approve and finish the job; the next poll runs it with the reply.
	p.now = p.now.Add(time.Minute)
	if _, err := p.store.ApproveGate(t.Context(), job.ID, "octo", "ok", "implement", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Finished.")); err != nil {
		t.Fatal(err)
	}

	p.now = p.now.Add(time.Minute)
	p.poll(t)

	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("state after the reply waited = %q, want working", got)
	}
	entries, err := p.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if entry.Kind == jobstore.EntryComment && entry.Body == "Also add metrics" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the reply that waited is not in the entries: %+v", entries)
	}
}

func TestAJobWaitingAtAGateIsCancelledWhenItsIssueMovesAway(t *testing.T) {
	for name, moved := range map[string]tracker.IssueState{
		"unassigned":               {Active: true},
		"moved out of In Progress": {Assigned: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newFakePolling(t)
			job := p.startedBy(t, p.tracker.assign)
			pauseJobAtGate(t, p, job, "Promote to prod?", "internal details")

			// While the issue stays in progress, the job keeps waiting.
			p.now = p.now.Add(time.Minute)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Waiting {
				t.Fatalf("state before the move = %q, want waiting", got)
			}

			p.tracker.states["a1"] = moved
			p.now = p.now.Add(time.Minute)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Cancelled {
				t.Fatalf("state after the issue was %s = %q, want cancelled", name, got)
			}
		})
	}
}

func TestAGateIsToldOnceWithItsMessageAndLinkNeverItsDetails(t *testing.T) {
	p := newFakePolling(t)
	p.engine.PublicURL = "https://jidoka.example.com"
	job := p.startedBy(t, p.tracker.assign)
	secretDetails := "CONFIDENTIAL_AGENT_OUTPUT_DO_NOT_LEAK"
	pauseJobAtGate(t, p, job, "Build this spec?", secretDetails)

	// The first poll while waiting tells the issue of the gate once.
	p.now = p.now.Add(time.Minute)
	p.poll(t)

	comments := p.tracker.comments("a1")
	if len(comments) != 1 {
		t.Fatalf("comments after first waiting poll = %q, want 1", comments)
	}
	wantLink := "https://jidoka.example.com/#/jobs/" + job.ID
	if !strings.Contains(comments[0], "Build this spec?") || !strings.Contains(comments[0], wantLink) {
		t.Fatalf("gate comment = %q, want message and link %q", comments[0], wantLink)
	}
	if strings.Contains(comments[0], secretDetails) {
		t.Fatalf("gate comment leaked gate.details: %q", comments[0])
	}

	// Another poll while still waiting does not repeat it.
	p.now = p.now.Add(time.Minute)
	p.poll(t)
	if got := p.tracker.comments("a1"); len(got) != 1 {
		t.Fatalf("comments after second waiting poll = %q, want still 1", got)
	}

	// Approving gate 1 and pausing at gate 2 tells the issue of gate 2.
	p.now = p.now.Add(time.Minute)
	if _, err := p.store.ApproveGate(t.Context(), job.ID, "octo", "ok", "implement", ""); err != nil {
		t.Fatal(err)
	}
	pauseJobAtGate(t, p, job, "Promote to production?", "MORE_SECRET_DETAILS")
	p.now = p.now.Add(time.Minute)
	p.poll(t)

	comments = p.tracker.comments("a1")
	if len(comments) != 2 || !strings.Contains(comments[1], "Promote to production?") || strings.Contains(comments[1], "MORE_SECRET_DETAILS") {
		t.Fatalf("comments after second gate = %q", comments)
	}
}
