package engine_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

func strPtr(s string) *string { return &s }

// deliverOutbox runs one pass of the outbox worker, which starts the linked jobs
// that triggers asked for.
func deliverOutbox(t *testing.T, eng *engine.Engine) {
	t.Helper()
	if err := eng.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// triggerFactorySources is a parent pipeline that triggers a deploy pipeline
// and then waits at a gate.
func triggerFactorySources() map[string]string {
	return map[string]string{
		"pipelines/parent.yaml": `description: Parent pipeline.
inputs:
  environment:
    description: Env
    default: dev
  region:
    description: Region
    default: us-east-1
  parent_only:
    description: Parent only
    default: ignore-me
steps:
  - name: checkout
    run: "true"
  - name: start-deploy
    trigger:
      pipeline: deploy
      vars:
        environment: staging
  - name: approve
    gate:
      message: Continue?
      timeout: 1h
  - name: finish
    run: "true"
`,
		"pipelines/deploy.yaml": `description: Child deploy pipeline.
inputs:
  environment:
    description: Required env
  region:
    description: Optional region
    default: eu-west-1
  tag:
    description: Optional tag
    default: latest
steps:
  - name: deploy
    run: "true"
`,
	}
}

func newTriggerTestSetup(t *testing.T) (*jobstore.Store, *sources.Intake, *engine.Engine) {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)

	fac, err := factory.FromSources(triggerFactorySources())
	if err != nil {
		t.Fatal(err)
	}

	intake := &sources.Intake{
		Orchestrator:    engine.New(engine.Options{Store: store}),
		Store:           store,
		FactoryStore:    factory.NewStore(db, store),
		DefaultPipeline: "parent",
		Repositories:    []string{"owner/repo"},
		Pipelines:       fac.Pipeline,
	}

	eng := engine.New(engine.Options{
		Store:      store,
		Runs:       runStore,
		Snapshots:  intake.FactoryStore,
		Factory:    fac,
		RunTimeout: 30 * time.Minute,
		Handle:     "jidoka-bot",
		PublicURL:  "https://jidoka.example.com",
		Trigger: func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
			return intake.Trigger(ctx, sources.TriggerRequest{
				Key:         req.Key,
				Pipeline:    req.Pipeline,
				Repo:        req.Repo,
				Prompt:      req.Prompt,
				Vars:        req.Vars,
				ParentJobID: req.ParentJobID,
				MergeSHA:    req.MergeSHA,
				SourceURL:   req.SourceURL,
				By:          req.By,
			})
		},
	})
	return store, intake, eng
}

