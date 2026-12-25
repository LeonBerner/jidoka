package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func onDefault(prompt string) *jidokav1.AutomationSpec {
	return &jidokav1.AutomationSpec{Repository: planetest.Repository, Pipeline: "default", Prompt: prompt}
}

func automationsOf(t *testing.T, p *planetest.Plane) []*jidokav1.Automation {
	t.Helper()
	return planetest.Must(t, p.Operator.Automations.ListAutomations, &jidokav1.ListAutomationsRequest{}).Automations
}

func createAutomation(t *testing.T, p *planetest.Plane, name string, spec *jidokav1.AutomationSpec) (*jidokav1.Automation, error) {
	t.Helper()
	created, err := planetest.Call(t, p.Operator.Automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: name, Spec: spec})
	return created.GetAutomation(), err
}

func updateAutomation(t *testing.T, p *planetest.Plane, name string, spec *jidokav1.AutomationSpec) (*jidokav1.Automation, error) {
	t.Helper()
	updated, err := planetest.Call(t, p.Operator.Automations.UpdateAutomation, &jidokav1.UpdateAutomationRequest{Name: name, Spec: spec})
	return updated.GetAutomation(), err
}

func deleteAutomation(t *testing.T, p *planetest.Plane, name string) error {
	t.Helper()
	_, err := planetest.Call(t, p.Operator.Automations.DeleteAutomation, &jidokav1.DeleteAutomationRequest{Name: name})
	return err
}

func runAutomation(t *testing.T, p *planetest.Plane, request *jidokav1.RunAutomationRequest) (*jidokav1.RunAutomationResponse, error) {
	t.Helper()
	return planetest.Call(t, p.Operator.Automations.RunAutomation, request)
}

func pipelinesOf(t *testing.T, p *planetest.Plane) *jidokav1.ListPipelinesResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Pipelines.ListPipelines, &jidokav1.ListPipelinesRequest{})
}

func onSchedule(automation factory.Automation) *factory.Factory {
	automation.Schedule, automation.Timezone = "0 9 * * *", "UTC"
	loaded := planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	loaded.Automations = []factory.Automation{automation}
	return loaded
}

func startWithNightly(t *testing.T) (*planetest.Plane, *planetest.Runner) {
	t.Helper()
	p := planetest.Start(t, planetest.Options{Factory: onSchedule(factory.Automation{Name: "nightly", Repo: planetest.Repository, Pipeline: "default", Prompt: "Do the nightly work"})})
	return p, p.NewRunner(t, "runner-1")
}

func requestOf(t *testing.T, p *planetest.Plane, id string) string {
	t.Helper()
	for _, entry := range p.Job(t, id).History {
		if entry.Kind == jidokav1.HistoryKind_HISTORY_KIND_REQUEST {
			return entry.Body
		}
	}
	return ""
}

