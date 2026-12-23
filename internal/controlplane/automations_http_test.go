package controlplane

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

func TestAutomationRoutes(t *testing.T) {
	f := newFixture(t)
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/repo", "alice"); err != nil {
		t.Fatal(err)
	}
	cron, err := triggers.ParseCron("0 9 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	f.server.schedule.Automations = []factory.Automation{{Name: "nightly", Repo: "owner/repo", Pipeline: "default", Prompt: "Do the nightly work", Cron: cron}}
	listed := f.automations(t)
	if len(listed) != 1 || listed[0].NextDue == nil || listed[0].LastJob != nil {
		t.Fatalf("automations = %v", listed)
	}
	if got := listed[0]; got.Name != "nightly" || got.Spec.Repository != "owner/repo" || got.Spec.Pipeline != "default" || got.Spec.Schedule != "0 9 * * *" || got.Spec.Timezone != "UTC" || got.Spec.Prompt != "Do the nightly work" {
		t.Fatalf("automation = %v", got)
	}

	first, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !first.Created {
		t.Fatalf("run: created = %v, err = %v", first.GetCreated(), err)
	}
	if first.Job.Source != "schedule" || first.Job.CreatedBy != "runner-1" {
		t.Fatalf("job = %v", first.Job)
	}
	entries, err := f.store.Entries(t.Context(), first.Job.Id)
	if err != nil || len(entries) != 1 || entries[0].Body != "Do the nightly work" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	again, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || again.Created || again.Job.Id != first.Job.Id {
		t.Fatalf("second run = %v, err = %v", again, err)
	}
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "missing"}); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing automation: err = %v", err)
	}
	if _, _, err := f.store.Apply(t.Context(), first.Job.Id, noChange("Checked 3 PRs")); err != nil {
		t.Fatal(err)
	}
	listed = f.automations(t)
	if len(listed) != 1 || listed[0].LastJob == nil || listed[0].LastJob.Job.Id != first.Job.Id || listed[0].LastJob.Job.State != jidokav1.JobState_JOB_STATE_DONE || listed[0].LastJob.Outcome != "Checked 3 PRs" {
		t.Fatalf("automations = %v", listed)
	}

	prompt := "  Focus only on flaky tests  "
	edited, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly", Prompt: &prompt})
	if err != nil || !edited.Created {
		t.Fatalf("edited run: created = %v, err = %v", edited.GetCreated(), err)
	}
	if edited.Job.Id == first.Job.Id {
		t.Fatalf("expected a new job, got %s", edited.Job.Id)
	}
	entries, err = f.store.Entries(t.Context(), edited.Job.Id)
	if err != nil || len(entries) != 1 || entries[0].Body != "Focus only on flaky tests" {
		t.Fatalf("edited entries = %+v, err = %v", entries, err)
	}
	if listed := f.automations(t); listed[0].Spec.Prompt != "Do the nightly work" {
		t.Fatalf("saved prompt changed to %q", listed[0].Spec.Prompt)
	}

	if _, err := f.store.Cancel(t.Context(), edited.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}
	fallback, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !fallback.Created {
		t.Fatalf("no-override run: created = %v, err = %v", fallback.GetCreated(), err)
	}
	entries, err = f.store.Entries(t.Context(), fallback.Job.Id)
	if err != nil || len(entries) != 1 || entries[0].Body != "Do the nightly work" {
		t.Fatalf("fallback entries = %+v, err = %v", entries, err)
	}

	blank := "   "
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly", Prompt: &blank}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank prompt: err = %v", err)
	}
}

