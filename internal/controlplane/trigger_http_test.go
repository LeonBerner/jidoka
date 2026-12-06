package controlplane

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// childStepSummary is what a test compares of a child's step.
type childStepSummary struct {
	Name           string
	State          jidokav1.StepState
	DurationMillis int64
	Error          string
}

func childSteps(child *jidokav1.ChildJob) []childStepSummary {
	var steps []childStepSummary
	for _, step := range child.Steps {
		steps = append(steps, childStepSummary{Name: step.Name, State: step.State, DurationMillis: step.Duration.AsDuration().Milliseconds(), Error: step.Error})
	}
	return steps
}

func TestStepsFitInATokenSkipsTriggers(t *testing.T) {
	pipeline := factory.Pipeline{
		Name:    "release",
		Timeout: 2 * time.Hour,
		Steps: []runnerv1.Step{
			{Name: "build", Run: "build.sh", TimeoutMillis: (30 * time.Minute).Milliseconds()},
			{Name: "trigger-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
		},
	}
	if err := stepsFitInAToken("release", pipeline, 2*time.Hour); err != nil {
		t.Fatalf("stepsFitInAToken rejected pipeline with trigger step: %v", err)
	}
}

func TestPipelinesEqualComparesTriggerValues(t *testing.T) {
	makePipeline := func(trigger *runnerv1.Trigger) factory.Pipeline {
		return factory.Pipeline{
			Name:        "release",
			Description: "Release.",
			Steps: []runnerv1.Step{
				{Name: "build", Run: "build.sh"},
				{Name: "deploy", Trigger: trigger},
			},
		}
	}

	a := makePipeline(&runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}})
	b := makePipeline(&runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}})
	if !pipelinesEqual(a, b) {
		t.Fatal("distinct *runnerv1.Trigger pointers with equal values should compare equal")
	}

	c := makePipeline(&runnerv1.Trigger{Pipeline: "deploy-v2", Vars: map[string]string{"environment": "staging"}})
	if pipelinesEqual(a, c) {
		t.Fatal("pipelinesEqual failed to detect trigger pipeline change")
	}

	d := makePipeline(&runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "production"}})
	if pipelinesEqual(a, d) {
		t.Fatal("pipelinesEqual failed to detect trigger vars change")
	}

	e := makePipeline(nil)
	if pipelinesEqual(a, e) {
		t.Fatal("pipelinesEqual failed to detect trigger vs nil difference")
	}

	omA := factory.Pipeline{
		Name:        "feature",
		Description: "Feature.",
		OnMerge: []factory.TriggerSpec{
			{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
		Steps: []runnerv1.Step{{Name: "build", Run: "build.sh"}},
	}
	omB := factory.Pipeline{
		Name:        "feature",
		Description: "Feature.",
		OnMerge: []factory.TriggerSpec{
			{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
		Steps: []runnerv1.Step{{Name: "build", Run: "build.sh"}},
	}
	if !pipelinesEqual(omA, omB) {
		t.Fatal("equal OnMerge slices should compare equal")
	}
	omDiffPipeline := omB
	omDiffPipeline.OnMerge = []factory.TriggerSpec{{Pipeline: "deploy-v2", Vars: map[string]string{"environment": "staging"}}}
	if pipelinesEqual(omA, omDiffPipeline) {
		t.Fatal("pipelinesEqual failed to detect OnMerge pipeline change")
	}
	omDiffVars := omB
	omDiffVars.OnMerge = []factory.TriggerSpec{{Pipeline: "deploy", Vars: map[string]string{"environment": "production"}}}
	if pipelinesEqual(omA, omDiffVars) {
		t.Fatal("pipelinesEqual failed to detect OnMerge vars change")
	}
	omEmpty := omB
	omEmpty.OnMerge = nil
	if pipelinesEqual(omA, omEmpty) {
		t.Fatal("pipelinesEqual failed to detect OnMerge removal")
	}
}

func TestListPipelinesIncludesTriggerOnStep(t *testing.T) {
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"release": {
				Name:        "release",
				Description: "Release.",
				OnMerge: []factory.TriggerSpec{
					{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				},
				Steps: []runnerv1.Step{
					{Name: "build", Run: "build.sh"},
					{Name: "start-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
				},
			},
		},
	}
	pipelines := pipelineMessages(loaded)
	triggerStep := pipelines[0].Steps[1]
	if triggerStep.Name != "start-deploy" || triggerStep.Trigger == nil || triggerStep.Trigger.Pipeline != "deploy" || triggerStep.Trigger.Inputs["environment"] != "staging" {
		t.Fatalf("triggerStep = %v", triggerStep)
	}
	if len(pipelines[0].OnMerge) != 1 || pipelines[0].OnMerge[0].Pipeline != "deploy" || pipelines[0].OnMerge[0].Inputs["environment"] != "staging" {
		t.Fatalf("onMerge = %v", pipelines[0].OnMerge)
	}
}

func TestTriggerParentChildHTTPAndMCP(t *testing.T) {
	defaultEnv := "dev"
	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Parent pipeline.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Env", Default: &defaultEnv},
				},
				Steps: []runnerv1.Step{
					{Name: "build", Run: "true"},
					{Name: "start-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
				},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy pipeline.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Target env"},
				},
				Steps: []runnerv1.Step{
					{Name: "deploy", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}

	f := newFixture(t)
	f.server.factory = fac
	f.server.engine.Factory = fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Pipeline)

	// Start parent job through CreateJob.
	f.connect(t)
	parentJob := f.mustRunWith(t, "trigger-http-parent", "default", "owner/repo", "Ship trigger test", map[string]string{"environment": "dev"})

	// Queue, assign, and complete parent run with trigger handoff.
	if _, err := f.store.QueueRun(t.Context(), parentJob.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || runReq == nil {
		t.Fatalf("Assign = %+v, err = %v", runReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", f.token, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Built."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete status = %d: %s", resp.StatusCode, body)
	}

	// 1. GetJob of the parent includes its child, and the parent has no parent.
	parentDetail := f.jobDetail(t, parentJob.Id)
	if parentDetail.Job.ParentId != "" {
		t.Fatalf("parent should have empty parent_id, got %q", parentDetail.Job.ParentId)
	}
	if len(parentDetail.Children) != 1 {
		t.Fatalf("parent children = %v, want 1", parentDetail.Children)
	}
	child := parentDetail.Children[0]
	if child.Pipeline != "deploy" || child.State != jidokav1.JobState_JOB_STATE_QUEUED || child.Title != "Ship trigger test" {
		t.Fatalf("child view = %v", child)
	}

	// 2. GetJob of the child links to its parent, came from a trigger and has the trigger's inputs.
	childJob := f.getJob(t, child.Id)
	if childJob.ParentId != parentJob.Id || childJob.Source != jobstore.OriginTrigger || childJob.Inputs["environment"] != "staging" {
		t.Fatalf("child job = %v", childJob)
	}
	childRecord, err := f.store.Job(t.Context(), child.Id)
	if err != nil || childRecord.ParentJobID != parentJob.Id {
		t.Fatalf("child job = %+v, err = %v", childRecord, err)
	}

	// 3. The parent is listed, and so is the child with its parent.
	listed := 0
	for _, item := range f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs {
		if item.Id == child.Id && item.ParentId == parentJob.Id {
			listed++
		}
	}
	if listed != 1 {
		t.Fatalf("the child is listed %d times with its parent", listed)
	}

	// 4. Check MCP get_job on parent and child.
	mcpParentDetail := decodeMCPToolJSON[mcpJobDetail](t, f.mcpTool(t, f.token, "get_job", map[string]any{"id": parentJob.Id}))
	if len(mcpParentDetail.Children) != 1 || mcpParentDetail.Children[0].ID != child.Id || mcpParentDetail.Children[0].Pipeline != "deploy" || mcpParentDetail.Children[0].State != JobQueued {
		t.Fatalf("MCP get_job parent children = %+v", mcpParentDetail.Children)
	}

	mcpChildDetail := decodeMCPToolJSON[mcpJobDetail](t, f.mcpTool(t, f.token, "get_job", map[string]any{"id": child.Id}))
	if mcpChildDetail.ParentID != parentJob.Id || mcpChildDetail.Source != jobstore.OriginTrigger {
		t.Fatalf("MCP get_job child = %+v", mcpChildDetail)
	}
}

func TestReloadRejectsTriggerCycle(t *testing.T) {
	f := newReloadFixture(t)
	pipelinesDir := filepath.Join(f.factoryDir, "pipelines")
	if err := os.WriteFile(filepath.Join(pipelinesDir, "a.yaml"), []byte("description: A.\nsteps:\n  - name: to-b\n    trigger: b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pipelinesDir, "b.yaml"), []byte("description: B.\nsteps:\n  - name: to-a\n    trigger: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.server.Reload(t.Context())
	if err == nil || !strings.Contains(err.Error(), "trigger cycle") {
		t.Fatalf("Reload() err = %v, want trigger cycle error", err)
	}
}

func TestReloadRejectsCombinedTriggerAndOnMergeCycle(t *testing.T) {
	f := newReloadFixture(t)
	pipelinesDir := filepath.Join(f.factoryDir, "pipelines")
	if err := os.WriteFile(filepath.Join(pipelinesDir, "a.yaml"), []byte("description: A.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pipelinesDir, "b.yaml"), []byte("description: B.\nsteps:\n  - name: to-a\n    trigger: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.server.Reload(t.Context())
	if err == nil || !strings.Contains(err.Error(), "trigger cycle") {
		t.Fatalf("Reload() err = %v, want trigger cycle error", err)
	}
}

func TestMidRunReloadPreservesInFlightTriggerViaHTTP(t *testing.T) {
	rf := newReloadFixture(t)
	runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)

	// Install parent pipeline with a trigger step and child deploy pipeline.
	pipelinesDir := filepath.Join(rf.factoryDir, "pipelines")
	writeFile(t, filepath.Join(pipelinesDir, "deploy.yaml"), "description: Deploy.\ninputs:\n  env:\n    description: Target env\nsteps:\n  - name: deploy\n    run: echo deploy\n")
	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), "description: Default with trigger.\nsteps:\n  - name: build\n    run: echo build\n  - name: start-deploy\n    trigger:\n      pipeline: deploy\n      vars:\n        env: staging\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("initial reload = %d %q", status, errMsg)
	}

	// Start parent job and assign run to runner.
	parent := rf.mustRunWith(t, "mid-run-http-trigger", "default", "owner/alpha", "Ship with mid-run reload", nil)
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll = %d: %s", resp.StatusCode, body)
	}
	var runReq runnerv1.RunRequest
	if err := json.Unmarshal(body, &runReq); err != nil {
		t.Fatal(err)
	}

	// Reload mid-run: remove the trigger step from default.yaml.
	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), "description: Default without trigger.\nsteps:\n  - name: build\n    run: echo build-v2\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("mid-run reload = %d %q", status, errMsg)
	}

	// Complete the in-flight run with its pre-reload trigger step.
	if resp, body := rf.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", runnerToken, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Built."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"env": "staging"}},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", resp.StatusCode, body)
	}

	children, err := rf.store.ChildJobs(t.Context(), parent.Id)
	if err != nil || len(children) != 1 || children[0].Agent != "deploy" || children[0].Vars["env"] != "staging" {
		t.Fatalf("children after mid-run reload = %+v (err=%v), want 1 deploy child", children, err)
	}
}

