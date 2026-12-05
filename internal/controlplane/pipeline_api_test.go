package controlplane

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

func multiPipelineFactory() *factory.Factory {
	return &factory.Factory{
		Presets: map[string]factory.Preset{
			"default": {
				Name:        "default",
				Description: "Default pipeline.",
				OnMerge:     []factory.TriggerSpec{{Preset: "deploy"}},
				Steps: []runnerv1.Step{
					{Name: "work", Run: "true"},
					{Name: "trigger-deploy", Trigger: &runnerv1.Trigger{Preset: "deploy"}},
				},
			},
			"fast": {
				Name:        "fast",
				Description: "Fast pipeline.",
				Steps:       []runnerv1.Step{{Name: "work", Run: "true"}},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy pipeline.",
				Steps:       []runnerv1.Step{{Name: "deploy", Run: "true"}},
			},
		},
		Files: map[string]string{},
	}
}

func (f *fixture) useMultiPipelineFactory() {
	fac := multiPipelineFactory()
	f.server.factory = fac
	f.server.presets = presetViews(fac)
	f.server.engine.Factory = fac
	f.server.intake.Update("default", []string{"owner/repo"}, fac.Preset)
}

func TestPipelinesEndpointMatchesPresetsAndExposesTriggerPipelines(t *testing.T) {
	f := newFixture(t)
	f.useMultiPipelineFactory()

	respPipelines, bodyPipelines := f.call(t, http.MethodGet, "/api/v1/pipelines", f.token, nil)
	if respPipelines.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/pipelines status = %d: %s", respPipelines.StatusCode, bodyPipelines)
	}
	respPresets, bodyPresets := f.call(t, http.MethodGet, "/api/v1/presets", f.token, nil)
	if respPresets.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/presets status = %d: %s", respPresets.StatusCode, bodyPresets)
	}
	if string(bodyPipelines) != string(bodyPresets) {
		t.Fatalf("/api/v1/pipelines body != /api/v1/presets body:\npipelines=%s\npresets=%s", bodyPipelines, bodyPresets)
	}

	var payload struct {
		Default   string       `json:"default"`
		Pipelines []presetView `json:"pipelines"`
		Presets   []presetView `json:"presets"`
	}
	if err := json.Unmarshal(bodyPipelines, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload.Default != "default" || len(payload.Pipelines) != 3 || len(payload.Presets) != 3 {
		t.Fatalf("payload = %+v", payload)
	}
	def := payload.Pipelines[0]
	if def.Name != "default" || len(def.OnMerge) != 1 || def.OnMerge[0].Pipeline != "deploy" || def.OnMerge[0].Preset != "deploy" {
		t.Fatalf("default on_merge = %+v", def.OnMerge)
	}
	if trig := def.Steps[1].Trigger; trig == nil || trig.Pipeline != "deploy" || trig.Preset != "deploy" {
		t.Fatalf("default trigger step = %+v", trig)
	}
}

func TestCreateJobPipelineIsRunAndListed(t *testing.T) {
	f := newFixture(t)
	f.useMultiPipelineFactory()

	request := promptJob("run-with-pipeline")
	request.Pipeline = "fast"
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Run on fast pipeline"}
	response, err := f.createJob(t, f.token, request)
	if err != nil {
		t.Fatal(err)
	}
	created := response.Job
	if created.Pipeline != "fast" {
		t.Fatalf("created job = %v, want pipeline fast", created)
	}

	// Another job on the same pipeline, so the list has two.
	other := promptJob("run-with-pipeline-2")
	other.Pipeline = "fast"
	if _, err := f.createJob(t, f.token, other); err != nil {
		t.Fatal(err)
	}

	// ListJobs and GetJob include the pipeline.
	list := f.jobList(t, &jidokav1.ListJobsRequest{})
	if len(list.Jobs) != 2 {
		t.Fatalf("list jobs = %v", list)
	}
	for _, j := range list.Jobs {
		if j.Pipeline != "fast" {
			t.Fatalf("listed job = %v, want pipeline fast", j)
		}
	}
	if got := f.getJob(t, created.Id); got.Pipeline != "fast" {
		t.Fatalf("getJob = %v, want pipeline fast", got)
	}
	steps := f.jobDetail(t, created.Id).Steps
	if len(steps) != 1 || steps[0].Name != "work" {
		t.Fatalf("steps = %v", steps)
	}
}