func TestAutomationRoutes(t *testing.T) {
	p, runner := startWithNightly(t)
	listed := automationsOf(t, p)
	if len(listed) != 1 || listed[0].NextDue == nil || listed[0].LastJob != nil {
		t.Fatalf("automations = %v", listed)
	}
	if got := listed[0]; got.Name != "nightly" || got.Spec.Repository != "owner/repo" || got.Spec.Pipeline != "default" || got.Spec.Schedule != "0 9 * * *" || got.Spec.Timezone != "UTC" || got.Spec.Prompt != "Do the nightly work" {
		t.Fatalf("automation = %v", got)
	}

	first, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !first.Created {
		t.Fatalf("run: created = %v, err = %v", first.GetCreated(), err)
	}
	if first.Job.Source != "schedule" || first.Job.CreatedBy != planetest.OperatorName {
		t.Fatalf("job = %v", first.Job)
	}
	if request := requestOf(t, p, first.Job.Id); request != "Do the nightly work" {
		t.Fatalf("the job was asked %q", request)
	}
	again, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || again.Created || again.Job.Id != first.Job.Id {
		t.Fatalf("second run = %v, err = %v", again, err)
	}
	if _, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "missing"}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing automation: err = %v", err)
	}
	runner.Complete(t, runner.Next(t).RunID, planetest.Succeeded("Checked 3 PRs"))
	p.WaitForState(t, first.Job.Id, jidokav1.JobState_JOB_STATE_DONE)
	listed = automationsOf(t, p)
	if len(listed) != 1 || listed[0].LastJob == nil || listed[0].LastJob.Job.Id != first.Job.Id || listed[0].LastJob.Job.State != jidokav1.JobState_JOB_STATE_DONE || listed[0].LastJob.Outcome != "Checked 3 PRs" {
		t.Fatalf("automations = %v", listed)
	}

	prompt := "  Focus only on flaky tests  "
	edited, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly", Prompt: &prompt})
	if err != nil || !edited.Created {
		t.Fatalf("edited run: created = %v, err = %v", edited.GetCreated(), err)
	}
	if edited.Job.Id == first.Job.Id {
		t.Fatalf("expected a new job, got %s", edited.Job.Id)
	}
	if request := requestOf(t, p, edited.Job.Id); request != "Focus only on flaky tests" {
		t.Fatalf("the edited job was asked %q", request)
	}
	if listed := automationsOf(t, p); listed[0].Spec.Prompt != "Do the nightly work" {
		t.Fatalf("saved prompt changed to %q", listed[0].Spec.Prompt)
	}

	if _, err := cancel(t, p, edited.Job.Id); err != nil {
		t.Fatal(err)
	}
	fallback, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !fallback.Created {
		t.Fatalf("no-override run: created = %v, err = %v", fallback.GetCreated(), err)
	}
	if request := requestOf(t, p, fallback.Job.Id); request != "Do the nightly work" {
		t.Fatalf("the fallback job was asked %q", request)
	}

	blank := "   "
	if _, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly", Prompt: &blank}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank prompt: err = %v", err)
	}
}

