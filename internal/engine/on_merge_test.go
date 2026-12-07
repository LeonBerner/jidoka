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
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runner"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/sources"
)

type onMergeTestEnv struct {
	store  *jobstore.Store
	intake *sources.Intake
	eng    *engine.Engine
	pr     *forge.PR
	pull   *forgetest.Pull
	forge  *forgetest.Forge
}

func newOnMergeTestEnv(t *testing.T) *onMergeTestEnv {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)

	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"feature": {
				Name:        "feature",
				Description: "Feature pipeline that deploys on merge.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Env", Default: strPtr("dev")},
					"region":      {Description: "Region", Default: strPtr("us-east-1")},
					"parent_only": {Description: "Parent only", Default: strPtr("keep-out")},
				},
				OnMerge: []factory.TriggerSpec{
					{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				},
				Steps: []runnerv1.Step{
					{Name: "work", Run: "true"},
					{Name: "merge", Run: "jidoka merge"},
				},
			},
			"multi": {
				Name:        "multi",
				Description: "Multi-target on_merge pipeline.",
				Inputs: map[string]factory.Input{
					"region": {Description: "Region", Default: strPtr("us-east-1")},
				},
				OnMerge: []factory.TriggerSpec{
					{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
					{Pipeline: "deploy", Vars: map[string]string{"environment": "production"}},
					{Pipeline: "notify"},
				},
				Steps: []runnerv1.Step{
					{Name: "work", Run: "true"},
					{Name: "merge", Run: "jidoka merge"},
				},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy pipeline.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Required env"},
					"region":      {Description: "Optional region", Default: strPtr("eu-west-1")},
					"tag":         {Description: "Optional tag", Default: strPtr("latest")},
				},
				Steps: []runnerv1.Step{
					{Name: "check-env", Run: `printf "%s|%s|%s" "$JIDOKA_PARENT_JOB_ID" "$JIDOKA_MERGE_SHA" "$JIDOKA_INPUT_ENVIRONMENT" > "$JIDOKA_DIR/result.md"`},
				},
			},
			"notify": {
				Name:        "notify",
				Description: "Notify release pipeline.",
				Steps: []runnerv1.Step{
					{Name: "notify", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}

	intake := &sources.Intake{
		Orchestrator:    engine.New(engine.Options{Store: store}),
		Store:           store,
		FactoryStore:    factory.NewStore(db, store),
		DefaultPipeline: "feature",
		Repositories:    []string{"owner/repo"},
		Pipelines:       fac.Pipeline,
	}

	env := &onMergeTestEnv{
		store:  store,
		intake: intake,
		forge:  forgetest.New(),
		pull: &forgetest.Pull{
			PR: forge.PullRequest{
				Number:     42,
				URL:        "https://github.com/owner/repo/pull/42",
				State:      forge.PROpen,
				MergeState: forge.MergeReady,
				HeadSHA:    "headsha1",
			},
			Checks:   []forge.Check{{Name: "test", State: forge.CheckPass}},
			MergeSHA: "automerge1111111111111111111111111111111",
		},
	}

	env.forge.FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		if env.pr == nil {
			return nil, nil
		}
		copied := *env.pr
		return &copied, nil
	}
	env.forge.SetPull("owner/repo", env.pull)
	env.eng = engine.New(engine.Options{
		Store:      store,
		Runs:       runStore,
		Factory:    fac,
		RunTimeout: 30 * time.Minute,
		Handle:     "jidoka-bot",
		AutoMerge:  true,
		PublicURL:  "https://jidoka.example.com",
		Forges:     env.forge.Forges(),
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
	return env
}

func (e *onMergeTestEnv) startParent(t *testing.T, key, pipeline string, vars map[string]string, prompt string) (jobstore.Job, *runnerv1.RunRequest) {
	t.Helper()
	ctx := t.Context()
	fullVars := map[string]string{"repo": "owner/repo"}
	maps.Copy(fullVars, vars)
	parent, created, err := e.intake.Run(ctx, sources.RunRequest{
		Key:      key,
		Pipeline: pipeline,
		Vars:     fullVars,
		Prompt:   prompt,
		Origin:   jobstore.OriginAPI,
	}, "alice")
	if err != nil || !created {
		t.Fatalf("intake.Run(%s): created=%v err=%v", key, created, err)
	}
	if err := e.eng.Tick(ctx); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	req, err := e.eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req == nil || req.JobID != parent.ID {
		t.Fatalf("Assign = %+v, err = %v", req, err)
	}
	return parent, req
}

func TestOnMergeAutoMergeFiresOnceAndInjectsMergeSHA(t *testing.T) {
	env := newOnMergeTestEnv(t)
	ctx := t.Context()

	parent, req := env.startParent(t, "auto-merge-1", "feature", map[string]string{
		"environment": "dev",
		"region":      "ap-south-1",
		"parent_only": "ignore-me",
	}, "Ship billing v2\n\nFull prompt details.")

	// Run completes with an open PR handed over to control-plane auto-merge.
	env.pr = &forge.PR{Number: 42}
	if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
		Ship:   &runnerv1.Ship{Verdict: ship.Accepted, Head: "headsha1"},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	// Open PR must not fire on_merge yet.
	deliverOutbox(t, env.eng)
	children, err := env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 0 {
		t.Fatalf("open PR fired on_merge early: %+v (err=%v)", children, err)
	}

	// CheckPRs auto-merges via lookAt and fires on_merge once with MergeSHA.
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("CheckPRs auto-merge: %v", err)
	}

	deliverOutbox(t, env.eng)
	children, err = env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after auto-merge = %+v (err=%v), want 1", children, err)
	}
	child := children[0]
	if child.Origin != jobstore.OriginTrigger || child.Source != jobstore.OriginTrigger {
		t.Fatalf("child origin/source = %q/%q, want trigger/trigger", child.Origin, child.Source)
	}
	if child.ParentJobID != parent.ID {
		t.Fatalf("child.ParentJobID = %q, want %q", child.ParentJobID, parent.ID)
	}
	if child.SourceURL != "https://jidoka.example.com/#/jobs/"+parent.ID {
		t.Fatalf("child.SourceURL = %q", child.SourceURL)
	}
	if child.Repo != "owner/repo" || child.Agent != "deploy" || child.Title != "Ship billing v2" {
		t.Fatalf("child metadata = %+v", child)
	}
	if child.MergeSHA != env.pull.MergeSHA {
		t.Fatalf("child.MergeSHA = %q, want %q", child.MergeSHA, env.pull.MergeSHA)
	}
	wantVars := map[string]string{"environment": "staging", "region": "ap-south-1", "tag": "latest"}
	if !maps.Equal(child.Vars, wantVars) {
		t.Fatalf("child.Vars = %+v, want %+v", child.Vars, wantVars)
	}
	entries, err := env.store.Entries(ctx, child.ID)
	if err != nil || len(entries) == 0 || entries[0].Body != "Ship billing v2\n\nFull prompt details." {
		t.Fatalf("child prompt entries = %+v (err=%v)", entries, err)
	}

	// Duplicate CheckPRs polls and duplicate Intake.Trigger retries do not create duplicates.
	env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: env.pull.MergeSHA, ChangedAt: time.Now().UTC()}
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("second CheckPRs: %v", err)
	}
	dup, created, err := env.intake.Trigger(ctx, sources.TriggerRequest{
		Key:         "on_merge:" + parent.ID + ":0:deploy",
		Pipeline:    "deploy",
		Repo:        "owner/repo",
		Prompt:      "Ship billing v2",
		Vars:        map[string]string{"environment": "staging"},
		ParentJobID: parent.ID,
		MergeSHA:    env.pull.MergeSHA,
	})
	if err != nil || created || dup.ID != child.ID {
		t.Fatalf("idempotent Trigger = (%s, %v, %v), want (%s, false, nil)", dup.ID, created, err, child.ID)
	}
	deliverOutbox(t, env.eng)
	children, err = env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children after duplicate poll/retry = %d, want 1 (err=%v)", len(children), err)
	}

	// Assign the child run and execute it in a real workspace to verify JIDOKA_MERGE_SHA injection.
	if err := env.eng.Tick(ctx); err != nil {
		t.Fatalf("Tick child: %v", err)
	}
	childReq, err := env.eng.Assign(ctx, "runner-deploy", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || childReq == nil || childReq.JobID != child.ID {
		t.Fatalf("Assign child = %+v, err = %v", childReq, err)
	}
	if childReq.MergeSHA != env.pull.MergeSHA || childReq.ParentJobID != parent.ID {
		t.Fatalf("childReq MergeSHA=%q ParentJobID=%q", childReq.MergeSHA, childReq.ParentJobID)
	}
	ws, err := runner.PrepareWorkspace(runner.WorkspaceOptions{
		Request:     *childReq,
		Root:        t.TempDir(),
		Home:        t.TempDir(),
		GitHubToken: "test-token",
	})
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	res := runner.RunSteps(ctx, *childReq, ws, t.TempDir())
	if res.State != runner.StateSucceeded || res.Report == nil {
		t.Fatalf("RunSteps = %+v", res)
	}
	wantSummary := parent.ID + "|" + env.pull.MergeSHA + "|staging"
	if res.Report.Summary != wantSummary {
		t.Fatalf("step saw %q, want %q", res.Report.Summary, wantSummary)
	}
}