func TestTriggerChildCreationIdempotencyGateResumeRerunAndCancel(t *testing.T) {
	store, intake, eng := newTriggerTestSetup(t)
	ctx := t.Context()

	parent, created, err := intake.Run(ctx, sources.RunRequest{
		Key:      "parent-job-1",
		Pipeline: "parent",
		Vars: map[string]string{
			"repo":        "owner/repo",
			"environment": "dev",
			"region":      "ap-south-1",
			"parent_only": "secret-parent-val",
		},
		Prompt: "Release v2.0\n\nFull release notes here.",
		Origin: jobstore.OriginAPI,
	}, "alice")
	if err != nil || !created {
		t.Fatalf("intake.Run parent: created=%v err=%v", created, err)
	}

	// Queue and claim run 1.
	if err := eng.Tick(ctx); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	req1, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req1 == nil || req1.JobID != parent.ID {
		t.Fatalf("Assign run 1 = %+v, err = %v", req1, err)
	}

	// Complete run 1 at the gate after executing start-deploy trigger.
	waitCompletion := runnerv1.Completion{
		State:    string(runs.Waiting),
		GateStep: "approve",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "approve",
			HeadSHA:    "1111111",
			BaseRef:    "origin/main",
			BaseSHA:    "0000000",
		},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "start-deploy", Kind: "trigger", State: "succeeded"},
			{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "finish", Kind: "step", State: runnerv1.StageSkipped},
		},
	}
	if err := eng.Complete(ctx, req1.RunID, waitCompletion); err != nil {
		t.Fatalf("Complete waiting: %v", err)
	}

	// Verify child job was created with parent's repo, initial prompt, matching parent inputs overlaid with trigger vars.
	deliverOutbox(t, eng)
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil {
		t.Fatalf("ChildJobs: %v", err)
	}
	if len(children) != 1 {
		t.Fatalf("children count = %d, want 1", len(children))
	}
	child1 := children[0]
	if child1.Source != "trigger" || child1.Origin != jobstore.OriginTrigger {
		t.Fatalf("child1 source/origin = %q/%q, want trigger/trigger", child1.Source, child1.Origin)
	}
	if child1.ParentJobID != parent.ID {
		t.Fatalf("child1.ParentJobID = %q, want %q", child1.ParentJobID, parent.ID)
	}
	if child1.SourceURL != "https://jidoka.example.com/#/jobs/"+parent.ID {
		t.Fatalf("child1.SourceURL = %q", child1.SourceURL)
	}
	if child1.Repo != "owner/repo" || child1.Agent != "deploy" || child1.Title != "Release v2.0" {
		t.Fatalf("child1 metadata = %+v", child1)
	}
	wantVars := map[string]string{"environment": "staging", "region": "ap-south-1", "tag": "latest"}
	if !maps.Equal(child1.Vars, wantVars) {
		t.Fatalf("child1.Vars = %+v, want %+v", child1.Vars, wantVars)
	}
	entries, err := store.Entries(ctx, child1.ID)
	if err != nil || len(entries) == 0 || entries[0].Body != "Release v2.0\n\nFull release notes here." {
		t.Fatalf("child1 initial prompt entries = %+v, err = %v", entries, err)
	}

	// Duplicate completion retry returns ErrRunNotActive and does not duplicate child.
	if err := eng.Complete(ctx, req1.RunID, waitCompletion); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("duplicate Complete err = %v, want ErrRunNotActive", err)
	}
	// Direct Intake.Trigger retry with same SourceKey is also idempotent.
	dupChild, dupCreated, err := intake.Trigger(ctx, sources.TriggerRequest{
		Key:         "trigger:" + req1.RunID + ":start-deploy",
		Pipeline:    "deploy",
		Repo:        "owner/repo",
		Prompt:      "Release v2.0",
		Vars:        map[string]string{"environment": "staging"},
		ParentJobID: parent.ID,
	})
	if err != nil || dupCreated || dupChild.ID != child1.ID {
		t.Fatalf("idempotent Trigger = (%s, %v, %v), want (%s, false, nil)", dupChild.ID, dupCreated, err, child1.ID)
	}

	// Child run assigned to a runner carries ParentJobID (for JIDOKA_PARENT_JOB_ID).
	if err := eng.Tick(ctx); err != nil {
		t.Fatalf("Tick for child: %v", err)
	}
	childReq, err := eng.Assign(ctx, "runner-child", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || childReq == nil || childReq.JobID != child1.ID {
		t.Fatalf("Assign child = %+v, err = %v", childReq, err)
	}
	if childReq.ParentJobID != parent.ID {
		t.Fatalf("childReq.ParentJobID = %q, want %q", childReq.ParentJobID, parent.ID)
	}

	// Approve gate on parent -> resumed run executes only finish (no triggers) -> still 1 child.
	if _, err := store.ApproveGate(ctx, parent.ID, "alice", "lgtm", "finish"); err != nil {
		t.Fatalf("ApproveGate: %v", err)
	}
	if err := eng.Tick(ctx); err != nil {
		t.Fatalf("Tick after approve: %v", err)
	}
	req2, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req2 == nil || req2.JobID != parent.ID || req2.ResumeFromStep != "finish" {
		t.Fatalf("Assign resumed run = %+v, err = %v", req2, err)
	}
	if err := eng.Complete(ctx, req2.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Finished."},
	}); err != nil {
		t.Fatalf("Complete resumed run: %v", err)
	}
	deliverOutbox(t, eng)
	children, err = store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after gate resume = %d, want 1 (err=%v)", len(children), err)
	}

	// Full rerun from scratch produces a new runID and creates a second child.
	if _, err := store.Rerun(ctx, parent.ID, "alice"); err != nil {
		t.Fatalf("Rerun: %v", err)
	}
	if err := eng.Tick(ctx); err != nil {
		t.Fatalf("Tick after rerun: %v", err)
	}
	req3, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req3 == nil || req3.JobID != parent.ID || req3.RunID == req1.RunID {
		t.Fatalf("Assign rerun = %+v, err = %v", req3, err)
	}
	if err := eng.Complete(ctx, req3.RunID, runnerv1.Completion{
		State:    string(runs.Waiting),
		GateStep: "approve",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "approve",
			HeadSHA:    "2222222",
			BaseRef:    "origin/main",
			BaseSHA:    "0000000",
		},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	}); err != nil {
		t.Fatalf("Complete rerun: %v", err)
	}
	deliverOutbox(t, eng)
	children, err = store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 2 {
		t.Fatalf("children after full rerun = %d, want 2 (err=%v)", len(children), err)
	}

	// Cancelling the parent leaves existing children untouched (running/working).
	if _, err := store.Cancel(ctx, parent.ID, "alice"); err != nil {
		t.Fatalf("Cancel parent: %v", err)
	}
	child1After, err := store.Job(ctx, child1.ID)
	if err != nil || child1After.State != jobs.Working {
		t.Fatalf("child1 state after parent cancel = %q, want working (err=%v)", child1After.State, err)
	}
	child2After, err := store.Job(ctx, children[1].ID)
	if err != nil || child2After.State != jobs.Working {
		t.Fatalf("child2 state after parent cancel = %q, want working (err=%v)", child2After.State, err)
	}
}

