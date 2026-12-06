package engine_test

import (
	"context"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/sources"
)

func TestACrashAfterStartingTheChildStillGivesOneChild(t *testing.T) {
	store, intake, eng := newTriggerTestSetup(t)
	ctx := t.Context()
	now := time.Now().Add(time.Minute)
	eng.SetClock(func() time.Time { return now })

	parent, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "parent-crash",
		Pipeline: "parent",
		Vars:     map[string]string{"repo": "owner/repo"},
		Prompt:   "Crash after the child started",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	req, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req == nil {
		t.Fatalf("Assign = %+v, err = %v", req, err)
	}

	// The worker dies after intake made the child, before the row is marked delivered.
	crashed, die := context.WithCancel(ctx)
	defer die()
	started := eng.Trigger
	var calls int
	eng.Trigger = func(ctx context.Context, request engine.TriggerRequest) (jobstore.Job, bool, error) {
		calls++
		job, created, err := started(ctx, request)
		if calls == 1 {
			die()
		}
		return job, created, err
	}
	if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:      string(runs.Waiting),
		GateStep:   "approve",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "1111111", BaseRef: "origin/main"},
		Triggers:   []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Deliver(crashed); err == nil {
		t.Fatal("the pass that died recorded its delivery")
	}
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after the crash = %+v (err=%v), want 1", children, err)
	}

	now = now.Add(2*time.Minute + time.Second)
	deliverOutbox(t, eng)
	deliverOutbox(t, eng)
	if calls != 2 {
		t.Fatalf("Trigger calls = %d, want 2: the row is sent again once, and then it is done", calls)
	}
	children, err = store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after the fresh worker = %+v (err=%v), want 1", children, err)
	}
}
