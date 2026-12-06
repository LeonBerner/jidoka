package controlplane

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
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
	again, err := f.createJob(t, f.token, promptJob("linear:ENG-142"))
	if err != nil || again.Created || again.Job.Id != first.Id {
		t.Fatalf("repeat = %v, err = %v", again, err)
	}
}

func TestCreateJobWithoutAPipelineUsesTheDefault(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	request := promptJob("one-off")
	request.Pipeline = ""
	created, err := f.createJob(t, f.token, request)
	if err != nil || created.Job.Pipeline != "default" {
		t.Fatalf("created = %v, err = %v", created, err)
	}
}

func TestCreateJobTakesTheTitleFromTheRequest(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	request := promptJob("titled")
	request.Title = "  Retry uploads  "
	created, err := f.createJob(t, f.token, request)
	if err != nil || created.Job.Title != "Retry uploads" {
		t.Fatalf("created = %v, err = %v", created, err)
	}
}

func TestCreateJobRejectsBadRequests(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	for name, change := range map[string]func(*jidokav1.CreateJobRequest){
		"no key":           func(r *jidokav1.CreateJobRequest) { r.Key = "" },
		"long key":         func(r *jidokav1.CreateJobRequest) { r.Key = strings.Repeat("k", 201) },
		"unknown pipeline": func(r *jidokav1.CreateJobRequest) { r.Pipeline = "missing" },
		"no repository":    func(r *jidokav1.CreateJobRequest) { r.Repository = "" },
		"other repository": func(r *jidokav1.CreateJobRequest) { r.Repository = "owner/other" },
		"unknown input":    func(r *jidokav1.CreateJobRequest) { r.Inputs = map[string]string{"branch": "main"} },
		"repo as an input": func(r *jidokav1.CreateJobRequest) { r.Inputs = map[string]string{"repo": "owner/repo"} },
		"no prompt":        func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "  \n"} },
		"no work":          func(r *jidokav1.CreateJobRequest) { r.Work = nil },
		"no issue number":  func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_IssueNumber{} },
		"negative issue":   func(r *jidokav1.CreateJobRequest) { r.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: -3} },
		"bad base branch":  func(r *jidokav1.CreateJobRequest) { r.BaseBranch = "--force" },
	} {
		request := promptJob("k")
		change(request)
		if _, err := f.createJob(t, f.token, request); codeOf(err) != connect.CodeInvalidArgument {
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
		if got := jobStateOf(jobstore.Job{Job: jobs.Job{State: jobs.State(test.state)}}, test.running); got != test.want {
			t.Errorf("%s running=%v = %s, want %s", test.state, test.running, got, test.want)
		}
	}
}

func TestJobProceduresGetListAndCancel(t *testing.T) {
	f := newFixture(t)
	created := f.run(t, "k1")

	if got := f.getJob(t, created.Id); got.Id != created.Id {
		t.Fatalf("job = %v", got)
	}
	if _, err := f.getJobAs(t, "j_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing job: err = %v", err)
	}

	if list := f.jobList(t, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || list.Jobs[0].Id != created.Id {
		t.Fatalf("list = %v", list)
	}

	// Jobs never wait for a person's answer, so nothing takes one.
	if response, _ := f.call(t, http.MethodPost, "/jidoka/jobs/"+created.Id+"/input", f.token, map[string]string{"text": "Postgres"}); response.StatusCode != http.StatusNotFound {
		t.Fatalf("input: status = %d", response.StatusCode)
	}

	cancelled, err := f.cancelJob(t, created.Id, f.token)
	if err != nil || cancelled.State != jidokav1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("cancelled = %v, err = %v", cancelled, err)
	}
}