func TestFailedRunDoesNotFireTriggers(t *testing.T) {
	store, intake, eng := newTriggerTestSetup(t)
	ctx := t.Context()

	parent, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "parent-fail",
		Pipeline: "parent",
		Vars:     map[string]string{"repo": "owner/repo"},
		Prompt:   "Will fail",
	}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	req, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req == nil {
		t.Fatalf("Assign = %+v, %v", req, err)
	}
	if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State: string(runs.Failed),
		Error: "step failed",
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	deliverOutbox(t, eng)
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 0 {
		t.Fatalf("failed run should not fire triggers, got %+v (err=%v)", children, err)
	}
}

func TestTriggerAuthorizationRejectsForgedUnknownMismatchedAndPostGateTriggers(t *testing.T) {
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)

	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"unprivileged": {
				Name:        "unprivileged",
				Description: "Pipeline without triggers.",
				Steps: []runnerv1.Step{
					{Name: "work", Run: "true"},
				},
			},
			"privileged-deploy": {
				Name:        "privileged-deploy",
				Description: "Privileged deploy pipeline.",
				RunsOn:      []string{"deploy"},
				Inputs: map[string]factory.Input{
					"environment": {Description: "Env", Default: strPtr("production")},
				},
				Steps: []runnerv1.Step{
					{Name: "deploy", Run: "true"},
				},
			},
			"gated": {
				Name:        "gated",
				Description: "Pipeline with triggers before and after a gate.",
				Inputs: map[string]factory.Input{
					"region": {Description: "Region", Default: strPtr("us-east-1")},
				},
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "pre-trigger", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
					{Name: "approve", Gate: &runnerv1.Gate{Message: "Promote?", TimeoutMillis: (time.Hour).Milliseconds()}},
					{Name: "post-trigger", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "production"}}},
					{Name: "finish", Run: "true"},
				},
			},
			"two-gates": {
				Name:        "two-gates",
				Description: "Pipeline with two approval gates.",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "pre-trigger", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
					{Name: "gate-1", Gate: &runnerv1.Gate{Message: "Gate 1?", TimeoutMillis: (time.Hour).Milliseconds()}},
					{Name: "mid-trigger", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "qa"}}},
					{Name: "gate-2", Gate: &runnerv1.Gate{Message: "Gate 2?", TimeoutMillis: (time.Hour).Milliseconds()}},
					{Name: "finish", Run: "true"},
				},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy pipeline.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Target env"},
					"region":      {Description: "Region", Default: strPtr("eu-west-1")},
				},
				Steps: []runnerv1.Step{
					{Name: "deploy", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}

	intake := &sources.Intake{
		Orchestrator:    engine.New(engine.Options{Store: store}),
		Store:           store,
		FactoryStore:    factory.NewStore(db, store),
		DefaultPipeline: "gated",
		Repositories:    []string{"owner/repo"},
		Pipelines:       fac.Pipeline,
	}

	var triggerCalls int
	eng := engine.New(engine.Options{
		Store:      store,
		Runs:       runStore,
		Snapshots:  intake.FactoryStore,
		Factory:    fac,
		RunTimeout: 30 * time.Minute,
		Handle:     "jidoka-bot",
		Trigger: func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
			triggerCalls++
			return intake.Trigger(ctx, sources.TriggerRequest{
				Key:         req.Key,
				Pipeline:    req.Pipeline,
				Repo:        req.Repo,
				Prompt:      req.Prompt,
				Vars:        req.Vars,
				ParentJobID: req.ParentJobID,
				MergeSHA:    req.MergeSHA,
				SourceURL:   req.SourceURL,
				By:          req.By,
			})
		},
	})

	startAndAssign := func(t *testing.T, key, pipeline string) (jobstore.Job, *runnerv1.RunRequest) {
		t.Helper()
		ctx := t.Context()
		parent, created, err := intake.Run(ctx, sources.RunRequest{
			Key:      key,
			Pipeline: pipeline,
			Vars:     map[string]string{"repo": "owner/repo"},
			Prompt:   "Test " + key,
		}, "alice")
		if err != nil || !created {
			t.Fatalf("intake.Run(%s): created=%v err=%v", key, created, err)
		}
		if err := eng.Tick(ctx); err != nil {
			t.Fatalf("Tick: %v", err)
		}
		for {
			req, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, []string{"deploy"}, false)
			if err != nil {
				t.Fatalf("Assign: %v", err)
			}
			if req == nil {
				t.Fatalf("no run assigned for %s", parent.ID)
			}
			if req.JobID == parent.ID {
				return parent, req
			}
		}
	}

	t.Run("forged trigger from pipeline without triggers", func(t *testing.T) {
		parent, req := startAndAssign(t, "forged-no-trigger", "unprivileged")
		if err := eng.Complete(t.Context(), req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "work", Pipeline: "privileged-deploy", Vars: map[string]string{"environment": "production"}},
				{Step: "fabricated", Pipeline: "privileged-deploy"},
			},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		deliverOutbox(t, eng)
		children, err := store.ChildJobs(t.Context(), parent.ID)
		if err != nil || len(children) != 0 {
			t.Fatalf("forged triggers should be rejected, got %+v (err=%v)", children, err)
		}
	})

	t.Run("unknown step and non-trigger step", func(t *testing.T) {
		parent, req := startAndAssign(t, "unknown-step", "gated")
		if err := eng.Complete(t.Context(), req.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "approve",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "nonexistent", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				{Step: "checkout", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				{Step: "approve", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
			},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		deliverOutbox(t, eng)
		children, err := store.ChildJobs(t.Context(), parent.ID)
		if err != nil || len(children) != 0 {
			t.Fatalf("unknown/non-trigger steps should be rejected, got %+v (err=%v)", children, err)
		}
	})

	t.Run("mismatched pipeline and mismatched vars", func(t *testing.T) {
		cases := []struct {
			name string
			trig runnerv1.TriggerRequest
		}{
			{
				name: "mismatched-pipeline",
				trig: runnerv1.TriggerRequest{Step: "pre-trigger", Pipeline: "privileged-deploy", Vars: map[string]string{"environment": "staging"}},
			},
			{
				name: "mismatched-var-value",
				trig: runnerv1.TriggerRequest{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "production"}},
			},
			{
				name: "extra-var",
				trig: runnerv1.TriggerRequest{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging", "region": "ap-south-1"}},
			},
			{
				name: "missing-vars",
				trig: runnerv1.TriggerRequest{Step: "pre-trigger", Pipeline: "deploy"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				parent, req := startAndAssign(t, "mismatch-"+tc.name, "gated")
				if err := eng.Complete(t.Context(), req.RunID, runnerv1.Completion{
					State:    string(runs.Waiting),
					GateStep: "approve",
					Checkpoint: &runnerv1.Checkpoint{
						FailedStep: "approve",
						HeadSHA:    "1111111",
						BaseRef:    "origin/main",
					},
					Triggers: []runnerv1.TriggerRequest{tc.trig},
				}); err != nil {
					t.Fatalf("Complete: %v", err)
				}
				deliverOutbox(t, eng)
				children, err := store.ChildJobs(t.Context(), parent.ID)
				if err != nil || len(children) != 0 {
					t.Fatalf("mismatched trigger %+v should be rejected, got %+v (err=%v)", tc.trig, children, err)
				}
			})
		}
	})

	t.Run("post-gate trigger blocked on RunWaiting and pre-resume trigger blocked after approval", func(t *testing.T) {
		ctx := t.Context()
		parent, req1 := startAndAssign(t, "post-gate-wait", "gated")
		if err := eng.Complete(ctx, req1.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "approve",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				{Step: "post-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "production"}},
			},
		}); err != nil {
			t.Fatalf("Complete RunWaiting: %v", err)
		}
		deliverOutbox(t, eng)
		children, err := store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 1 {
			t.Fatalf("children after RunWaiting = %+v (err=%v), want 1 (pre-trigger only)", children, err)
		}
		if children[0].Vars["environment"] != "staging" {
			t.Fatalf("child environment = %q, want staging", children[0].Vars["environment"])
		}

		// Approve gate -> resume at post-trigger. Sending both pre-trigger and post-trigger
		// must reject pre-trigger (< ResumeFromStep) and allow post-trigger (>= ResumeFromStep).
		if _, err := store.ApproveGate(ctx, parent.ID, "alice", "approved", "post-trigger"); err != nil {
			t.Fatalf("ApproveGate: %v", err)
		}
		if err := eng.Tick(ctx); err != nil {
			t.Fatalf("Tick: %v", err)
		}
		var req2 *runnerv1.RunRequest
		for {
			assigned, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, []string{"deploy"}, false)
			if err != nil || assigned == nil {
				t.Fatalf("Assign resumed run = %+v, err = %v", assigned, err)
			}
			if assigned.JobID == parent.ID {
				req2 = assigned
				break
			}
		}
		if req2.ResumeFromStep != "post-trigger" {
			t.Fatalf("ResumeFromStep = %q, want post-trigger", req2.ResumeFromStep)
		}
		if err := eng.Complete(ctx, req2.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Promoted."},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				{Step: "post-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "production"}},
			},
		}); err != nil {
			t.Fatalf("Complete resumed run: %v", err)
		}
		deliverOutbox(t, eng)
		children, err = store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 2 {
			t.Fatalf("children after resumed run = %+v (err=%v), want 2", children, err)
		}
		if children[1].Vars["environment"] != "production" {
			t.Fatalf("second child environment = %q, want production", children[1].Vars["environment"])
		}
	})

	t.Run("post-gate trigger blocked when RunSucceeded skips unapproved gate", func(t *testing.T) {
		parent, req := startAndAssign(t, "forged-skip-gate", "gated")
		if err := eng.Complete(t.Context(), req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "post-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "production"}},
			},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		deliverOutbox(t, eng)
		children, err := store.ChildJobs(t.Context(), parent.ID)
		if err != nil || len(children) != 0 {
			t.Fatalf("post-gate trigger on unresumed RunSucceeded should be rejected, got %+v (err=%v)", children, err)
		}
	})

	t.Run("RunWaiting with forged later gate or non-gate step rejects triggers", func(t *testing.T) {
		parent1, req1 := startAndAssign(t, "forged-later-gate", "two-gates")
		if err := eng.Complete(t.Context(), req1.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "gate-2",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "gate-2",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				{Step: "mid-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "qa"}},
			},
		}); err != nil {
			t.Fatalf("Complete two-gates: %v", err)
		}
		deliverOutbox(t, eng)
		children1, err := store.ChildJobs(t.Context(), parent1.ID)
		if err != nil || len(children1) != 0 {
			t.Fatalf("skipped-gate RunWaiting should reject triggers, got %+v (err=%v)", children1, err)
		}

		parent2, req2 := startAndAssign(t, "forged-non-gate", "gated")
		if err := eng.Complete(t.Context(), req2.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "finish",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "finish",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
			},
		}); err != nil {
			t.Fatalf("Complete non-gate: %v", err)
		}
		deliverOutbox(t, eng)
		children2, err := store.ChildJobs(t.Context(), parent2.ID)
		if err != nil || len(children2) != 0 {
			t.Fatalf("non-gate RunWaiting should reject triggers, got %+v (err=%v)", children2, err)
		}
	})

	t.Run("deduplicates repeated trigger step in single completion", func(t *testing.T) {
		parent, req := startAndAssign(t, "dedup-trigger", "gated")
		callsBefore := triggerCalls
		if err := eng.Complete(t.Context(), req.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "approve",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				{Step: "pre-trigger", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
			},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		deliverOutbox(t, eng)
		if got := triggerCalls - callsBefore; got != 1 {
			t.Fatalf("Trigger callback calls = %d, want 1", got)
		}
		children, err := store.ChildJobs(t.Context(), parent.ID)
		if err != nil || len(children) != 1 {
			t.Fatalf("children = %+v (err=%v), want 1", children, err)
		}
	})
}

