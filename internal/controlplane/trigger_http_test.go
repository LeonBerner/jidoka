package controlplane_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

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
	p := planetest.Start(t, planetest.Options{Factory: loaded, Config: func(c *config.Config) { c.Server.DefaultPipeline = "release" }})
	pipelines := planetest.Must(t, p.Operator.Pipelines.ListPipelines, &jidokav1.ListPipelinesRequest{}).Pipelines
	if len(pipelines) != 1 {
		t.Fatalf("pipelines = %v", pipelines)
	}
	triggerStep := pipelines[0].Steps[1]
	if triggerStep.Name != "start-deploy" || triggerStep.Trigger == nil || triggerStep.Trigger.Pipeline != "deploy" || triggerStep.Trigger.Inputs["environment"] != "staging" {
		t.Fatalf("triggerStep = %v", triggerStep)
	}
	if len(pipelines[0].OnMerge) != 1 || pipelines[0].OnMerge[0].Pipeline != "deploy" || pipelines[0].OnMerge[0].Inputs["environment"] != "staging" {
		t.Fatalf("onMerge = %v", pipelines[0].OnMerge)
	}
}

func titled(key, title string, inputs map[string]string) *jidokav1.CreateJobRequest {
	request := planetest.NewJob(key)
	request.Work, request.Inputs = &jidokav1.CreateJobRequest_Prompt{Prompt: title}, inputs
	return request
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

	p := planetest.Start(t, planetest.Options{Factory: fac})
	runner := p.NewRunner(t, "runner-1")
	parentJob := p.StartJob(t, titled("trigger-http-parent", "Ship trigger test", map[string]string{"environment": "dev"}))

	runReq := runner.Next(t)
	runner.Complete(t, runReq.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Built."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
		},
	})

	parentDetail := p.Job(t, parentJob.Id)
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

	childJob := p.Job(t, child.Id).Job
	if childJob.ParentId != parentJob.Id || childJob.Source != jobstore.OriginTrigger || childJob.Inputs["environment"] != "staging" {
		t.Fatalf("child job = %v", childJob)
	}

	listed := 0
	for _, item := range planetest.Must(t, p.Operator.Jobs.ListJobs, &jidokav1.ListJobsRequest{}).Jobs {
		if item.Id == child.Id && item.ParentId == parentJob.Id {
			listed++
		}
	}
	if listed != 1 {
		t.Fatalf("the child is listed %d times with its parent", listed)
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
				MergeGateRun: "merge",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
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

	p := planetest.Start(t, planetest.Options{Factory: fac})
	runner := p.NewRunner(t, "runner-1")
	parentJob := p.StartJob(t, titled("on-merge-e2e-auto", "Auto-merge deploy test", nil))
	p.GitHub.SetBranchPR("jidoka/"+parentJob.Id, 7, "OPEN", false)
	p.GitHub.SetMergeSHA(7, "e2eautomerge1234567890")

	runReq := runner.Next(t)
	runner.Complete(t, runReq.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Opened PR #7."},
	})
	gateReq := runner.Next(t)
	runner.Complete(t, gateReq.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merges once its checks pass."},
		Ship:   &runnerv1.Ship{Verdict: ship.Accepted, Head: gateReq.HeadSHA},
	})

	children := p.WaitForChildren(t, parentJob.Id, 1)
	if child := p.Job(t, children[0].Id).Job; child.Pipeline != "deploy" || child.Inputs["environment"] != "staging" {
		t.Fatalf("auto-merged child = %v", child)
	}
	if run := runner.Next(t); run.JobID != children[0].Id || run.MergeSHA != "e2eautomerge1234567890" {
		t.Fatalf("the child's run = %+v, want one that knows the merge commit", run)
	}

	detail := p.Job(t, parentJob.Id)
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

	p := planetest.Start(t, planetest.Options{Factory: fac})
	runner := p.NewRunner(t, "runner-1")

	deployer1 := p.NewRunner(t, "vm-deploy-1")
	deployer2 := p.NewRunner(t, "vm-deploy-2")

	parentJob := p.StartJob(t, titled("enriched-child-parent", "Release v2", nil))
	parentReq := runner.Next(t)
	runner.Complete(t, parentReq.RunID, runnerv1.Completion{
		State:    string(runs.Succeeded),
		Report:   &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Built."},
		Triggers: []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy"}},
	})

	fetchChild := func(t *testing.T) *jidokav1.ChildJob {
		t.Helper()
		children := p.Job(t, parentJob.Id).Children
		if len(children) != 1 {
			t.Fatalf("children = %v, want 1", children)
		}
		return children[0]
	}

	child := fetchChild(t)
	if child.Pipeline != "deploy" || child.State != jidokav1.JobState_JOB_STATE_QUEUED || child.Title != "Release v2" || child.TriggerOrigin != "start-deploy" || child.Runner != "" {
		t.Fatalf("queued child = %v", child)
	}
	if len(child.Steps) != 4 || child.Steps[0].State != jidokav1.StepState_STEP_STATE_PENDING || child.Steps[3].State != jidokav1.StepState_STEP_STATE_PENDING {
		t.Fatalf("queued child steps = %v", child.Steps)
	}

	childReq1 := deployer1.Next(t)
	if ack := deployer1.SendEvents(t, childReq1.RunID,
		json.RawMessage(`{"sequence":1,"time":"2026-11-29T10:00:00Z","type":"step.started","message":"name=checkout"}`),
		json.RawMessage(`{"sequence":2,"time":"2026-11-29T10:00:02Z","type":"step.started","message":"name=stage"}`),
	); ack.Error != "" {
		t.Fatalf("events: %s", ack.Error)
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

	deployer1.Complete(t, childReq1.RunID, runnerv1.Completion{
		State:      string(runs.Waiting),
		GateStep:   "approve-prod",
		Checkpoint: &runnerv1.Checkpoint{Patch: []byte("stage-patch")},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded", DurationMillis: 2000},
			{Name: "stage", Kind: "step", State: "succeeded", DurationMillis: 5000},
			{Name: "approve-prod", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "prod", Kind: "step", State: runnerv1.StageSkipped},
		},
	})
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

	planetest.Must(t, p.Operator.Jobs.ApproveGate, &jidokav1.ApproveGateRequest{JobId: child.Id, Reason: "Ship it"})
	childReq2 := deployer2.Next(t)
	deployer2.Complete(t, childReq2.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Promoted to production."},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded", DurationMillis: 1000},
			{Name: "stage", Kind: "step", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
			{Name: "approve-prod", Kind: "gate", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
			{Name: "prod", Kind: "step", State: "succeeded", DurationMillis: 3000},
		},
	})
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

	p := planetest.Start(t, planetest.Options{Factory: fac})
	runner := p.NewRunner(t, "runner-1")
	parentJob := p.StartJob(t, titled("child-denied-failed-parent", "Check denied and failed children", nil))
	parentReq := runner.Next(t)
	runner.Complete(t, parentReq.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Triggered children."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "trigger-a", Pipeline: "gated"},
			{Step: "trigger-b", Pipeline: "simple"},
		},
	})

	children := p.WaitForChildren(t, parentJob.Id, 2)
	gatedID, simpleID := children[0].Id, children[1].Id

	requests := map[string]*runnerv1.RunRequest{}
	for range children {
		request := runner.Next(t)
		requests[request.JobID] = request
	}
	gatedReq, simpleReq := requests[gatedID], requests[simpleID]
	if gatedReq == nil || simpleReq == nil {
		t.Fatalf("runs = %v, want one of each child", requests)
	}
	runner.Complete(t, gatedReq.RunID, runnerv1.Completion{
		State:      string(runs.Waiting),
		GateStep:   "approve",
		Checkpoint: &runnerv1.Checkpoint{Patch: []byte("p")},
		Stages: []runnerv1.StageResult{
			{Name: "plan", Kind: "step", State: "succeeded", DurationMillis: 1500},
			{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "apply", Kind: "step", State: runnerv1.StageSkipped},
		},
	})
	planetest.Must(t, p.Operator.Jobs.DenyGate, &jidokav1.DenyGateRequest{JobId: gatedID, Reason: "Freeze active"})

	runner.Complete(t, simpleReq.RunID, runnerv1.Completion{
		State: string(runs.Failed),
		Error: "step check: exit status 1",
		Stages: []runnerv1.StageResult{
			{Name: "check", Kind: "step", State: "failed", DurationMillis: 900, Error: "exit status 1"},
		},
	})

	detail := p.Job(t, parentJob.Id)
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