func TestOnMergeAutoMergeFallsBackToFindPRWhenLookMergeSHAEmpty(t *testing.T) {
	env := newOnMergeTestEnv(t)
	ctx := t.Context()

	parent, req := env.startParent(t, "auto-merge-fallback", "feature", nil, "Fallback SHA test")
	env.pr = &forge.PR{Number: 42}
	if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
		Ship:   &runnerv1.Ship{Verdict: ship.Accepted, Head: "headsha1"},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	// Simulate MergePR succeeding without mergeCommit lookup, then FindPR returning MergeSHA.
	env.pull.MergeSHA = ""
	calls := 0
	env.forge.FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		calls++
		if calls == 1 {
			return &forge.PR{Number: 42}, nil
		}
		return &forge.PR{Number: 42, Merged: true, MergeSHA: "fallbacksha2222222222222222222222222222"}, nil
	}
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("CheckPRs: %v", err)
	}
	deliverOutbox(t, env.eng)
	children, err := env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 || children[0].MergeSHA != "fallbacksha2222222222222222222222222222" {
		t.Fatalf("children = %+v (err=%v)", children, err)
	}
}

func TestOnMergeHumanMergeViaCheckPRsFiresOnce(t *testing.T) {
	env := newOnMergeTestEnv(t)
	ctx := t.Context()

	parent, req := env.startParent(t, "human-merge-1", "feature", map[string]string{"region": "eu-central-1"}, "Fix checkout race")

	env.pr = &forge.PR{Number: 42}
	if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Left open for review."},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	// Still open -> no child.
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("CheckPRs open: %v", err)
	}
	if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
		t.Fatalf("open PR children = %+v (err=%v)", children, err)
	}

	// Human merges the PR -> CheckPRs detects it and fires on_merge once.
	const humanSHA = "humanmerge333333333333333333333333333333"
	env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: humanSHA, ChangedAt: time.Now().UTC()}
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("CheckPRs merged: %v", err)
	}
	// Repeat poll -> still only 1 child.
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("CheckPRs repeat: %v", err)
	}

	deliverOutbox(t, env.eng)
	children, err := env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children = %+v (err=%v), want 1", children, err)
	}
	if children[0].MergeSHA != humanSHA || children[0].Vars["region"] != "eu-central-1" || children[0].Vars["environment"] != "staging" {
		t.Fatalf("child = %+v", children[0])
	}
}