func TestAutomationCRUDAndRunOverrides(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: onSchedule(factory.Automation{Name: "from-file", Repo: "owner/repo", Pipeline: "default", Prompt: "File prompt"})})
	addProject(t, p, "owner/other")

	if _, err := createAutomation(t, p, "from-file", onDefault("Clash")); planetest.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("file clash: err = %v", err)
	}
	badTimezone := onDefault("Go")
	badTimezone.Timezone = "UTC"
	if _, err := createAutomation(t, p, "bad-tz", badTimezone); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("timezone without schedule: err = %v", err)
	}
	badHarness := onDefault("Go")
	badHarness.Options = &jidokav1.AgentOptions{Harness: new("unknown")}
	if _, err := createAutomation(t, p, "bad-harness", badHarness); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad harness: err = %v", err)
	}

	audit := onDefault("Audit the repo.")
	audit.Options = &jidokav1.AgentOptions{Harness: new("codex"), Model: new("gpt-5-codex")}
	created, err := createAutomation(t, p, "codex-audit", audit)
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "codex-audit" || !created.Editable || created.Spec.Options.GetModel() != "gpt-5-codex" {
		t.Fatalf("created = %v", created)
	}
	if _, err := createAutomation(t, p, "codex-audit", audit); planetest.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("saved clash: err = %v", err)
	}

	listed := automationsOf(t, p)
	if len(listed) != 2 {
		t.Fatalf("automations = %v", listed)
	}
	uiItem, fileItem := listed[0], listed[1]
	if uiItem.Name != "codex-audit" || !uiItem.Editable || uiItem.NextDue != nil || uiItem.Spec.Options.GetHarness() != "codex" || uiItem.Spec.Options.GetModel() != "gpt-5-codex" {
		t.Fatalf("uiItem = %v", uiItem)
	}
	if fileItem.Name != "from-file" || fileItem.Editable || fileItem.NextDue == nil {
		t.Fatalf("fileItem = %v", fileItem)
	}

	next := onDefault("Updated audit prompt.")
	next.Options = &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus"), Effort: new("high"), Advisor: new("fable")}
	next.Repository, next.Schedule, next.Timezone = "owner/other", "0 8 * * 1-5", "UTC"
	updated, err := updateAutomation(t, p, "codex-audit", next)
	if err != nil || updated.Spec.Timezone != "UTC" || updated.Spec.Repository != "owner/other" || updated.Spec.Options.GetEffort() != "high" || updated.Spec.Options.GetAdvisor() != "fable" {
		t.Fatalf("update = %v, err = %v", updated, err)
	}
	if _, err := updateAutomation(t, p, "from-file", onDefault("No")); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("edit file: err = %v", err)
	}
	if err := deleteAutomation(t, p, "from-file"); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete file: err = %v", err)
	}
	if _, err := updateAutomation(t, p, "missing", onDefault("No")); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("update missing: err = %v", err)
	}

	repository, harness, model, prompt := "owner/repo", "codex", "gpt-5.3-codex", "One-off Codex run."
	started, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "codex-audit", Repository: &repository, Options: &jidokav1.AgentOptions{Harness: &harness, Model: &model}, Prompt: &prompt})
	if err != nil || !started.Created {
		t.Fatalf("run override: created = %v, err = %v", started.GetCreated(), err)
	}
	if got := started.Job; got.Repository != "owner/repo" || got.Options.GetHarness() != "codex" || got.Options.GetModel() != "gpt-5.3-codex" || got.Options.GetEffort() != "" || got.Options.GetAdvisor() != "" {
		t.Fatalf("started = %v", got)
	}
	if _, err := cancel(t, p, started.Job.Id); err != nil {
		t.Fatal(err)
	}

	gpu := onDefault("Run GPU benchmark.")
	gpu.RunsOn = []string{"GPU", "vpc"}
	if _, err := createAutomation(t, p, "gpu-nightly", gpu); err != nil {
		t.Fatalf("create automation: %v", err)
	}
	inherited, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "gpu-nightly"})
	if err != nil || !slices.Equal(inherited.Job.RunsOn, []string{"gpu", "vpc"}) {
		t.Fatalf("a run with the saved labels = %v, err = %v", inherited, err)
	}
	if _, err := cancel(t, p, inherited.Job.Id); err != nil {
		t.Fatal(err)
	}
	overridden, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "gpu-nightly", RunsOn: &jidokav1.HostLabels{Labels: []string{"MacOS"}}})
	if err != nil || !slices.Equal(overridden.Job.RunsOn, []string{"macos"}) {
		t.Fatalf("a run with other labels = %v, err = %v", overridden, err)
	}

	if _, err := remove(t, p, "owner/other"); err != nil {
		t.Fatal(err)
	}
	if _, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "codex-audit"}); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("run disconnected: err = %v", err)
	}

	if err := deleteAutomation(t, p, "codex-audit"); err != nil {
		t.Fatal(err)
	}
	if err := deleteAutomation(t, p, "codex-audit"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("second delete: err = %v", err)
	}
}