// A job shows what its runs used, and starting to run counts as an update.
func TestJobShowsProgressTokensAndCost(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	f.store.SetClock(func() time.Time { return start })
	created := f.run(t, "linear:ENG-148")
	if detail := f.jobDetail(t, created.Id); detail.Figures.Tokens != 0 || detail.Figures.CostUsd != nil {
		t.Fatalf("created = %v", detail)
	}
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	claimed := start.Add(time.Minute)
	f.store.SetClock(func() time.Time { return claimed })
	response, body := f.call(t, http.MethodPost, "/api/v1/runners/poll", f.token, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	var run runnerv1.RunRequest
	if response.StatusCode != http.StatusOK || json.Unmarshal(body, &run) != nil {
		t.Fatalf("poll = %d: %s", response.StatusCode, body)
	}
	event := json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:01:00Z","type":"step.started","message":"name=work"}`)
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/events", f.token, runnerv1.RunEventBatch{Events: []json.RawMessage{event}}); response.StatusCode != http.StatusOK {
		t.Fatalf("events = %d: %s", response.StatusCode, body)
	}

	running := f.jobDetail(t, created.Id)
	if running.Job.State != jidokav1.JobState_JOB_STATE_RUNNING || !running.Job.UpdatedAt.AsTime().Equal(claimed) {
		t.Fatalf("running = %v", running.Job)
	}
	if len(running.Runs) != 1 || running.Runs[0].State != jidokav1.RunState_RUN_STATE_RUNNING || running.Runs[0].Runner != "runner-1" {
		t.Fatalf("runs = %v", running.Runs)
	}

	tokens, cost := int64(1200), 0.42
	completion := runnerv1.Completion{State: string(runs.Succeeded), Tokens: &tokens, Cost: &cost, Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/complete", f.token, completion); response.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", response.StatusCode, body)
	}
	done := f.jobDetail(t, created.Id)
	if done.Job.State != jidokav1.JobState_JOB_STATE_DONE || done.Figures.Tokens != 1200 || done.Figures.CostUsd == nil || *done.Figures.CostUsd != 0.42 {
		t.Fatalf("done = %v", done)
	}
	if got := done.Runs[0]; got.Tokens == nil || *got.Tokens != 1200 || got.CostUsd == nil || *got.CostUsd != 0.42 || got.Report.GetSummary() != "Done" {
		t.Fatalf("run = %v", got)
	}
	if list := f.jobList(t, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || list.Jobs[0].State != jidokav1.JobState_JOB_STATE_DONE {
		t.Fatalf("list = %v", list)
	}
}