func TestRunSucceededTransitioningToFailedDoesNotFireTriggers(t *testing.T) {
	cases := []struct {
		name   string
		report *runnerv1.Report
	}{
		{
			name:   "nil report",
			report: nil,
		},
		{
			name:   "invalid report",
			report: &runnerv1.Report{Outcome: "invalid_outcome", Summary: "bad"},
		},
		{
			name:   "failed outcome",
			report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Checks failed."},
		},
		{
			name:   "pr_ready without open PR",
			report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR."},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, intake, eng := newTriggerTestSetup(t)
			ctx := t.Context()

			parent, _, err := intake.Run(ctx, sources.RunRequest{
				Key:      "parent-succeed-fail-" + tc.name,
				Pipeline: "parent",
				Vars:     map[string]string{"repo": "owner/repo"},
				Prompt:   "Run succeeds but job fails",
			}, "alice")
			if err != nil {
				t.Fatal(err)
			}
			if err := eng.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			req, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
			if err != nil || req == nil {
				t.Fatalf("Assign = %+v, %v", req, err)
			}
			if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
				State:  string(runs.Succeeded),
				Report: tc.report,
				Triggers: []runnerv1.TriggerRequest{
					{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				},
			}); err != nil {
				t.Fatalf("Complete: %v", err)
			}

			got, err := store.Job(ctx, parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.State != jobs.Failed {
				t.Fatalf("job state = %q, want failed", got.State)
			}
			deliverOutbox(t, eng)
			children, err := store.ChildJobs(ctx, parent.ID)
			if err != nil || len(children) != 0 {
				t.Fatalf("RunSucceeded transitioning to failed must not fire triggers, got %+v (err=%v)", children, err)
			}
		})
	}
}