func TestOnMergeControlPlaneFakeGHCapturesMergeSHA(t *testing.T) {
	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Feature with on_merge.",
				OnMerge: []factory.TriggerSpec{
					{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
				},
				Steps: []runnerv1.Step{
					{Name: "build", Run: "true"},
					{Name: "merge", Run: "jidoka merge"},
				},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy pipeline.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Target env"},
				},
				Steps: []runnerv1.Step{
					{Name: "deploy", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}

	f := newFixture(t)
	f.server.factory = fac
	f.server.engine.Factory = fac
	f.server.engine.AutoMerge = true
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Pipeline)

	// Start parent job and hand over PR #7 to control-plane auto-merge via fakegh.
	f.connect(t)
	parentJob := f.mustRunWith(t, "on-merge-e2e-auto", "default", "owner/repo", "Auto-merge deploy test", nil)
	parentRecord, err := f.store.Job(t.Context(), parentJob.Id)
	if err != nil {
		t.Fatal(err)
	}
	f.github.SetBranchPR(parentRecord.Branch(), 7, "OPEN", false)
	f.github.SetMergeSHA(7, "e2eautomerge1234567890")

	if _, err := f.store.QueueRun(t.Context(), parentJob.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || runReq == nil {
		t.Fatalf("Assign = %+v, err = %v", runReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", f.token, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #7."},
		Ship:   &runnerv1.Ship{Verdict: ship.Accepted, Head: "fakehead"},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete status = %d: %s", resp.StatusCode, body)
	}

	// CheckPRs auto-merges through the GitHub forge (gh pr merge, then pr view --json mergeCommit) and fires on_merge with MergeSHA.
	if err := f.server.engine.CheckPRs(t.Context()); err != nil {
		t.Fatalf("CheckPRs: %v", err)
	}
	children, err := f.store.ChildJobs(t.Context(), parentJob.Id)
	if err != nil || len(children) != 1 {
		t.Fatalf("children = %+v (err=%v), want 1", children, err)
	}
	if children[0].MergeSHA != "e2eautomerge1234567890" || children[0].Agent != "deploy" || children[0].Vars["environment"] != "staging" {
		t.Fatalf("auto-merged child = %+v", children[0])
	}

	// GetJob of the parent reports trigger_origin="on_merge" and planned pending steps.
	detail := f.jobDetail(t, parentJob.Id)
	if len(detail.Children) != 1 {
		t.Fatalf("children = %v, want 1", detail.Children)
	}
	if detail.Children[0].TriggerOrigin != "on_merge" {
		t.Fatalf("child TriggerOrigin = %q, want on_merge", detail.Children[0].TriggerOrigin)
	}
	if got, want := childSteps(detail.Children[0]), []childStepSummary{{Name: "deploy", State: jidokav1.StepState_STEP_STATE_PENDING}}; !slices.Equal(got, want) {
		t.Fatalf("child steps = %+v, want %+v", got, want)
	}
}

func TestChildJobViewsEnrichedLifecycle(t *testing.T) {
	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Parent pipeline.",
				Steps: []runnerv1.Step{
					{Name: "build", Run: "true"},
					{Name: "start-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy"}},
				},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Gated deploy pipeline.",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "stage", Run: "true"},
					{Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Promote to production?"}},
					{Name: "prod", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}

	f := newFixture(t)
	f.server.factory = fac
	f.server.engine.Factory = fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Pipeline)

	deployToken1, err := f.identity.CreateToken(t.Context(), "vm-deploy-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	deployToken2, err := f.identity.CreateToken(t.Context(), "vm-deploy-2", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}

	// Start and complete parent job, triggering deploy child.
	f.connect(t)
	parentJob := f.mustRunWith(t, "enriched-child-parent", "default", "owner/repo", "Release v2", nil)
	if _, err := f.store.QueueRun(t.Context(), parentJob.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	parentReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || parentReq == nil {
		t.Fatalf("Assign parent = %+v, err = %v", parentReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+parentReq.RunID+"/complete", f.token, runnerv1.Completion{
		State:    string(runs.Succeeded),
		Report:   &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Built."},
		Triggers: []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy"}},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete parent status = %d: %s", resp.StatusCode, body)
	}

	fetchChild := func(t *testing.T) *jidokav1.ChildJob {
		t.Helper()
		children := f.jobDetail(t, parentJob.Id).Children
		if len(children) != 1 {
			t.Fatalf("children = %v, want 1", children)
		}
		return children[0]
	}

	// 1. Queued: trigger_origin is the step name, steps are all pending, runner empty.
	child := fetchChild(t)
	if child.Pipeline != "deploy" || child.State != jidokav1.JobState_JOB_STATE_QUEUED || child.Title != "Release v2" || child.TriggerOrigin != "start-deploy" || child.Runner != "" {
		t.Fatalf("queued child = %v", child)
	}
	if len(child.Steps) != 4 || child.Steps[0].State != jidokav1.StepState_STEP_STATE_PENDING || child.Steps[3].State != jidokav1.StepState_STEP_STATE_PENDING {
		t.Fatalf("queued child steps = %v", child.Steps)
	}

	// 2. Running: runner is assigned and live started step events drive step states.
	if _, err := f.store.QueueRun(t.Context(), child.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	childReq1, err := f.server.engine.Assign(t.Context(), "vm-deploy-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || childReq1 == nil {
		t.Fatalf("Assign child run 1 = %+v, err = %v", childReq1, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+childReq1.RunID+"/events", deployToken1, runnerv1.RunEventBatch{
		Events: []json.RawMessage{
			json.RawMessage(`{"sequence":1,"time":"2026-11-29T10:00:00Z","type":"step.started","message":"name=checkout"}`),
			json.RawMessage(`{"sequence":2,"time":"2026-11-29T10:00:02Z","type":"step.started","message":"name=stage"}`),
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("events status = %d: %s", resp.StatusCode, body)
	}
	child = fetchChild(t)
	if child.State != jidokav1.JobState_JOB_STATE_RUNNING || child.Runner != "vm-deploy-1" {
		t.Fatalf("running child = %v", child)
	}
	wantRunning := []jidokav1.StepState{jidokav1.StepState_STEP_STATE_SUCCEEDED, jidokav1.StepState_STEP_STATE_RUNNING, jidokav1.StepState_STEP_STATE_PENDING, jidokav1.StepState_STEP_STATE_PENDING}
	for i, want := range wantRunning {
		if child.Steps[i].State != want {
			t.Fatalf("running step[%d] (%s) = %s, want %s (all=%v)", i, child.Steps[i].Name, child.Steps[i].State, want, child.Steps)
		}
	}

	// 3. Waiting at gate: exposes gate_step, gate_message, pre-gate durations, and pending post-gate step.
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+childReq1.RunID+"/complete", deployToken1, runnerv1.Completion{
		State:      string(runs.Waiting),
		GateStep:   "approve-prod",
		Checkpoint: &runnerv1.Checkpoint{Patch: []byte("stage-patch")},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded", DurationMillis: 2000},
			{Name: "stage", Kind: "step", State: "succeeded", DurationMillis: 5000},
			{Name: "approve-prod", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "prod", Kind: "step", State: runnerv1.StageSkipped},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete child waiting status = %d: %s", resp.StatusCode, body)
	}
	child = fetchChild(t)
	if child.State != jidokav1.JobState_JOB_STATE_WAITING || child.GateStep != "approve-prod" || child.GateMessage != "Promote to production?" || child.Runner != "vm-deploy-1" {
		t.Fatalf("waiting child = %v", child)
	}
	wantWaiting := []childStepSummary{
		{Name: "checkout", State: jidokav1.StepState_STEP_STATE_SUCCEEDED, DurationMillis: 2000},
		{Name: "stage", State: jidokav1.StepState_STEP_STATE_SUCCEEDED, DurationMillis: 5000},
		{Name: "approve-prod", State: jidokav1.StepState_STEP_STATE_WAITING},
		{Name: "prod", State: jidokav1.StepState_STEP_STATE_PENDING},
	}
	if got := childSteps(child); !slices.Equal(got, wantWaiting) {
		t.Fatalf("waiting child steps = %+v, want %+v", got, wantWaiting)
	}

	// 4. Approve gate, resume on a second runner, and finish: steps stitch cleanly with approved gate and summary.
	if _, err := f.approveGate(t, child.Id, "Ship it", f.token); err != nil {
		t.Fatalf("approve child gate: %v", err)
	}
	if _, err := f.store.QueueRun(t.Context(), child.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	childReq2, err := f.server.engine.Assign(t.Context(), "vm-deploy-2", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || childReq2 == nil {
		t.Fatalf("Assign child run 2 = %+v, err = %v", childReq2, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+childReq2.RunID+"/complete", deployToken2, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Promoted to production."},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded", DurationMillis: 1000},
			{Name: "stage", Kind: "step", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
			{Name: "approve-prod", Kind: "gate", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
			{Name: "prod", Kind: "step", State: "succeeded", DurationMillis: 3000},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete child run 2 status = %d: %s", resp.StatusCode, body)
	}
	child = fetchChild(t)
	if child.State != jidokav1.JobState_JOB_STATE_DONE || child.Runner != "vm-deploy-2" || child.Summary != "Promoted to production." || child.GateMessage != "" {
		t.Fatalf("done child = %v", child)
	}
	wantDone := []childStepSummary{
		{Name: "checkout", State: jidokav1.StepState_STEP_STATE_SUCCEEDED, DurationMillis: 2000},
		{Name: "stage", State: jidokav1.StepState_STEP_STATE_SUCCEEDED, DurationMillis: 5000},
		{Name: "approve-prod", State: jidokav1.StepState_STEP_STATE_APPROVED},
		{Name: "prod", State: jidokav1.StepState_STEP_STATE_SUCCEEDED, DurationMillis: 3000},
	}
	if got := childSteps(child); !slices.Equal(got, wantDone) {
		t.Fatalf("done child steps = %+v, want %+v", got, wantDone)
	}
}

func TestChildJobViewsDeniedGateAndFailureSummary(t *testing.T) {
	fac := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Parent pipeline.",
				Steps: []runnerv1.Step{
					{Name: "trigger-a", Trigger: &runnerv1.Trigger{Pipeline: "gated"}},
					{Name: "trigger-b", Trigger: &runnerv1.Trigger{Pipeline: "simple"}},
				},
			},
			"gated": {
				Name:        "gated",
				Description: "Gated child.",
				Steps: []runnerv1.Step{
					{Name: "plan", Run: "true"},
					{Name: "approve", Gate: &runnerv1.Gate{Message: "Proceed?"}},
					{Name: "apply", Run: "true"},
				},
			},
			"simple": {
				Name:        "simple",
				Description: "Simple child.",
				Steps: []runnerv1.Step{
					{Name: "check", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}

	f := newFixture(t)
	f.server.factory = fac
	f.server.engine.Factory = fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Pipeline)

	f.connect(t)
	parentJob := f.mustRunWith(t, "child-denied-failed-parent", "default", "owner/repo", "Check denied and failed children", nil)
	if _, err := f.store.QueueRun(t.Context(), parentJob.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	parentReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || parentReq == nil {
		t.Fatalf("Assign parent = %+v, err = %v", parentReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+parentReq.RunID+"/complete", f.token, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Triggered children."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "trigger-a", Pipeline: "gated"},
			{Step: "trigger-b", Pipeline: "simple"},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete parent status = %d: %s", resp.StatusCode, body)
	}

	children, err := f.store.ChildJobs(t.Context(), parentJob.Id)
	if err != nil || len(children) != 2 {
		t.Fatalf("ChildJobs = %+v (err=%v), want 2", children, err)
	}
	gatedID, simpleID := children[0].ID, children[1].ID

	// Pause gated child at gate, then deny it.
	if _, err := f.store.QueueRun(t.Context(), gatedID, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	gatedReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || gatedReq == nil {
		t.Fatalf("Assign gated = %+v, err = %v", gatedReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+gatedReq.RunID+"/complete", f.token, runnerv1.Completion{
		State:      string(runs.Waiting),
		GateStep:   "approve",
		Checkpoint: &runnerv1.Checkpoint{Patch: []byte("p")},
		Stages: []runnerv1.StageResult{
			{Name: "plan", Kind: "step", State: "succeeded", DurationMillis: 1500},
			{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "apply", Kind: "step", State: runnerv1.StageSkipped},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete gated waiting status = %d: %s", resp.StatusCode, body)
	}
	if _, err := f.denyGate(t, gatedID, "Freeze active", f.token); err != nil {
		t.Fatalf("deny gated: %v", err)
	}

	// Fail simple child without a report so Summary falls back to LatestMessage.
	if _, err := f.store.QueueRun(t.Context(), simpleID, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	simpleReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || simpleReq == nil {
		t.Fatalf("Assign simple = %+v, err = %v", simpleReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+simpleReq.RunID+"/complete", f.token, runnerv1.Completion{
		State: string(runs.Failed),
		Error: "step check: exit status 1",
		Stages: []runnerv1.StageResult{
			{Name: "check", Kind: "step", State: "failed", DurationMillis: 900, Error: "exit status 1"},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete simple failed status = %d: %s", resp.StatusCode, body)
	}

	detail := f.jobDetail(t, parentJob.Id)
	if len(detail.Children) != 2 {
		t.Fatalf("children = %v, want 2", detail.Children)
	}

	denied := detail.Children[0]
	if denied.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied.TriggerOrigin != "trigger-a" || denied.GateMessage != "" || !strings.Contains(denied.Summary, "Freeze active") {
		t.Fatalf("denied child = %v", denied)
	}
	wantDeniedSteps := []childStepSummary{
		{Name: "plan", State: jidokav1.StepState_STEP_STATE_SUCCEEDED, DurationMillis: 1500},
		{Name: "approve", State: jidokav1.StepState_STEP_STATE_DENIED},
		{Name: "apply", State: jidokav1.StepState_STEP_STATE_SKIPPED},
	}
	if got := childSteps(denied); !slices.Equal(got, wantDeniedSteps) {
		t.Fatalf("denied child steps = %+v, want %+v", got, wantDeniedSteps)
	}

	failed := detail.Children[1]
	if failed.State != jidokav1.JobState_JOB_STATE_FAILED || failed.TriggerOrigin != "trigger-b" || !strings.Contains(failed.Summary, "exit status 1") {
		t.Fatalf("failed child = %v", failed)
	}
	if len(failed.Steps) != 1 || failed.Steps[0].Name != "check" || failed.Steps[0].State != jidokav1.StepState_STEP_STATE_FAILED || failed.Steps[0].Error != "exit status 1" {
		t.Fatalf("failed child steps = %v", failed.Steps)
	}
}

func TestBuildChildStepsApprovedThenCancelledKeepsPostGateStepsSkipped(t *testing.T) {
	pipeline := []stepView{
		{Name: "plan"},
		{Name: "approve"},
		{Name: "apply"},
	}
	runs := []runstore.Run{
		{
			ID:     "run_1",
			Status: runs.Waiting,
			Stages: []runnerv1.StageResult{
				{Name: "plan", Kind: "step", State: "succeeded", DurationMillis: 1200},
				{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
				{Name: "apply", Kind: "step", State: runnerv1.StageSkipped},
			},
		},
	}

	resumingChild := jobstore.Job{Job: jobs.Job{
		State: jobs.Working,
		Gate:  &jobs.Gate{Step: "approve", Decision: jobs.Approved},
	}}
	wantResuming := []childStepView{
		{Name: "plan", State: "succeeded", DurationMillis: 1200},
		{Name: "approve", State: "approved"},
		{Name: "apply", State: "pending"},
	}
	if got := buildChildSteps(pipeline, resumingChild, runs, nil, JobQueued); !slices.Equal(got, wantResuming) {
		t.Fatalf("resuming child steps = %+v, want %+v", got, wantResuming)
	}

	cancelledChild := jobstore.Job{Job: jobs.Job{
		State: jobs.Cancelled,
		Gate:  &jobs.Gate{Step: "approve", Decision: jobs.Approved},
	}}
	wantCancelled := []childStepView{
		{Name: "plan", State: "succeeded", DurationMillis: 1200},
		{Name: "approve", State: "approved"},
		{Name: "apply", State: "skipped"},
	}
	if got := buildChildSteps(pipeline, cancelledChild, runs, nil, JobCancelled); !slices.Equal(got, wantCancelled) {
		t.Fatalf("cancelled-after-approval child steps = %+v, want %+v", got, wantCancelled)
	}
}

func TestReloadAndHTTPRejectEmptyInheritedTriggerAndOnMergeInputs(t *testing.T) {
	rf := newReloadFixture(t)
	pipelinesDir := filepath.Join(rf.factoryDir, "pipelines")
	automationsDir := filepath.Join(rf.factoryDir, "automations")
	if err := os.MkdirAll(automationsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(pipelinesDir, "deploy.yaml"), `description: Deploy target.
inputs:
  environment:
    description: Required target environment
steps:
  - name: deploy
    run: echo deploy
`)

	// 1. Reload rejects empty inherited default for trigger step.
	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), `description: Default with empty inherited default.
inputs:
  environment:
    default: ""
steps:
  - name: build
    run: echo build
  - name: kick-deploy
    trigger: deploy
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "requires non-empty input") {
		t.Fatalf("reload with empty inherited trigger default = (%d, %q), want 400 requires non-empty input", status, errMsg)
	}

	// 2. Reload rejects empty inherited default for on_merge rule.
	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), `description: Default with empty inherited on_merge default.
inputs:
  environment:
    default: ""
on_merge:
  pipeline: deploy
steps:
  - name: build
    run: echo build
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "requires non-empty input") {
		t.Fatalf("reload with empty inherited on_merge default = (%d, %q), want 400 requires non-empty input", status, errMsg)
	}

	// 3. Reload accepts optional parent inputs with non-empty defaults (trigger, on_merge, extends, chained).
	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), `description: Default with trigger and on_merge inheriting staging.
inputs:
  environment:
    default: staging
  notes:
    default: ""
on_merge:
  pipeline: deploy
steps:
  - name: build
    run: echo build
  - name: kick-deploy
    trigger: deploy
`)
	writeFile(t, filepath.Join(pipelinesDir, "extended.yaml"), `extends: default
`)
	writeFile(t, filepath.Join(pipelinesDir, "chained.yaml"), `description: Chained entry pipeline.
inputs:
  environment:
    default: dev
steps:
  - name: kick-default
    trigger: default
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("reload with valid non-empty defaults = (%d, %q), want 200", status, errMsg)
	}

	// 4. Reload rejects file automation that overrides inherited required input to "".
	badAutoPath := filepath.Join(automationsDir, "bad.md")
	writeFile(t, badAutoPath, "---\nrepo: owner/alpha\npipeline: default\nvars:\n  environment: \"\"\n---\nRun bad deploy.\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "must not be empty") {
		t.Fatalf("reload with empty file automation var = (%d, %q), want 400 must not be empty", status, errMsg)
	}
	if err := os.Remove(badAutoPath); err != nil {
		t.Fatal(err)
	}

	// 5. CreateJob rejects empty caller override on default (both explicit and omitted),
	//    extended, and chained pipelines.
	for _, pipeline := range []string{"", "default", "extended", "chained"} {
		_, err := rf.runWith(t, "empty-override-"+pipeline, pipeline, "owner/alpha", "Empty override should be rejected", map[string]string{"environment": ""})
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("CreateJob (%q, env=\"\"): err = %v, want INVALID_ARGUMENT must not be empty", pipeline, err)
		}
	}

	// 6. MCP run_job rejects empty caller override.
	mcpResult := rf.mcpTool(t, rf.token, "run_job", map[string]any{
		"repo":     "owner/alpha",
		"pipeline": "default",
		"vars":     map[string]string{"environment": ""},
		"prompt":   "Empty MCP override should fail",
	})
	if !mcpResult.IsError || !strings.Contains(mcpResult.Content[0].Text, "must not be empty") {
		t.Fatalf("MCP run_job(env=\"\") = %+v, want error containing must not be empty", mcpResult)
	}

	// 7. UI automation create rejects empty caller override; valid creation succeeds;
	//    UI automation update rejects empty override; RunAutomation rejects empty override.
	deployAuto := func(inputs map[string]string) *jidokav1.AutomationSpec {
		return &jidokav1.AutomationSpec{Repository: "owner/alpha", Pipeline: "default", Prompt: "Deploy nightly", Inputs: inputs}
	}
	if _, err := rf.createAutomation(t, "deploy-auto", deployAuto(map[string]string{"environment": ""})); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("CreateAutomation (env=\"\") err = %v, want INVALID_ARGUMENT must not be empty", err)
	}
	if _, err := rf.createAutomation(t, "deploy-auto", deployAuto(nil)); err != nil {
		t.Fatalf("CreateAutomation (default) = %v, want success", err)
	}
	if _, err := rf.updateAutomation(t, "deploy-auto", deployAuto(map[string]string{"environment": ""})); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("UpdateAutomation (env=\"\") err = %v, want INVALID_ARGUMENT must not be empty", err)
	}
	emptyInputs := &jidokav1.PipelineInputValues{Values: map[string]string{"environment": ""}}
	if _, err := rf.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-auto", Inputs: emptyInputs}); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("RunAutomation (env=\"\") err = %v, want INVALID_ARGUMENT must not be empty", err)
	}

	// 8. Submitting default (without empty override) creates the parent job and delivers the child trigger.
	runnerToken := rf.newToken(t, "runner-inherited", identity.RoleRunner)
	parent := rf.mustRunWith(t, "valid-default-inherited", "default", "owner/alpha", "Ship with inherited default", map[string]string{"notes": ""})
	if err := rf.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, body := rf.call(t, http.MethodPost, "/api/v1/runners/poll", runnerToken, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll = (%d, %s)", resp.StatusCode, body)
	}
	var runReq runnerv1.RunRequest
	if err := json.Unmarshal(body, &runReq); err != nil {
		t.Fatal(err)
	}
	if resp, body := rf.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", runnerToken, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "kick-deploy", Pipeline: "deploy"},
		},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = (%d, %s)", resp.StatusCode, body)
	}
	children, err := rf.store.ChildJobs(t.Context(), parent.Id)
	if err != nil || len(children) != 1 || children[0].Agent != "deploy" || children[0].Vars["environment"] != "staging" {
		t.Fatalf("children = %+v (err=%v), want 1 deploy child with environment=staging", children, err)
	}

	// 9. Running the automation without an empty override succeeds with the non-empty default.
	started, err := rf.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-auto"})
	if err != nil || !started.Created {
		t.Fatalf("RunAutomation (default) = %v, err = %v, want a new job", started, err)
	}
	if started.Job.Inputs["environment"] != "staging" {
		t.Fatalf("automation job inputs = %+v, want environment=staging", started.Job.Inputs)
	}
}