func TestAutomationCRUDAndRunOverrides(t *testing.T) {
	f := newFixture(t)
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/repo", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/other", "alice"); err != nil {
		t.Fatal(err)
	}
	cron, err := triggers.ParseCron("0 9 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	f.server.schedule.Automations = []factory.Automation{{Name: "from-file", Repo: "owner/repo", Pipeline: "default", Prompt: "File prompt", Cron: cron}}

	if _, err := f.createAutomation(t, "from-file", automationSpec("Clash")); codeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("file clash: err = %v", err)
	}
	badTimezone := automationSpec("Go")
	badTimezone.Timezone = "UTC"
	if _, err := f.createAutomation(t, "bad-tz", badTimezone); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("timezone without schedule: err = %v", err)
	}
	badHarness := automationSpec("Go")
	badHarness.Harness = "unknown"
	if _, err := f.createAutomation(t, "bad-harness", badHarness); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad harness: err = %v", err)
	}

	audit := automationSpec("Audit the repo.")
	audit.Harness, audit.Model = "codex", "gpt-5-codex"
	created, err := f.createAutomation(t, "codex-audit", audit)
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "codex-audit" || !created.Editable || created.Spec.Model != "gpt-5-codex" {
		t.Fatalf("created = %v", created)
	}
	if _, err := f.createAutomation(t, "codex-audit", audit); codeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("saved clash: err = %v", err)
	}

	listed := f.automations(t)
	if len(listed) != 2 {
		t.Fatalf("automations = %v", listed)
	}
	uiItem, fileItem := listed[0], listed[1]
	if uiItem.Name != "codex-audit" || !uiItem.Editable || uiItem.NextDue != nil || uiItem.Spec.Harness != "codex" || uiItem.Spec.Model != "gpt-5-codex" {
		t.Fatalf("uiItem = %v", uiItem)
	}
	if fileItem.Name != "from-file" || fileItem.Editable || fileItem.NextDue == nil {
		t.Fatalf("fileItem = %v", fileItem)
	}

	next := automationSpec("Updated audit prompt.")
	next.Repository, next.Harness, next.Model, next.Effort, next.Advisor, next.Schedule = "owner/other", "claude", "opus", "high", "fable", "0 8 * * 1-5"
	updated, err := f.updateAutomation(t, "codex-audit", next)
	if err != nil || updated.Spec.Timezone != "UTC" || updated.Spec.Repository != "owner/other" || updated.Spec.Effort != "high" || updated.Spec.Advisor != "fable" {
		t.Fatalf("update = %v, err = %v", updated, err)
	}
	if _, err := f.updateAutomation(t, "from-file", automationSpec("No")); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("edit file: err = %v", err)
	}
	if err := f.deleteAutomation(t, "from-file"); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete file: err = %v", err)
	}
	if _, err := f.updateAutomation(t, "missing", automationSpec("No")); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("update missing: err = %v", err)
	}

	repository, harness, model, prompt := "owner/repo", "codex", "gpt-5.3-codex", "One-off Codex run."
	started, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "codex-audit", Repository: &repository, Harness: &harness, Model: &model, Prompt: &prompt})
	if err != nil || !started.Created {
		t.Fatalf("run override: created = %v, err = %v", started.GetCreated(), err)
	}
	if got := started.Job; got.Repository != "owner/repo" || got.Harness != "codex" || got.Model != "gpt-5.3-codex" || got.Effort != "" || got.Advisor != "" {
		t.Fatalf("started = %v", got)
	}
	if _, err := f.store.Cancel(t.Context(), started.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}

	gpu := automationSpec("Run GPU benchmark.")
	gpu.RunsOn = []string{"GPU", "vpc"}
	if _, err := f.createAutomation(t, "gpu-nightly", gpu); err != nil {
		t.Fatalf("create automation: %v", err)
	}
	inherited, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "gpu-nightly"})
	if err != nil || !slices.Equal(inherited.Job.RunsOn, []string{"gpu", "vpc"}) {
		t.Fatalf("a run with the saved labels = %v, err = %v", inherited, err)
	}
	if _, err := f.store.Cancel(t.Context(), inherited.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}
	overridden, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "gpu-nightly", RunsOn: &jidokav1.HostLabels{Labels: []string{"MacOS"}}})
	if err != nil || !slices.Equal(overridden.Job.RunsOn, []string{"macos"}) {
		t.Fatalf("a run with other labels = %v, err = %v", overridden, err)
	}

	if removed, err := f.server.factoryStore.RemoveProject(t.Context(), "owner/other", func([]factory.Project) error { return nil }); err != nil || !removed {
		t.Fatalf("remove project = %v, %v", removed, err)
	}
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "codex-audit"}); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("run disconnected: err = %v", err)
	}

	if err := f.deleteAutomation(t, "codex-audit"); err != nil {
		t.Fatal(err)
	}
	if err := f.deleteAutomation(t, "codex-audit"); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("second delete: err = %v", err)
	}
}