func TestTriggerTransientFailureAndRestartRecovery(t *testing.T) {
	store, intake, eng := newTriggerTestSetup(t)
	ctx := t.Context()

	// Wrap Trigger so the first two attempts fail transiently (DB hiccup / request cancel),
	// then succeed on the third attempt.
	var attempts int
	baseTrigger := eng.Trigger
	eng.Trigger = func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
		attempts++
		if attempts <= 2 {
			return jobstore.Job{}, false, errors.New("transient database error")
		}
		return baseTrigger(ctx, req)
	}

	parent, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "parent-transient",
		Pipeline: "parent",
		Vars:     map[string]string{"repo": "owner/repo", "region": "ap-south-1"},
		Prompt:   "Deploy with retry",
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

	// Complete succeeds, and delivery fails transiently afterwards.
	if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:    string(runs.Waiting),
		GateStep: "approve",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "approve",
			HeadSHA:    "1111111",
			BaseRef:    "origin/main",
		},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if attempts != 0 {
		t.Fatalf("Complete delivered the trigger itself: %d attempts", attempts)
	}

	// No child yet after the first failure, and no second attempt before its backoff has passed.
	deliverOutbox(t, eng)
	deliverOutbox(t, eng)
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 0 || attempts != 1 {
		t.Fatalf("after the first failure: children = %+v (err=%v), attempts = %d, want 0 children and 1 attempt", children, err, attempts)
	}

	// The next attempt fails again.
	later := time.Now().Add(time.Minute)
	eng.SetClock(func() time.Time { return later })
	deliverOutbox(t, eng)
	children, err = store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 0 || attempts != 2 {
		t.Fatalf("after the second failure: children = %+v (err=%v), attempts = %d, want 0 children and 2 attempts", children, err, attempts)
	}

	// Simulate a control-plane restart: brand-new Engine on the same Store.
	restarted := engine.New(engine.Options{
		Store:      store,
		Runs:       eng.Runs,
		Snapshots:  eng.Snapshots,
		Factory:    eng.Factory,
		RunTimeout: 30 * time.Minute,
		Handle:     "jidoka-bot",
		PublicURL:  "https://jidoka.example.com",
		Trigger:    eng.Trigger,
	})
	restarted.SetClock(func() time.Time { return later.Add(time.Hour) })
	deliverOutbox(t, restarted)
	children, err = store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after restart recovery = %+v (err=%v), want 1", children, err)
	}
	wantVars := map[string]string{"environment": "staging", "region": "ap-south-1", "tag": "latest"}
	if !maps.Equal(children[0].Vars, wantVars) || children[0].ParentJobID != parent.ID {
		t.Fatalf("recovered child = %+v", children[0])
	}

	// Later passes must not create duplicates or invoke Trigger again.
	deliverOutbox(t, restarted)
	if attempts != 3 {
		t.Fatalf("Trigger was invoked %d times, want 3", attempts)
	}
	children, err = store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after another pass = %d (err=%v), want 1", len(children), err)
	}
}