func TestOnMergeAlreadyMergedOnCompleteFiresOnce(t *testing.T) {
	env := newOnMergeTestEnv(t)
	ctx := t.Context()

	parent, req := env.startParent(t, "complete-merged-1", "feature", nil, "Quick hotfix")

	const alreadySHA = "alreadymerged444444444444444444444444444"
	env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: alreadySHA, ChangedAt: time.Now().UTC()}
	if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merged #42."},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	deliverOutbox(t, env.eng)
	children, err := env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children = %+v (err=%v), want 1", children, err)
	}
	if children[0].MergeSHA != alreadySHA || children[0].ParentJobID != parent.ID || children[0].Origin != jobstore.OriginTrigger {
		t.Fatalf("child = %+v", children[0])
	}
}

func TestOnMergeMultiTargetCreatesOneChildPerEntry(t *testing.T) {
	env := newOnMergeTestEnv(t)
	ctx := t.Context()

	parent, req := env.startParent(t, "multi-target-1", "multi", map[string]string{"region": "us-west-2"}, "Multi deploy change")

	env.pr = &forge.PR{Number: 42}
	if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	const multiSHA = "multisha55555555555555555555555555555555"
	env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: multiSHA, ChangedAt: time.Now().UTC()}
	if err := env.eng.CheckPRs(ctx); err != nil {
		t.Fatalf("CheckPRs: %v", err)
	}

	deliverOutbox(t, env.eng)
	children, err := env.store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 3 {
		t.Fatalf("children count = %d (err=%v), want 3", len(children), err)
	}

	// Verify each entry's pipeline, vars, parent link, merge SHA, and idempotent source key.
	if children[0].Agent != "deploy" || children[0].Vars["environment"] != "staging" || children[0].Vars["region"] != "us-west-2" || children[0].MergeSHA != multiSHA {
		t.Fatalf("child[0] = %+v", children[0])
	}
	if children[1].Agent != "deploy" || children[1].Vars["environment"] != "production" || children[1].Vars["region"] != "us-west-2" || children[1].MergeSHA != multiSHA {
		t.Fatalf("child[1] = %+v", children[1])
	}
	if children[2].Agent != "notify" || len(children[2].Vars) != 0 || children[2].MergeSHA != multiSHA {
		t.Fatalf("child[2] = %+v", children[2])
	}
	for idx, wantPipeline := range []string{"deploy", "deploy", "notify"} {
		key := "on_merge:" + parent.ID + ":" + string(rune('0'+idx)) + ":" + wantPipeline
		got, err := env.store.JobBySourceKey(ctx, key)
		if err != nil || got.ID != children[idx].ID {
			t.Fatalf("JobBySourceKey(%q) = %+v, err=%v (want %s)", key, got, err, children[idx].ID)
		}
	}
}