func TestListPipelinesDescribesEachPipeline(t *testing.T) {
	f := newFixture(t)
	staging, empty := "staging", ""
	f.server.factory = &factory.Factory{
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
				Name:        "neon",
				Description: "Default pipeline on Antigravity (Gemini 4 Neon).",
				Extends:     "default",
				Timeout:     60 * time.Minute,
				Override:    harness.Override{Harness: "agy", Model: "gemini-4-neon-high"},
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "checkout.sh", TimeoutMillis: (5 * time.Minute).Milliseconds(), Harness: "agy", Model: "gemini-4-neon-high"},
					{Name: "implement", Run: "jidoka agent implement", Harness: "agy", Model: "gemini-4-neon-high"},
					{Name: "review", Run: "review.sh", Harness: "claude", Model: "opus"},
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
		Agents: map[string]harness.Agent{
			"implement": {Name: "implement", Harness: "claude"},
			"review":    {Name: "review", Harness: "claude", Model: "sonnet"},
			"audit":     {Name: "audit", Harness: "agy", Model: "gemini-4-neon-high"},
			"revise":    {Name: "revise", Harness: "codex"},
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
			Agents:  []*jidokav1.AgentRef{{Name: "audit", Harness: "agy", Model: "gemini-4-neon-high"}, {Name: "revise", Harness: "codex"}},
		}}},
		{Name: "default", Description: "Default pipeline.", Timeout: hour, Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Timeout: checkout, Agents: []*jidokav1.AgentRef{}},
			{Name: "implement", Run: "jidoka agent implement", Agents: []*jidokav1.AgentRef{{Name: "implement", Harness: "claude"}}},
			{Name: "review", Run: "review.sh", Scripts: script, Agents: []*jidokav1.AgentRef{{Name: "review", Harness: "claude", Model: "sonnet"}}},
		}},
		{Name: "deploy", Description: "Deploy service.", Inputs: []*jidokav1.PipelineInput{
			{Name: "environment", Description: "Target environment", DefaultValue: &staging},
			{Name: "notes", Description: "Optional notes", DefaultValue: &empty},
			{Name: "ref", Description: "Git ref to deploy"},
		}, Steps: []*jidokav1.StepDefinition{{Name: "deploy", Run: "true", Agents: []*jidokav1.AgentRef{}}}},
		{Name: "neon", Description: "Default pipeline on Antigravity (Gemini 4 Neon).", Extends: "default", Harness: "agy", Model: "gemini-4-neon-high", Timeout: hour, Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Timeout: checkout, Agents: []*jidokav1.AgentRef{}},
			{Name: "implement", Run: "jidoka agent implement", Agents: []*jidokav1.AgentRef{{Name: "implement", Harness: "agy", Model: "gemini-4-neon-high"}}},
			{Name: "review", Run: "review.sh", Scripts: script, Agents: []*jidokav1.AgentRef{{Name: "review", Harness: "claude", Model: "opus"}}},
		}},
	}
	listed := f.pipelines(t)
	if listed.DefaultPipeline != "default" {
		t.Fatalf("default pipeline = %q", listed.DefaultPipeline)
	}
	requireProtos(t, want, listed.Pipelines)
}