func TestTriggerUsesTheFactoryTheRunWasQueuedWithAcrossMidRunReload(t *testing.T) {
	store, intake, eng := newTriggerTestSetup(t)
	ctx := t.Context()

	parent, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "parent-mid-run-reload",
		Pipeline: "parent",
		Vars:     map[string]string{"repo": "owner/repo", "region": "ap-south-1"},
		Prompt:   "Mid-run reload trigger test",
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

	// Reload factory mid-run: remove the start-deploy trigger step from "parent"
	// (leaving the target "deploy" pipeline intact).
	reloadedFactory := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"parent": {
				Name:        "parent",
				Description: "Updated parent pipeline without trigger.",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "finish", Run: "true"},
				},
			},
			"deploy": eng.Factory.Pipelines["deploy"],
		},
		Files: map[string]string{},
	}
	eng.Reload(reloadedFactory, 30*time.Minute, "jidoka-bot", false, 0, nil)
	intake.Update("parent", []string{"owner/repo"}, reloadedFactory.Pipeline)

	// In-flight run completes with the trigger step from its pre-reload pipeline.
	if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:    string(runs.Waiting),
		GateStep: "approve",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "approve",
			HeadSHA:    "1111111",
			BaseRef:    "origin/main",
		},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	}); err != nil {
		t.Fatalf("Complete after mid-run reload: %v", err)
	}

	deliverOutbox(t, eng)
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after mid-run reload = %+v (err=%v), want 1", children, err)
	}
	wantVars := map[string]string{"environment": "staging", "region": "ap-south-1", "tag": "latest"}
	if !maps.Equal(children[0].Vars, wantVars) || children[0].Agent != "deploy" {
		t.Fatalf("child = %+v", children[0])
	}
}