func TestOnMergeDoesNotFireWhenNotMergedOrCancelled(t *testing.T) {
	t.Run("no PR opened", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()
		parent, req := env.startParent(t, "no-pr", "feature", nil, "Docs check only")
		env.pr = nil
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "No changes needed."},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("no-PR job started children: %+v (err=%v)", children, err)
		}
	})

	t.Run("closed without merging", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()
		parent, req := env.startParent(t, "closed-pr", "feature", nil, "Abandon PR")
		env.pr = &forge.PR{Number: 42}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		env.pr = &forge.PR{Number: 42, Closed: true, ChangedAt: time.Now().UTC()}
		if err := env.eng.CheckPRs(ctx); err != nil {
			t.Fatalf("CheckPRs: %v", err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("closed PR started children: %+v (err=%v)", children, err)
		}
	})

	t.Run("cancelled parent whose PR later merges", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()
		parent, req := env.startParent(t, "cancelled-pr", "feature", nil, "Cancel before merge")
		env.pr = &forge.PR{Number: 42}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if _, err := env.store.Cancel(ctx, parent.ID, "alice"); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
		env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: "cancelledsha6666666666666666666666666666", ChangedAt: time.Now().UTC()}
		if err := env.eng.CheckPRs(ctx); err != nil {
			t.Fatalf("CheckPRs: %v", err)
		}
		got, err := env.store.Job(ctx, parent.ID)
		if err != nil || got.State != jobs.Cancelled || got.PRState != jobs.PRMerged {
			t.Fatalf("cancelled parent after merge = %+v (err=%v)", got, err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("cancelled parent started children: %+v (err=%v)", children, err)
		}
	})

	t.Run("cancelled while running before Complete sees merged PR", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()
		parent, req := env.startParent(t, "cancelled-running", "feature", nil, "Cancel mid-run")
		if _, err := env.store.Cancel(ctx, parent.ID, "alice"); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
		env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: "cancelledrunsha777777777777777777777777", ChangedAt: time.Now().UTC()}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merged."},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("cancelled-while-running parent started children: %+v (err=%v)", children, err)
		}
	})

	t.Run("failed run on Complete with merged PR does not fire on_merge", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()
		parent, req := env.startParent(t, "failed-complete", "feature", nil, "Run fails")
		env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: "failedsha8888888888888888888888888888888", ChangedAt: time.Now().UTC()}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State: string(runs.Failed),
			Error: "tests failed",
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("failed run on Complete started children: %+v (err=%v)", children, err)
		}
	})

	t.Run("non-on_merge child run does not set JIDOKA_MERGE_SHA", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		_, req := env.startParent(t, "no-sha-env", "deploy", map[string]string{"environment": "staging"}, "Manual deploy")
		if req.MergeSHA != "" {
			t.Fatalf("manual deploy req.MergeSHA = %q, want empty", req.MergeSHA)
		}
		ws, err := runner.PrepareWorkspace(runner.WorkspaceOptions{
			Request:     *req,
			Root:        t.TempDir(),
			Home:        t.TempDir(),
			GitHubToken: "test-token",
		})
		if err != nil {
			t.Fatalf("PrepareWorkspace: %v", err)
		}
		for _, entry := range ws.Environment {
			if strings.HasPrefix(entry, "JIDOKA_MERGE_SHA=") {
				t.Fatalf("unexpected JIDOKA_MERGE_SHA in env: %s", entry)
			}
		}
	})
}

