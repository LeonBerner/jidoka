package controlplane

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestCreateJobStartsAQueuedJobAndAKeyRepeatsIt(t *testing.T) {
	f := newFixture(t)
	first := f.run(t, "linear:ENG-142")
	if first.State != jidokav1.JobState_JOB_STATE_QUEUED || first.Pipeline != "default" || first.Repository != "owner/repo" || first.CreatedBy != "runner-1" {
		t.Fatalf("job = %v", first)
	}
	if first.Title != "Add a retry to the upload client" {
		t.Fatalf("title = %q", first.Title)
	}
	entries, err := f.store.Entries(t.Context(), first.Id)
	if err != nil || len(entries) == 0 || !strings.Contains(entries[0].Body, "See ENG-142.") {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	if first.Harness != "" || first.Model != "" {
		t.Fatalf("a job asked for no harness or model has %q and %q", first.Harness, first.Model)
	}
	again, err := f.createJob(t, f.token, promptJob("linear:ENG-142"))
	if err != nil || again.Created || again.Job.Id != first.Id {
		t.Fatalf("repeat = %v, err = %v", again, err)
	}

	// With no pipeline the job takes the default, and a title in the request
	// names it, trimmed.
	request := promptJob("titled")
	request.Pipeline, request.Title = "", "  Retry uploads  "
	titled, err := f.createJob(t, f.token, request)
	if err != nil || titled.Job.Pipeline != "default" || titled.Job.Title != "Retry uploads" {
		t.Fatalf("titled = %v, err = %v", titled, err)
	}
}

func TestCreateJobRejectsBadRequests(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	onIssue := func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: 5} }
	for name, test := range map[string]struct {
		change func(*jidokav1.CreateJobRequest)
		// says is part of the error's message, when the test pins it.
		says string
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
		"an unknown harness":           {func(r *jidokav1.CreateJobRequest) { r.Harness = "unknown" }, ""},
	} {
		request := promptJob("k")
		test.change(request)
		if _, err := f.createJob(t, f.token, request); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: err = %v, want INVALID_ARGUMENT", name, err)
		}
	}
}

func TestJobStateFollowsTheJob(t *testing.T) {
	for _, test := range []struct {
		state   string
		running bool
		want    jidokav1.JobState
	}{
		{string(jobs.Working), false, jidokav1.JobState_JOB_STATE_QUEUED},
		{string(jobs.Working), true, jidokav1.JobState_JOB_STATE_RUNNING},
		{string(jobs.Waiting), false, jidokav1.JobState_JOB_STATE_WAITING},
		{string(jobs.PRReady), false, jidokav1.JobState_JOB_STATE_PR_READY},
		{string(jobs.Done), false, jidokav1.JobState_JOB_STATE_DONE},
		{string(jobs.Failed), false, jidokav1.JobState_JOB_STATE_FAILED},
		{string(jobs.Cancelled), false, jidokav1.JobState_JOB_STATE_CANCELLED},
	} {
		if got := jobStateOf(jobs.State(test.state), test.running); got != test.want {
			t.Errorf("%s running=%v = %s, want %s", test.state, test.running, got, test.want)
		}
	}
}

