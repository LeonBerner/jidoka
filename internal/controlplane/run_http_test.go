package controlplane_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestCreateJobStartsAQueuedJobAndAKeyRepeatsIt(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	create := p.Operator.Jobs.CreateJob
	first := p.StartJob(t, planetest.NewJob("linear:ENG-142"))
	if first.State != jidokav1.JobState_JOB_STATE_QUEUED || first.Pipeline != "default" || first.Repository != planetest.Repository || first.CreatedBy != planetest.OperatorName {
		t.Fatalf("job = %v", first)
	}
	if first.Title != "Add a retry to the upload client" {
		t.Fatalf("title = %q", first.Title)
	}
	if history := p.Job(t, first.Id).History; len(history) == 0 || !strings.Contains(history[0].Body, "See ENG-142.") {
		t.Fatalf("history = %v", history)
	}
	if first.Options.GetHarness() != "" || first.Options.GetModel() != "" {
		t.Fatalf("a job asked for no harness or model has %q and %q", first.Options.GetHarness(), first.Options.GetModel())
	}
	if again := planetest.Must(t, create, planetest.NewJob("linear:ENG-142")); again.Created || again.Job.Id != first.Id {
		t.Fatalf("repeat = %v", again)
	}

	request := planetest.NewJob("titled")
	request.Pipeline, request.Title = "", "  Retry uploads  "
	if titled := planetest.Must(t, create, request); titled.Job.Pipeline != "default" || titled.Job.Title != "Retry uploads" {
		t.Fatalf("titled = %v", titled)
	}
}

func TestCreateJobRejectsBadRequests(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	onIssue := func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: 5} }
	for name, test := range map[string]struct {
		change func(*jidokav1.CreateJobRequest)
		says   string
	}{
		"no key":                       {func(r *jidokav1.CreateJobRequest) { r.Key = "" }, ""},
		"long key":                     {func(r *jidokav1.CreateJobRequest) { r.Key = strings.Repeat("k", 201) }, ""},
		"unknown pipeline":             {func(r *jidokav1.CreateJobRequest) { r.Pipeline = "missing" }, ""},
		"no repository":                {func(r *jidokav1.CreateJobRequest) { r.Repository = "" }, ""},
		"other repository":             {func(r *jidokav1.CreateJobRequest) { r.Repository = "owner/other" }, "not connected"},
		"unknown input":                {func(r *jidokav1.CreateJobRequest) { r.Inputs = map[string]string{"branch": "main"} }, ""},
		"repo as an input":             {func(r *jidokav1.CreateJobRequest) { r.Inputs = map[string]string{"repo": "owner/repo"} }, `"repo"`},
		"repo as an input on an issue": {func(r *jidokav1.CreateJobRequest) { onIssue(r); r.Inputs = map[string]string{"repo": "owner/other"} }, `"repo"`},
		"no prompt":                    {func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "  \n"} }, ""},
		"no work":                      {func(r *jidokav1.CreateJobRequest) { r.Work = nil }, ""},
		"no issue number":              {func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_IssueNumber{} }, ""},
		"negative issue":               {func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: -3} }, ""},
		"bad base branch":              {func(r *jidokav1.CreateJobRequest) { r.BaseBranch = "--force" }, ""},
		"a label with a space":         {func(r *jidokav1.CreateJobRequest) { r.RunsOn = []string{"bad label"} }, ""},
		"an unknown harness":           {func(r *jidokav1.CreateJobRequest) { r.Options = &jidokav1.AgentOptions{Harness: new("unknown")} }, ""},
	} {
		request := planetest.NewJob("k")
		test.change(request)
		if _, err := planetest.Call(t, p.Operator.Jobs.CreateJob, request); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: err = %v, want INVALID_ARGUMENT", name, err)
		}
	}
}

