package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

func TestRerunFromStepHTTP(t *testing.T) {
	f := newFixture(t)
	loaded := &factory.Factory{
		Presets: map[string]factory.Preset{
			"default": {
				Name: "default",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "implement", Run: "true"},
					{Name: "review", Run: "true"},
					{Name: "publish", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}
	f.server.factory = loaded
	f.server.engine.Factory = loaded

	ticket := f.assign(t, "resume-1")
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	run1, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || run1 == nil {
		t.Fatalf("run1 = %+v, err = %v", run1, err)
	}

	// Complete run1 as failed at review with a checkpoint.
	completion := runnerv1.Completion{
		State:      tickets.RunFailed,
		Error:      "step review: exit 1",
		FailedStep: "review",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep:   "review",
			HeadSHA:      "1111111",
			Patch:        []byte("patch-data"),
			ControlFiles: map[string]string{"assumptions.md": "kept\n"},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "implement", Kind: "step", State: "succeeded"},
			{Name: "review", Kind: "step", State: "failed", Error: "exit 1"},
			{Name: "publish", Kind: "step", State: runnerv1.StageSkipped},
		},
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run1.RunID+"/complete", f.token, completion); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete status = %d: %s", resp.StatusCode, body)
	}

	// The job's run shows failed_step and has_checkpoint.
	detail := f.jobDetail(t, ticket.ID)
	if len(detail.Runs) != 1 || detail.Runs[0].FailedStep != "review" || !detail.Runs[0].HasCheckpoint {
		t.Fatalf("runs = %v", detail.Runs)
	}

	// Invalid from_step values are INVALID_ARGUMENT.
	for _, tc := range []struct {
		step string
		want string
	}{
		{"checkout", "cannot resume from step"},
		{"nonexistent", "is not in pipeline"},
		{"publish", "after failed step"},
	} {
		_, err := f.rerunJob(t, ticket.ID, tc.step, f.token)
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("from_step=%q: err = %v", tc.step, err)
		}
	}

	// Valid from_step="review" succeeds and queues a resumed run carrying the checkpoint.
	rerun, err := f.rerunJob(t, ticket.ID, "review", f.token)
	if err != nil || rerun.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun from_step = %v, err = %v", rerun, err)
	}
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	run2, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || run2 == nil {
		t.Fatalf("run2 = %+v, err = %v", run2, err)
	}
	if run2.ResumeFromStep != "review" || run2.Checkpoint == nil || string(run2.Checkpoint.Patch) != "patch-data" {
		t.Fatalf("run2 = %+v", run2)
	}

	// Complete run2 as failed WITHOUT a checkpoint (e.g. checkout failed).
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run2.RunID+"/complete", f.token, runnerv1.Completion{
		State:      tickets.RunFailed,
		Error:      "step checkout: exit 1",
		FailedStep: "checkout",
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete run2 status = %d: %s", resp.StatusCode, body)
	}

	// Asking for from_step when no checkpoint exists is INVALID_ARGUMENT.
	if _, err := f.rerunJob(t, ticket.ID, "review", f.token); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "checkpoint") {
		t.Fatalf("expected INVALID_ARGUMENT without checkpoint, got %v", err)
	}

	// A rerun with no from_step preserves full-from-start rerun behavior.
	full, err := f.rerunJob(t, ticket.ID, "", f.token)
	if err != nil || full.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("full rerun = %v, err = %v", full, err)
	}
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	run3, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || run3 == nil {
		t.Fatalf("run3 = %+v, err = %v", run3, err)
	}
	if run3.ResumeFromStep != "" || run3.Checkpoint != nil {
		t.Fatalf("expected full rerun without resume state, got %+v", run3)
	}
}

func TestRerunWhileWaitingReturnsConflict(t *testing.T) {
	f := newFixture(t)
	ticket := f.assign(t, "waiting-rerun")
	if _, _, err := f.store.Apply(t.Context(), ticket.ID, tickets.StateWorking, tickets.Transition{
		State: tickets.StateWaiting,
		Gate:  &tickets.Gate{Step: "approve", Message: "Proceed?"},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.rerunJob(t, ticket.ID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("full rerun while waiting: err = %v, want FAILED_PRECONDITION", err)
	}
	if _, err := f.rerunJob(t, ticket.ID, "implement", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("rerun from_step while waiting: err = %v, want FAILED_PRECONDITION", err)
	}
}