// A job's cost is the cost in its job's figures, across runs that did and
// did not report one. The self-test saw it null while the figures had one.
func TestJobCostMatchesJobFigures(t *testing.T) {
	f := newFixture(t)
	created := f.run(t, "linear:ENG-149")
	finish := func(cost *float64) {
		t.Helper()
		if err := f.server.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		response, body := f.call(t, http.MethodPost, "/api/v1/runners/poll", f.token, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
		var run runnerv1.RunRequest
		if response.StatusCode != http.StatusOK || json.Unmarshal(body, &run) != nil {
			t.Fatalf("poll = %d: %s", response.StatusCode, body)
		}
		tokens := int64(100)
		completion := runnerv1.Completion{State: string(runs.Succeeded), Tokens: &tokens, Cost: cost, Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
		if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/complete", f.token, completion); response.StatusCode != http.StatusNoContent {
			t.Fatalf("complete = %d: %s", response.StatusCode, body)
		}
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
	figures, want := f.jobDetail(t, created.Id).Figures, stored()
	if figures.CostUsd == nil || want.Cost == nil || *figures.CostUsd != *want.Cost || *want.Cost != first+second || figures.Tokens != 400 {
		t.Fatalf("cost_usd = %v, figures = %v, job figures = %v", figures.CostUsd, want.Cost, figures)
	}
}

func TestJobMergeGateIsSentOnceItRan(t *testing.T) {
	f := newFixture(t)
	created := f.run(t, "linear:ENG-192")

	// Before any merge gate runs, the job has no merge gate.
	if got := f.getJob(t, created.Id); got.MergeGate != nil || got.PullRequest != nil {
		t.Fatalf("job = %v", got)
	}
	if list := f.jobList(t, &jidokav1.ListJobsRequest{}); len(list.Jobs) != 1 || list.Jobs[0].MergeGate != nil {
		t.Fatalf("list = %v", list)
	}

	// After persisting a merge-gate verdict, both the single and the list job carry it.
	if _, _, err := f.store.Apply(t.Context(), created.Id, prOpened(91, "", &jobs.MergeGate{
		Decision: "human_review",
		Risk:     "medium",
		Reason:   "Modifies control plane HTTP response fields.",
	})); err != nil {
		t.Fatal(err)
	}
	check := func(where string, job *jidokav1.Job) {
		t.Helper()
		gate := job.MergeGate
		if gate == nil || gate.Decision != jidokav1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW || gate.Risk != jidokav1.MergeRisk_MERGE_RISK_MEDIUM || gate.Reason != "Modifies control plane HTTP response fields." {
			t.Fatalf("%s: merge gate = %v", where, gate)
		}
		if job.State != jidokav1.JobState_JOB_STATE_PR_READY || job.PullRequest.GetNumber() != 91 {
			t.Fatalf("%s: job = %v", where, job)
		}
	}
	check("get", f.getJob(t, created.Id))
	list := f.jobList(t, &jidokav1.ListJobsRequest{})
	if len(list.Jobs) != 1 {
		t.Fatalf("list = %v", list)
	}
	check("list", list.Jobs[0])
}

func TestCreateJobAndAutomationsAcceptRunsOn(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	// Invalid runs_on is rejected.
	bad := promptJob("bad-label")
	bad.RunsOn = []string{"bad label"}
	if _, err := f.createJob(t, f.token, bad); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad runs_on: err = %v", err)
	}

	// Valid runs_on is normalized, persisted, and returned on the job.
	request := promptJob("gpu-job")
	request.RunsOn = []string{" GPU ", "linux", "gpu"}
	created, err := f.createJob(t, f.token, request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(created.Job.RunsOn, ",") != "gpu,linux" {
		t.Fatalf("created runs_on = %v, want [gpu linux]", created.Job.RunsOn)
	}
	if fetched := f.getJob(t, created.Job.Id); strings.Join(fetched.RunsOn, ",") != "gpu,linux" {
		t.Fatalf("fetched runs_on = %v, want [gpu linux]", fetched.RunsOn)
	}

	// Automation create, manual run inheriting saved runs_on, and manual run with runs_on override.
	gpu := automationSpec("Run GPU benchmark.")
	gpu.RunsOn = []string{"GPU", "vpc"}
	if _, err := f.createAutomation(t, "gpu-nightly", gpu); err != nil {
		t.Fatalf("create automation: %v", err)
	}
	inherited, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "gpu-nightly"})
	if err != nil {
		t.Fatalf("run automation without override: %v", err)
	}
	if strings.Join(inherited.Job.RunsOn, ",") != "gpu,vpc" {
		t.Fatalf("inherited automation job runs_on = %v, want [gpu vpc]", inherited.Job.RunsOn)
	}
	if _, err := f.store.Cancel(t.Context(), inherited.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}

	overridden, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "gpu-nightly", RunsOn: &jidokav1.HostLabels{Labels: []string{"MacOS"}}})
	if err != nil {
		t.Fatalf("run automation: %v", err)
	}
	if strings.Join(overridden.Job.RunsOn, ",") != "macos" {
		t.Fatalf("automation job runs_on = %v, want [macos]", overridden.Job.RunsOn)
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

	// Polling runner receives declared inputs on RunRequest.Inputs and built-ins on RunRequest.Vars.
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	pollResp, pollBody := f.call(t, http.MethodPost, "/api/v1/runners/poll", f.token, runnerv1.PollRequest{Harnesses: []string{runnerv1.StepsHarness}})
	var runReq runnerv1.RunRequest
	if pollResp.StatusCode != http.StatusOK || json.Unmarshal(pollBody, &runReq) != nil {
		t.Fatalf("poll = %d %s", pollResp.StatusCode, pollBody)
	}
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

func TestCreateJobAcceptsAndReturnsHarnessAndModel(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	// An invalid harness is rejected.
	bad := promptJob("bad-harness")
	bad.Harness = "unknown"
	if _, err := f.createJob(t, f.token, bad); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad harness: err = %v", err)
	}

	// Without harness and model, the job has neither.
	plain, err := f.createJob(t, f.token, promptJob("plain-job"))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Job.Harness != "" || plain.Job.Model != "" {
		t.Fatalf("expected harness and model unset: %v", plain.Job)
	}

	// A valid harness and model are trimmed, persisted on the job, and returned on the job.
	request := promptJob("harness-job")
	request.Harness = " codex "
	request.Model = " gpt-5-codex "
	created, err := f.createJob(t, f.token, request)
	if err != nil {
		t.Fatal(err)
	}
	if created.Job.Harness != "codex" || created.Job.Model != "gpt-5-codex" {
		t.Fatalf("created = %v", created.Job)
	}
	if fetched := f.getJob(t, created.Job.Id); fetched.Harness != "codex" || fetched.Model != "gpt-5-codex" {
		t.Fatalf("fetched = %v", fetched)
	}
	stored, err := f.store.Job(t.Context(), created.Job.Id)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Harness != "codex" || stored.Model != "gpt-5-codex" {
		t.Fatalf("stored job = %+v", stored)
	}
	listed := 0
	for _, job := range f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs {
		if job.Id == created.Job.Id && job.Harness == "codex" && job.Model == "gpt-5-codex" {
			listed++
		}
	}
	if listed != 1 {
		t.Fatalf("list has %d jobs with the harness and model", listed)
	}
}