func TestJobShowsWhatItsRunsUsed(t *testing.T) {
	clock := planetest.NewClock(time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC))
	p := planetest.Start(t, planetest.Options{Clock: clock})
	runner := p.NewRunner(t, "runner-1")
	created := p.StartJob(t, planetest.NewJob("linear:ENG-149"))
	if detail := p.Job(t, created.Id); detail.Figures.Tokens != 0 || detail.Figures.CostUsd != nil {
		t.Fatalf("created = %v", detail)
	}
	p.Queued(t, created.Id)
	clock.Advance(time.Minute)
	finish := func(cost *float64) *jidokav1.GetJobResponse {
		t.Helper()
		run := runner.Next(t)
		if ack := runner.SendEvents(t, run.RunID, json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:01:00Z","type":"step.started","message":"name=work"}`)); ack.Error != "" {
			t.Fatalf("events: %s", ack.Error)
		}
		running := p.Job(t, created.Id)
		if running.Job.State != jidokav1.JobState_JOB_STATE_RUNNING || !running.Job.UpdatedAt.AsTime().Equal(clock.Now()) {
			t.Fatalf("running = %v", running.Job)
		}
		if last := running.Runs[len(running.Runs)-1]; last.State != jidokav1.RunState_RUN_STATE_RUNNING || last.Runner != runner.Name {
			t.Fatalf("runs = %v", running.Runs)
		}
		runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Succeeded), Tokens: new(int64(100)), Cost: cost, Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}})
		return p.WaitForState(t, created.Id, jidokav1.JobState_JOB_STATE_DONE)
	}
	rerun := func() {
		t.Helper()
		planetest.Must(t, p.Operator.Jobs.RerunJob, &jidokav1.RerunJobRequest{JobId: created.Id})
	}

	if figures := finish(nil).Figures; figures.CostUsd != nil {
		t.Fatalf("no cost reported: cost_usd = %v", figures.CostUsd)
	}
	first, second := 0.42, 0.1
	rerun()
	finish(&first)
	rerun()
	finish(nil)
	rerun()
	done := finish(&second)
	if figures := done.Figures; figures.CostUsd == nil || *figures.CostUsd != first+second || figures.Tokens != 400 {
		t.Fatalf("figures = %v, want 400 tokens and $%v", figures, first+second)
	}
	if got := done.Runs[1]; got.GetTokens() != 100 || got.CostUsd == nil || *got.CostUsd != first || got.Report.GetSummary() != "Done" {
		t.Fatalf("done = %v", done)
	}
	if list := planetest.Must(t, p.Operator.Jobs.ListJobs, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || list.Jobs[0].State != jidokav1.JobState_JOB_STATE_DONE {
		t.Fatalf("list = %v", list)
	}
}

func TestCreateJobValidatesPipelineInputsAndAppliesDefaults(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}, factory.Pipeline{
		Name:        "deploy",
		Description: "Deploy service.",
		Inputs: map[string]factory.Input{
			"environment": {Description: "Target environment"},
			"region":      {Description: "AWS region", Default: new("us-east-1")},
			"notes":       {Description: "Optional notes", Default: new("")},
		},
		Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
	})})
	deploy := func(key string, inputs map[string]string) *jidokav1.CreateJobRequest {
		request := planetest.NewJob(key)
		request.Pipeline = "deploy"
		request.Inputs = inputs
		request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Deploy now."}
		return request
	}

	for name, inputs := range map[string]map[string]string{
		"missing required": nil,
		"empty required":   {"environment": ""},
		"unknown input":    {"environment": "staging", "bogus": "1"},
		"oversize value":   {"environment": strings.Repeat("a", factory.MaxInputBytes+1)},
		"NUL byte":         {"environment": "bad\x00env"},
	} {
		if _, err := planetest.Call(t, p.Operator.Jobs.CreateJob, deploy("bad-"+name, inputs)); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s: err = %v", name, err)
		}
	}

	created := p.StartJob(t, deploy("deploy-1", map[string]string{"environment": "staging"}))
	wantInputs := map[string]string{"environment": "staging", "region": "us-east-1", "notes": ""}
	if !maps.Equal(created.Inputs, wantInputs) {
		t.Fatalf("created inputs = %+v, want %+v", created.Inputs, wantInputs)
	}
	if fetched := p.Job(t, created.Id).Job; !maps.Equal(fetched.Inputs, wantInputs) {
		t.Fatalf("fetched inputs = %+v, want %+v", fetched.Inputs, wantInputs)
	}
	if list := planetest.Must(t, p.Operator.Jobs.ListJobs, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || !maps.Equal(list.Jobs[0].Inputs, wantInputs) {
		t.Fatalf("list = %v", list)
	}

	runReq := p.NewRunner(t, "runner-1").Next(t)
	if !maps.Equal(runReq.Inputs, wantInputs) {
		t.Fatalf("RunRequest.Inputs = %+v, want %+v", runReq.Inputs, wantInputs)
	}
	if runReq.Vars["repo"] != "owner/repo" || runReq.Vars["auto_merge"] != "true" || len(runReq.Vars) != 2 {
		t.Fatalf("RunRequest.Vars = %+v", runReq.Vars)
	}

	overridden := p.StartJob(t, deploy("deploy-2", map[string]string{"environment": "prod", "region": ""}))
	if got := overridden.Inputs; got["region"] != "" || got["environment"] != "prod" {
		t.Fatalf("explicit empty override inputs = %+v", got)
	}
}