func TestCreateJobUnknownPipelineAndChildPipeline(t *testing.T) {
	f := newFixture(t)
	f.useMultiPipelineFactory()

	// An unknown pipeline is INVALID_ARGUMENT.
	request := promptJob("unknown-pipeline")
	request.Pipeline = "nonexistent"
	if _, err := f.createJob(t, f.token, request); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), `pipeline "nonexistent" does not exist`) {
		t.Fatalf("unknown pipeline: err = %v", err)
	}

	// Trigger a child job and verify GetJob returns children[].pipeline.
	parentRequest := promptJob("parent-child-pipeline")
	parentRequest.Pipeline = "default"
	parentRequest.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Parent job"}
	created, err := f.createJob(t, f.token, parentRequest)
	if err != nil {
		t.Fatal(err)
	}
	parent := created.Job
	if _, err := f.store.QueueRun(t.Context(), parent.Id, runnerv1.StepsHarness, "", nil); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || runReq == nil {
		t.Fatalf("Assign = %+v, err = %v", runReq, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", f.token, runnerv1.Completion{
		State:    tickets.RunSucceeded,
		Report:   &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
		Triggers: []runnerv1.TriggerRequest{{Step: "trigger-deploy", Preset: "deploy"}},
	}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete status = %d: %s", resp.StatusCode, body)
	}

	detail := f.jobDetail(t, parent.Id)
	if len(detail.Children) != 1 || detail.Children[0].Pipeline != "deploy" {
		t.Fatalf("children = %v, want one child on pipeline deploy", detail.Children)
	}
}