func TestOnMergeTransientFailureAndRestartRecovery(t *testing.T) {
	t.Run("SetShipping auto-merge partial failure recovers without duplicates", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()

		parent, req := env.startParent(t, "onmerge-ship-retry", "multi", map[string]string{"region": "us-west-2"}, "Multi retry ship")
		env.pr = &forge.PR{Number: 42}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
			Ship:   &runnerv1.Ship{Verdict: ship.Accepted, Head: "headsha1"},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}

		// Fail the first target transiently while allowing targets 1 and 2 to succeed.
		baseTrigger := env.eng.Trigger
		var failedOnce bool
		env.eng.Trigger = func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
			if !failedOnce && strings.Contains(req.Key, ":0:") {
				failedOnce = true
				return jobstore.Job{}, false, errors.New("transient store failure")
			}
			return baseTrigger(ctx, req)
		}

		if err := env.eng.CheckPRs(ctx); err != nil {
			t.Fatalf("CheckPRs auto-merge: %v", err)
		}

		// Targets 1 and 2 were created immediately; target 0 is still pending.
		deliverOutbox(t, env.eng)
		children, err := env.store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 2 {
			t.Fatalf("children after partial failure = %d (err=%v), want 2", len(children), err)
		}

		// The failed row is tried again once its backoff has passed, and creates target 0
		// without duplicating 1 or 2.
		env.eng.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
		deliverOutbox(t, env.eng)
		deliverOutbox(t, env.eng)
		children, err = env.store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 3 {
			t.Fatalf("children after the retry = %d (err=%v), want 3", len(children), err)
		}
		for _, child := range children {
			if child.MergeSHA != env.pull.MergeSHA {
				t.Fatalf("child %s MergeSHA = %q, want %q", child.ID, child.MergeSHA, env.pull.MergeSHA)
			}
		}

		// Another pass must not re-fire anything.
		deliverOutbox(t, env.eng)
		deliverOutbox(t, env.eng)
		children, err = env.store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 3 {
			t.Fatalf("children after another pass = %d (err=%v), want 3", len(children), err)
		}
	})

	t.Run("SetPRState human merge recovers across restart", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()

		parent, req := env.startParent(t, "onmerge-prstate-retry", "feature", map[string]string{"region": "eu-central-1"}, "Human merge retry")
		env.pr = &forge.PR{Number: 42}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #42."},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}

		baseTrigger := env.eng.Trigger
		env.eng.Trigger = func(context.Context, engine.TriggerRequest) (jobstore.Job, bool, error) {
			return jobstore.Job{}, false, context.Canceled
		}

		const sha = "humanretry111111111111111111111111111111"
		env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: sha, ChangedAt: time.Now().UTC()}
		if err := env.eng.CheckPRs(ctx); err != nil {
			t.Fatalf("CheckPRs merged: %v", err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("children after cancelled Trigger = %+v (err=%v), want 0", children, err)
		}

		// A restarted engine finds the row that failed, once its backoff has passed.
		restarted := engine.New(engine.Options{
			Store:      env.store,
			Runs:       env.eng.Runs,
			Factory:    env.eng.Factory,
			RunTimeout: 30 * time.Minute,
			Handle:     "jidoka-bot",
			PublicURL:  "https://jidoka.example.com",
			Trigger:    baseTrigger,
		})
		restarted.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
		deliverOutbox(t, restarted)
		deliverOutbox(t, env.eng)
		children, err := env.store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 1 || children[0].MergeSHA != sha {
			t.Fatalf("children after restart = %+v (err=%v), want 1 with SHA %s", children, err, sha)
		}
	})

	t.Run("CompleteRun already merged recovers on the next attempt", func(t *testing.T) {
		env := newOnMergeTestEnv(t)
		ctx := t.Context()

		parent, req := env.startParent(t, "onmerge-complete-retry", "feature", nil, "Complete merged retry")
		baseTrigger := env.eng.Trigger
		env.eng.Trigger = func(context.Context, engine.TriggerRequest) (jobstore.Job, bool, error) {
			return jobstore.Job{}, false, errors.New("db hiccup")
		}

		const sha = "completeretry222222222222222222222222222"
		env.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: sha, ChangedAt: time.Now().UTC()}
		if err := env.eng.Complete(ctx, req.RunID, runnerv1.Completion{
			State:  string(runs.Succeeded),
			Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merged #42."},
		}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if children, err := env.store.ChildJobs(ctx, parent.ID); err != nil || len(children) != 0 {
			t.Fatalf("children after failed delivery = %+v (err=%v), want 0", children, err)
		}

		env.eng.Trigger = baseTrigger
		env.eng.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
		deliverOutbox(t, env.eng)
		deliverOutbox(t, env.eng)
		children, err := env.store.ChildJobs(ctx, parent.ID)
		if err != nil || len(children) != 1 || children[0].MergeSHA != sha {
			t.Fatalf("children after the retry = %+v (err=%v), want 1 with SHA %s", children, err, sha)
		}
	})
}