func TestAutomationsAPIAndRunOverridesSupportInputs(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}, factory.Pipeline{
		Name:        "deploy",
		Description: "Deploy service.",
		Inputs: map[string]factory.Input{
			"environment": {Description: "Target environment"},
			"region":      {Description: "AWS region", Default: new("us-east-1")},
		},
		Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
	})})
	automations := p.Operator.Automations
	deploy := func(prompt string, inputs map[string]string) *jidokav1.AutomationSpec {
		return &jidokav1.AutomationSpec{Repository: planetest.Repository, Pipeline: "deploy", Prompt: prompt, Inputs: inputs}
	}

	for name, inputs := range map[string]map[string]string{
		"missing required": nil,
		"unknown input":    {"environment": "staging", "bogus": "x"},
	} {
		if _, err := planetest.Call(t, automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "deploy-staging", Spec: deploy("Deploy staging.", inputs)}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("create %s: err = %v", name, err)
		}
	}

	created := planetest.Must(t, automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "deploy-staging", Spec: deploy("Deploy staging.", map[string]string{"environment": "staging"})})
	if !maps.Equal(created.Automation.Spec.Inputs, map[string]string{"environment": "staging"}) {
		t.Fatalf("created = %v", created)
	}

	if _, err := planetest.Call(t, automations.UpdateAutomation, &jidokav1.UpdateAutomationRequest{Name: "deploy-staging", Spec: deploy("Deploy staging.", map[string]string{"unknown": "x"})}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad update: err = %v", err)
	}
	saved := map[string]string{"environment": "staging", "region": "eu-west-1"}
	planetest.Must(t, automations.UpdateAutomation, &jidokav1.UpdateAutomationRequest{Name: "deploy-staging", Spec: deploy("Deploy EU staging.", saved)})

	if listed := planetest.Must(t, automations.ListAutomations, &jidokav1.ListAutomationsRequest{}).Automations; len(listed) != 1 || !maps.Equal(listed[0].Spec.Inputs, saved) {
		t.Fatalf("automations = %v", listed)
	}

	inherited := planetest.Must(t, automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "deploy-staging"})
	if !maps.Equal(inherited.Job.Inputs, saved) {
		t.Fatalf("inherited run job = %v", inherited)
	}
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: inherited.Job.Id})

	if _, err := planetest.Call(t, automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "deploy-staging", Inputs: &jidokav1.PipelineInputValues{Values: map[string]string{"bogus": "nope"}}}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad run override: err = %v", err)
	}

	overridden := planetest.Must(t, automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "deploy-staging", Inputs: &jidokav1.PipelineInputValues{Values: map[string]string{"environment": "prod"}}})
	if !maps.Equal(overridden.Job.Inputs, map[string]string{"environment": "prod", "region": "us-east-1"}) {
		t.Fatalf("overridden run job = %v", overridden)
	}
}