func TestAutomationsEndpointsPipelineAliasesConflictsAndViews(t *testing.T) {
	f := newFixture(t)
	f.useMultiPipelineFactory()

	// POST /api/v1/automations with `pipeline`.
	resp, body := f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]any{
		"name":     "nightly-fast",
		"repo":     "owner/repo",
		"pipeline": "fast",
		"prompt":   "Run fast checks.",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/automations status = %d: %s", resp.StatusCode, body)
	}
	var created tickets.Automation
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.Pipeline != "fast" || created.Preset != "fast" {
		t.Fatalf("created automation = %+v, want pipeline=fast preset=fast", created)
	}

	// POST /api/v1/automations rejects conflicting pipeline and preset.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]any{
		"name":     "nightly-conflict",
		"repo":     "owner/repo",
		"pipeline": "fast",
		"preset":   "default",
		"prompt":   "Conflict.",
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "conflicting pipeline") {
		t.Fatalf("POST automation conflict = %d: %s", resp.StatusCode, body)
	}

	// PUT /api/v1/automations/{name} with `pipeline` updates automation and rejects conflict.
	resp, body = f.call(t, http.MethodPut, "/api/v1/automations/nightly-fast", f.token, map[string]any{
		"repo":     "owner/repo",
		"pipeline": "default",
		"prompt":   "Run default checks.",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/automations status = %d: %s", resp.StatusCode, body)
	}
	var updated tickets.Automation
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Pipeline != "default" || updated.Preset != "default" {
		t.Fatalf("updated automation = %+v, want pipeline=default preset=default", updated)
	}

	resp, body = f.call(t, http.MethodPut, "/api/v1/automations/nightly-fast", f.token, map[string]any{
		"repo":     "owner/repo",
		"pipeline": "fast",
		"preset":   "default",
		"prompt":   "Conflict.",
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "conflicting pipeline") {
		t.Fatalf("PUT automation conflict = %d: %s", resp.StatusCode, body)
	}

	// GET /api/v1/automations includes pipeline, preset, and agent.
	resp, body = f.call(t, http.MethodGet, "/api/v1/automations", f.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/automations status = %d: %s", resp.StatusCode, body)
	}
	var listed struct {
		Automations []sources.AutomationStatus `json:"automations"`
	}
	if err := json.Unmarshal(body, &listed); err != nil || len(listed.Automations) != 1 {
		t.Fatalf("listed automations = %+v, err = %v", listed, err)
	}
	if a := listed.Automations[0]; a.Pipeline != "default" || a.Preset != "default" || a.Agent != "default" {
		t.Fatalf("listed automation = %+v", a)
	}

	// POST /api/v1/automations/{name}/run accepts `pipeline` override and rejects conflicting values.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations/nightly-fast/run", f.token, map[string]any{
		"pipeline": "fast",
		"preset":   "default",
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "conflicting pipeline") {
		t.Fatalf("run automation conflict = %d: %s", resp.StatusCode, body)
	}

	resp, body = f.call(t, http.MethodPost, "/api/v1/automations/nightly-fast/run", f.token, map[string]any{
		"pipeline": "fast",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run automation with pipeline override = %d: %s", resp.StatusCode, body)
	}
	if tk := decodeTicket(t, body); tk.Agent != "fast" {
		t.Fatalf("run automation ticket.Agent = %q, want fast", tk.Agent)
	}
}

func TestMCPPipelineAliasesConflictsAndViews(t *testing.T) {
	f := newFixture(t)
	f.useMultiPipelineFactory()

	// Seed an automation for list_automations.
	if _, err := f.store.CreateAutomation(t.Context(), tickets.Automation{
		Name:     "nightly",
		Repo:     "owner/repo",
		Pipeline: "fast",
		Prompt:   "Check.",
	}); err != nil {
		t.Fatal(err)
	}

	// tools/list documents pipeline as primary parameter and keeps preset alias.
	tool, ok := findMCPTool("run_job")
	if !ok {
		t.Fatal("run_job tool missing")
	}
	props := tool.InputSchema["properties"].(map[string]any)
	if _, hasPipeline := props["pipeline"]; !hasPipeline {
		t.Fatal("run_job schema missing pipeline property")
	}
	if _, hasPreset := props["preset"]; !hasPreset {
		t.Fatal("run_job schema missing legacy preset property")
	}

	// run_job with pipeline succeeds and returns both pipeline and preset.
	res := f.mcpTool(t, f.token, "run_job", map[string]any{
		"repo":     "owner/repo",
		"prompt":   "Run via MCP pipeline",
		"pipeline": "fast",
	})
	if res.IsError {
		t.Fatalf("run_job with pipeline failed: %s", res.Content[0].Text)
	}
	ran := decodeMCPToolJSON[mcpRunJobResult](t, res)
	if ran.Pipeline != "fast" || ran.Preset != "fast" {
		t.Fatalf("run_job result = pipeline:%q preset:%q", ran.Pipeline, ran.Preset)
	}

	// run_job with legacy preset alias still works.
	res = f.mcpTool(t, f.token, "run_job", map[string]any{
		"repo":   "owner/repo",
		"prompt": "Run via MCP preset",
		"preset": "fast",
	})
	if res.IsError {
		t.Fatalf("run_job with preset failed: %s", res.Content[0].Text)
	}

	// run_job with conflicting pipeline and preset fails cleanly.
	res = f.mcpTool(t, f.token, "run_job", map[string]any{
		"repo":     "owner/repo",
		"prompt":   "Conflict",
		"pipeline": "fast",
		"preset":   "default",
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "conflicting pipeline") {
		t.Fatalf("run_job conflict = %+v, want conflicting pipeline error", res)
	}

	// list_jobs includes pipeline and preset.
	listRes := decodeMCPToolJSON[struct {
		Jobs []mcpJobSummary `json:"jobs"`
	}](t, f.mcpTool(t, f.token, "list_jobs", nil))
	if len(listRes.Jobs) < 2 || listRes.Jobs[0].Pipeline != "fast" || listRes.Jobs[0].Preset != "fast" {
		t.Fatalf("list_jobs = %+v", listRes.Jobs)
	}

	// get_job includes pipeline and preset.
	getRes := decodeMCPToolJSON[mcpJobDetail](t, f.mcpTool(t, f.token, "get_job", map[string]any{"id": ran.ID}))
	if getRes.Pipeline != "fast" || getRes.Preset != "fast" {
		t.Fatalf("get_job = pipeline:%q preset:%q", getRes.Pipeline, getRes.Preset)
	}

	// list_automations includes pipeline and preset.
	autoRes := decodeMCPToolJSON[struct {
		Automations []mcpAutomation `json:"automations"`
	}](t, f.mcpTool(t, f.token, "list_automations", nil))
	if len(autoRes.Automations) != 1 || autoRes.Automations[0].Pipeline != "fast" || autoRes.Automations[0].Preset != "fast" {
		t.Fatalf("list_automations = %+v", autoRes.Automations)
	}
}

func TestSettingsEndpointsIncludePipelineAlongsidePreset(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	f.server.config.Server.DefaultPipeline = "fast"
	f.server.config.GitHubIssues = config.GitHubIssues{
		AllowedUsers: []string{"alice"},
		Pipeline:     "issues-pipe",
		Token:        "ghp_test",
	}
	f.server.githubIssues = &sources.Poller{}
	f.server.config.Linear = config.Linear{
		AppUserID:    "app-1",
		AllowedUsers: []string{"u1"},
		Pipeline:     "linear-pipe",
		Teams:        map[string]string{"ENG": "owner/repo"},
	}
	f.server.linear = &sources.Poller{}

	status, body := f.get(t, "/api/v1/settings/github")
	gh := decodeAs[GitHubSettings](t, status, http.StatusOK, body)
	if gh.GitHubIssues.Pipeline != "issues-pipe" || gh.GitHubIssues.Preset != "issues-pipe" {
		t.Fatalf("github_issues settings = %+v", gh.GitHubIssues)
	}

	status, body = f.get(t, "/api/v1/settings/linear")
	lin := decodeAs[LinearSettings](t, status, http.StatusOK, body)
	if lin.Pipeline != "linear-pipe" || lin.Preset != "linear-pipe" {
		t.Fatalf("linear settings = %+v", lin)
	}
}