// A job shows what its runs used, and starting to run counts as an update. Its
// cost is the cost in its job's figures, across runs that did and did not
// report one. The self-test saw it null while the figures had one.
func TestJobShowsWhatItsRunsUsed(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	f.store.SetClock(func() time.Time { return start })
	created := f.run(t, "linear:ENG-149")
	if detail := f.jobDetail(t, created.Id); detail.Figures.Tokens != 0 || detail.Figures.CostUsd != nil {
		t.Fatalf("created = %v", detail)
	}
	claimed := start.Add(time.Minute)
	finish := func(cost *float64) {
		t.Helper()
		advance(t, f.server.engine, created.Id)
		f.store.SetClock(func() time.Time { return claimed })
		run := f.mustNextRun(t, f.token, stepsHello)
		f.ingest(t, run.RunID, json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:01:00Z","type":"step.started","message":"name=work"}`))
		running := f.jobDetail(t, created.Id)
		if running.Job.State != jidokav1.JobState_JOB_STATE_RUNNING || !running.Job.UpdatedAt.AsTime().Equal(claimed) {
			t.Fatalf("running = %v", running.Job)
		}
		if last := running.Runs[len(running.Runs)-1]; last.State != jidokav1.RunState_RUN_STATE_RUNNING || last.Runner != "runner-1" {
			t.Fatalf("runs = %v", running.Runs)
		}
		tokens := int64(100)
		completion := runnerv1.Completion{State: string(runs.Succeeded), Tokens: &tokens, Cost: cost, Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
		f.mustComplete(t, f.token, run.RunID, completion)
	}
	rerun := func() {
		t.Helper()
		if _, err := f.rerunJob(t, created.Id, "", f.token); err != nil {
			t.Fatal(err)
		}
	}
	// stored is what the job's figures say, read from the store.
	stored := func() insights.Figures {
		t.Helper()
		figures, err := f.server.insights.JobFigures(t.Context(), created.Id)
		if err != nil {
			t.Fatal(err)
		}
		return figures
	}

	finish(nil)
	if figures := f.jobDetail(t, created.Id).Figures; figures.CostUsd != nil || stored().Cost != nil {
		t.Fatalf("no cost reported: cost_usd = %v, figures = %v", figures.CostUsd, stored().Cost)
	}
	first, second := 0.42, 0.1
	rerun()
	finish(&first)
	rerun()
	finish(nil)
	rerun()
	finish(&second)
	done := f.jobDetail(t, created.Id)
	figures, want := done.Figures, stored()
	if figures.CostUsd == nil || want.Cost == nil || *figures.CostUsd != *want.Cost || *want.Cost != first+second || figures.Tokens != 400 {
		t.Fatalf("cost_usd = %v, figures = %v, job figures = %v", figures.CostUsd, want.Cost, figures)
	}
	if got := done.Runs[1]; done.Job.State != jidokav1.JobState_JOB_STATE_DONE || got.GetTokens() != 100 || got.CostUsd == nil || *got.CostUsd != first || got.Report.GetSummary() != "Done" {
		t.Fatalf("done = %v", done)
	}
	if list := f.jobList(t, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || list.Jobs[0].State != jidokav1.JobState_JOB_STATE_DONE {
		t.Fatalf("list = %v", list)
	}
}

func TestCreateJobValidatesPipelineInputsAndAppliesDefaults(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	regionDefault := "us-east-1"
	emptyDefault := ""
	f.server.factory.Pipelines["deploy"] = factory.Pipeline{
		Name:        "deploy",
		Description: "Deploy service.",
		Inputs: map[string]factory.Input{
			"environment": {Description: "Target environment"},
			"region":      {Description: "AWS region", Default: &regionDefault},
			"notes":       {Description: "Optional notes", Default: &emptyDefault},
		},
		Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
	}
	deploy := func(key string, inputs map[string]string) *jidokav1.CreateJobRequest {
		request := promptJob(key)
		request.Pipeline = "deploy"
		request.Inputs = inputs
		request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Deploy now."}
		return request
	}

	// Missing required input, empty required input, unknown input, oversize value, and NUL byte are all invalid.
	for name, inputs := range map[string]map[string]string{
		"missing required": nil,
		"empty required":   {"environment": ""},
		"unknown input":    {"environment": "staging", "bogus": "1"},
		"oversize value":   {"environment": strings.Repeat("a", factory.MaxInputBytes+1)},
		"NUL byte":         {"environment": "bad\x00env"},
	} {
		if _, err := f.createJob(t, f.token, deploy("bad-"+name, inputs)); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s: err = %v", name, err)
		}
	}

	// A valid request applies defaults and returns the resolved inputs on the created job, the fetched job and the list.
	created, err := f.createJob(t, f.token, deploy("deploy-1", map[string]string{"environment": "staging"}))
	if err != nil {
		t.Fatal(err)
	}
	wantInputs := map[string]string{"environment": "staging", "region": "us-east-1", "notes": ""}
	if !maps.Equal(created.Job.Inputs, wantInputs) {
		t.Fatalf("created inputs = %+v, want %+v", created.Job.Inputs, wantInputs)
	}
	if fetched := f.getJob(t, created.Job.Id); !maps.Equal(fetched.Inputs, wantInputs) {
		t.Fatalf("fetched inputs = %+v, want %+v", fetched.Inputs, wantInputs)
	}
	if list := f.jobList(t, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || !maps.Equal(list.Jobs[0].Inputs, wantInputs) {
		t.Fatalf("list = %v", list)
	}
	stored, err := f.store.Job(t.Context(), created.Job.Id)
	if err != nil || !maps.Equal(stored.Vars, wantInputs) {
		t.Fatalf("stored vars = %+v, err = %v", stored.Vars, err)
	}

	// A runner receives declared inputs on RunRequest.Inputs and built-ins on RunRequest.Vars.
	advance(t, f.server.engine, created.Job.Id)
	runReq := f.mustNextRun(t, f.token, stepsHello)
	if !maps.Equal(runReq.Inputs, wantInputs) {
		t.Fatalf("RunRequest.Inputs = %+v, want %+v", runReq.Inputs, wantInputs)
	}
	if runReq.Vars["repo"] != "owner/repo" || runReq.Vars["auto_merge"] != "true" || len(runReq.Vars) != 2 {
		t.Fatalf("RunRequest.Vars = %+v", runReq.Vars)
	}

	// An optional input can be explicitly overridden to the empty string.
	overridden, err := f.createJob(t, f.token, deploy("deploy-2", map[string]string{"environment": "prod", "region": ""}))
	if err != nil {
		t.Fatal(err)
	}
	if got := overridden.Job.Inputs; got["region"] != "" || got["environment"] != "prod" {
		t.Fatalf("explicit empty override inputs = %+v", got)
	}
}

func TestAutomationsAPIAndRunOverridesSupportInputs(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	regionDefault := "us-east-1"
	f.server.factory.Pipelines["deploy"] = factory.Pipeline{
		Name:        "deploy",
		Description: "Deploy service.",
		Inputs: map[string]factory.Input{
			"environment": {Description: "Target environment"},
			"region":      {Description: "AWS region", Default: &regionDefault},
		},
		Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
	}
	deploy := func(prompt string, inputs map[string]string) *jidokav1.AutomationSpec {
		spec := automationSpec(prompt)
		spec.Pipeline, spec.Inputs = "deploy", inputs
		return spec
	}

	// Missing required input and unknown input rejected on create.
	for name, inputs := range map[string]map[string]string{
		"missing required": nil,
		"unknown input":    {"environment": "staging", "bogus": "x"},
	} {
		if _, err := f.createAutomation(t, "deploy-staging", deploy("Deploy staging.", inputs)); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("create %s: err = %v", name, err)
		}
	}

	// Create automation with valid inputs.
	created, err := f.createAutomation(t, "deploy-staging", deploy("Deploy staging.", map[string]string{"environment": "staging"}))
	if err != nil || !maps.Equal(created.Spec.Inputs, map[string]string{"environment": "staging"}) {
		t.Fatalf("created = %v, err = %v", created, err)
	}

	// Update automation inputs (invalid rejected, valid persisted).
	if _, err := f.updateAutomation(t, "deploy-staging", deploy("Deploy staging.", map[string]string{"unknown": "x"})); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad update: err = %v", err)
	}
	saved := map[string]string{"environment": "staging", "region": "eu-west-1"}
	if _, err := f.updateAutomation(t, "deploy-staging", deploy("Deploy EU staging.", saved)); err != nil {
		t.Fatalf("update: %v", err)
	}

	// ListAutomations returns saved inputs.
	if listed := f.automations(t); len(listed) != 1 || !maps.Equal(listed[0].Spec.Inputs, saved) {
		t.Fatalf("automations = %v", listed)
	}

	// Run without override inherits saved inputs.
	inherited, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-staging"})
	if err != nil || !maps.Equal(inherited.Job.Inputs, saved) {
		t.Fatalf("inherited run job = %v, err = %v", inherited, err)
	}
	if _, err := f.store.Cancel(t.Context(), inherited.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}

	// Run with invalid inputs override is INVALID_ARGUMENT.
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-staging", Inputs: &jidokav1.PipelineInputValues{Values: map[string]string{"bogus": "nope"}}}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad run override: err = %v", err)
	}

	// Run with valid inputs override applies override + pipeline defaults without modifying saved automation.
	overridden, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-staging", Inputs: &jidokav1.PipelineInputValues{Values: map[string]string{"environment": "prod"}}})
	if err != nil || !maps.Equal(overridden.Job.Inputs, map[string]string{"environment": "prod", "region": "us-east-1"}) {
		t.Fatalf("overridden run job = %v, err = %v", overridden, err)
	}
}