func TestOnMergeInheritedNonEmptyDefaultRejectsEmptyAndDeliversDefault(t *testing.T) {
	ctx := t.Context()
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)

	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"feature": {
				Name:        "feature",
				Description: "Feature pipeline inheriting environment to on_merge deploy.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Env", Default: strPtr("staging")},
				},
				OnMerge: []factory.TriggerSpec{
					{Pipeline: "deploy"},
				},
				Steps: []runnerv1.Step{
					{Name: "work", Run: "true"},
				},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy pipeline requiring environment.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Required env"},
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
		DefaultPipeline: "feature",
		Repositories:    []string{"owner/repo"},
		Pipelines:       fac.Pipeline,
	}

	// Empty caller override for inherited required input is rejected up front instead
	// of producing a parent job that silently drops its on_merge child.
	if _, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "onmerge-empty-env",
		Pipeline: "feature",
		Vars:     map[string]string{"repo": "owner/repo", "environment": ""},
		Prompt:   "Empty env should fail",
	}, "alice"); !errors.Is(err, sources.ErrInvalidRequest) {
		t.Fatalf("Run with empty inherited input err = %v, want ErrInvalidRequest", err)
	}

	// Default value is preserved and delivered cleanly to the on_merge child.
	parent, _, err := intake.Run(ctx, sources.RunRequest{
		Key:      "onmerge-default-env",
		Pipeline: "feature",
		Vars:     map[string]string{"repo": "owner/repo"},
		Prompt:   "Default env should trigger deploy",
	}, "alice")
	if err != nil {
		t.Fatalf("Run with default env: %v", err)
	}
	if _, err := store.QueueRun(ctx, parent.ID, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	const sha = "def1111111111111111111111111111111111111"
	eng := engine.New(engine.Options{
		Store:      store,
		Runs:       runStore,
		Factory:    fac,
		RunTimeout: 30 * time.Minute,
		Handle:     "jidoka-bot",
		Forges:     mergedForge(&forge.PR{Number: 12, Merged: true, MergeSHA: sha, ChangedAt: time.Now().UTC()}),
		Trigger: func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
			tk, created, err := intake.Trigger(ctx, sources.TriggerRequest{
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
			if errors.Is(err, sources.ErrInvalidRequest) {
				return tk, created, errors.Join(engine.ErrPermanentTrigger, err)
			}
			return tk, created, err
		},
	})
	req, err := eng.Assign(ctx, "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || req == nil {
		t.Fatalf("Assign = (%+v, %v)", req, err)
	}
	if err := eng.Complete(ctx, req.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merged."},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	deliverOutbox(t, eng)
	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil || len(children) != 1 || children[0].Agent != "deploy" || children[0].Vars["environment"] != "staging" {
		t.Fatalf("children = %+v (err=%v), want 1 deploy child with environment=staging", children, err)
	}
}

// mergedForge is a forge whose every branch has pr.
func mergedForge(pr *forge.PR) forge.Forges {
	fake := forgetest.New()
	fake.FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		copied := *pr
		return &copied, nil
	}
	return fake.Forges()
}