func TestListPipelinesDescribesEachPipeline(t *testing.T) {
	staging, empty := "staging", ""
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Default pipeline.",
				Timeout:     60 * time.Minute,
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "checkout.sh", TimeoutMillis: (5 * time.Minute).Milliseconds()},
					{Name: "implement", Run: "jidoka agent implement"},
					{Name: "review", Run: "review.sh"},
				},
			},
			"neon": {
				Name:         "neon",
				Description:  "Default pipeline on Antigravity (Gemini 4 Neon).",
				Extends:      "default",
				Timeout:      60 * time.Minute,
				AgentOptions: contract.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"},
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "checkout.sh", TimeoutMillis: (5 * time.Minute).Milliseconds(), AgentOptions: runnerv1.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}},
					{Name: "implement", Run: "jidoka agent implement", AgentOptions: runnerv1.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}},
					{Name: "review", Run: "review.sh", AgentOptions: runnerv1.AgentOptions{Harness: "claude", Model: "opus"}},
				},
			},
			"audit": {Name: "audit", Description: "Audit the work.", Steps: []runnerv1.Step{{Name: "work", Run: "audit.sh"}}},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy service.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Target environment", Default: &staging},
					"notes":       {Description: "Optional notes", Default: &empty},
					"ref":         {Description: "Git ref to deploy"},
				},
				Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
			},
		},
		Agents: map[string]contract.Agent{
			"implement": {Name: "implement", AgentOptions: contract.AgentOptions{Harness: "claude"}},
			"review":    {Name: "review", AgentOptions: contract.AgentOptions{Harness: "claude", Model: "sonnet"}},
			"audit":     {Name: "audit", AgentOptions: contract.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}},
			"revise":    {Name: "revise", AgentOptions: contract.AgentOptions{Harness: "codex"}},
		},
		Files: map[string]string{
			"scripts/review.sh": "#!/bin/sh\njidoka agent review\n",
			"scripts/audit.sh":  "#!/bin/sh\njidoka agent audit\njidoka   agent revise\njidoka agent ghost\n",
		},
	}
	script := []*jidokav1.StepScript{{Path: "scripts/review.sh", Content: "#!/bin/sh\njidoka agent review\n"}}
	hour, checkout := durationpb.New(time.Hour), durationpb.New(5*time.Minute)
	want := []*jidokav1.Pipeline{
		{Name: "audit", Description: "Audit the work.", Steps: []*jidokav1.StepDefinition{{
			Name:    "work",
			Run:     "audit.sh",
			Scripts: []*jidokav1.StepScript{{Path: "scripts/audit.sh", Content: "#!/bin/sh\njidoka agent audit\njidoka   agent revise\njidoka agent ghost\n"}},
			Agents:  []*jidokav1.AgentRef{{Name: "audit", Options: &jidokav1.AgentOptions{Harness: new("agy"), Model: new("gemini-4-neon-high")}}, {Name: "revise", Options: &jidokav1.AgentOptions{Harness: new("codex")}}},
		}}},
		{Name: "default", Description: "Default pipeline.", Timeout: hour, Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Timeout: checkout, Agents: []*jidokav1.AgentRef{}},
			{Name: "implement", Run: "jidoka agent implement", Agents: []*jidokav1.AgentRef{{Name: "implement", Options: &jidokav1.AgentOptions{Harness: new("claude")}}}},
			{Name: "review", Run: "review.sh", Scripts: script, Agents: []*jidokav1.AgentRef{{Name: "review", Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("sonnet")}}}},
		}},
		{Name: "deploy", Description: "Deploy service.", Inputs: []*jidokav1.PipelineInput{
			{Name: "environment", Description: "Target environment", DefaultValue: &staging},
			{Name: "notes", Description: "Optional notes", DefaultValue: &empty},
			{Name: "ref", Description: "Git ref to deploy"},
		}, Steps: []*jidokav1.StepDefinition{{Name: "deploy", Run: "true", Agents: []*jidokav1.AgentRef{}}}},
		{Name: "neon", Description: "Default pipeline on Antigravity (Gemini 4 Neon).", Extends: "default", Options: &jidokav1.AgentOptions{Harness: new("agy"), Model: new("gemini-4-neon-high")}, Timeout: hour, Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Timeout: checkout, Agents: []*jidokav1.AgentRef{}},
			{Name: "implement", Run: "jidoka agent implement", Agents: []*jidokav1.AgentRef{{Name: "implement", Options: &jidokav1.AgentOptions{Harness: new("agy"), Model: new("gemini-4-neon-high")}}}},
			{Name: "review", Run: "review.sh", Scripts: script, Agents: []*jidokav1.AgentRef{{Name: "review", Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus")}}}},
		}},
	}
	listed := pipelinesOf(t, planetest.Start(t, planetest.Options{Factory: loaded}))
	if listed.DefaultPipeline != "default" {
		t.Fatalf("default pipeline = %q", listed.DefaultPipeline)
	}
	sameMessages(t, want, listed.Pipelines)
}