func TestTriggerUsesTheFactoryTheRunWasQueuedWithWhenReloadedWhileQueuedOrParentRemoved(t *testing.T) {
	t.Run("reloaded while queued before Assign preserves trigger", func(t *testing.T) {
		store, intake, eng := newTriggerTestSetup(t)
		ctx := t.Context()

		parent, _, err := intake.Run(ctx, sources.RunRequest{
			Key:      "parent-queued-reload",
			Pipeline: "parent",
			Vars:     map[string]string{"repo": "owner/repo", "region": "ap-south-1"},
			Prompt:   "Queued before reload",
		}, "alice")
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		// Reload removes "parent" completely while job is still queued.
		reloadedFactory := &factory.Factory{
			Pipelines: map[string]factory.Pipeline{
				"deploy": eng.Factory.Pipelines["deploy"],
			},
			Files: map[string]string{},
		}
		eng.Reload(reloadedFactory, 30*time.Minute, "jidoka-bot", false, 0, nil)
		intake.Update("deploy", []string{"owner/repo"}, reloadedFactory.Pipeline)

		req, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
		if err != nil || req == nil || req.JobID != parent.ID {
			t.Fatalf("Assign = %+v, err = %v", req, err)
		}
		if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "approve",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
			},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}

		deliverOutbox(t, eng)
		children, err := store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 1 || children[0].Agent != "deploy" {
			t.Fatalf("children = %+v (err=%v), want 1 deploy child", children, err)
		}
	})

	t.Run("a restart with a changed factory keeps the run's trigger", func(t *testing.T) {
		store, intake, eng := newTriggerTestSetup(t)
		ctx := t.Context()

		parent, _, err := intake.Run(ctx, sources.RunRequest{
			Key:      "parent-restart-changed",
			Pipeline: "parent",
			Vars:     map[string]string{"repo": "owner/repo"},
			Prompt:   "Restart before complete",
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

		// A new engine remembers nothing, and its factory has no trigger step.
		changed := triggerFactorySources()
		changed["pipelines/parent.yaml"] = "description: Parent without a trigger.\nsteps:\n  - name: finish\n    run: \"true\"\n"
		changedFactory, err := factory.FromSources(changed)
		if err != nil {
			t.Fatal(err)
		}
		restarted := engine.New(engine.Options{
			Store:      store,
			Runs:       eng.Runs,
			Snapshots:  eng.Snapshots,
			Factory:    changedFactory,
			RunTimeout: 30 * time.Minute,
			Handle:     "jidoka-bot",
			PublicURL:  "https://jidoka.example.com",
			Trigger:    eng.Trigger,
		})
		if err := restarted.Complete(ctx, req.RunID, runnerv1.Completion{
			State:    string(runs.Waiting),
			GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep: "approve",
				HeadSHA:    "1111111",
				BaseRef:    "origin/main",
			},
			Triggers: []runnerv1.TriggerRequest{
				{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
			},
		}); err != nil {
			t.Fatalf("restarted Complete: %v", err)
		}
		deliverOutbox(t, eng)
		children, err := store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 1 || children[0].Agent != "deploy" {
			t.Fatalf("children = %+v (err=%v), want 1 deploy child", children, err)
		}
	})
}

func TestDeliverTriggersDropsPermanentErrorAndPreservesIdempotency(t *testing.T) {
	store, intake, eng := newTriggerTestSetup(t)
	ctx := t.Context()

	parent, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "parent-perm-err",
		Pipeline: "parent",
		Vars:     map[string]string{"repo": "owner/repo"},
		Prompt:   "Permanent error drop",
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

	var calls int
	eng.Trigger = func(context.Context, engine.TriggerRequest) (jobstore.Job, bool, error) {
		calls++
		return jobstore.Job{}, false, errors.Join(engine.ErrPermanentTrigger, errors.New("pipeline removed"))
	}
	if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:    string(runs.Waiting),
		GateStep: "approve",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "approve",
			HeadSHA:    "1111111",
			BaseRef:    "origin/main",
		},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if calls != 0 {
		t.Fatalf("Complete delivered the trigger itself: calls = %d", calls)
	}
	deliverOutbox(t, eng)
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	// A permanent failure ends the row, so later passes must not retry it.
	deliverOutbox(t, eng)
	if calls != 1 {
		t.Fatalf("calls after another pass = %d, want 1 (must not retry permanent failure)", calls)
	}
	rows, err := store.Deliveries(ctx, parent.ID)
	if err != nil || len(rows) < 1 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	for _, row := range rows {
		if row.Kind == jobstore.DeliverTrigger && (row.DeliveredAt == nil || !strings.Contains(row.LastError, "pipeline removed")) {
			t.Fatalf("row = %+v, want it dropped with its reason", row)
		}
	}
	deliverOutbox(t, eng)
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 0 {
		t.Fatalf("children = %+v, err = %v", children, err)
	}
}
