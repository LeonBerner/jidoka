package controlplane_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func threePipelines() *factory.Factory {
	return &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Default pipeline.",
				OnMerge:     []factory.TriggerSpec{{Pipeline: "deploy", Sample: new(0.2)}},
				Steps: []runnerv1.Step{
					{Name: "work", Run: "true"},
					{Name: "trigger-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy"}},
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

func TestListPipelinesExposesTriggerPipelines(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: threePipelines()})

	listed := pipelinesOf(t, p)
	if listed.DefaultPipeline != "default" || len(listed.Pipelines) != 3 {
		t.Fatalf("pipelines = %v", listed)
	}
	def := listed.Pipelines[0]
	if def.Name != "default" || len(def.OnMerge) != 1 || def.OnMerge[0].Pipeline != "deploy" || def.OnMerge[0].GetSample() != 0.2 {
		t.Fatalf("default on_merge = %v", def.OnMerge)
	}
	if trigger := def.Steps[1].Trigger; trigger == nil || trigger.Pipeline != "deploy" {
		t.Fatalf("default trigger step = %v", trigger)
	}
}

func TestCreateJobPipelineIsRunAndListed(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: threePipelines()})

	request := planetest.NewJob("run-with-pipeline")
	request.Pipeline = "fast"
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Run on fast pipeline"}
	response, err := create(t, p, request)
	if err != nil {
		t.Fatal(err)
	}
	created := response.Job
	if created.Pipeline != "fast" {
		t.Fatalf("created job = %v, want pipeline fast", created)
	}

	other := planetest.NewJob("run-with-pipeline-2")
	other.Pipeline = "fast"
	if _, err := create(t, p, other); err != nil {
		t.Fatal(err)
	}

	list := listed(t, p, &jidokav1.ListJobsRequest{})
	if len(list.Jobs) != 2 {
		t.Fatalf("list jobs = %v", list)
	}
	for _, j := range list.Jobs {
		if j.Pipeline != "fast" {
			t.Fatalf("listed job = %v, want pipeline fast", j)
		}
	}
	if got := p.Job(t, created.Id).Job; got.Pipeline != "fast" {
		t.Fatalf("getJob = %v, want pipeline fast", got)
	}
	steps := p.Job(t, created.Id).Steps
	if len(steps) != 1 || steps[0].Name != "work" {
		t.Fatalf("steps = %v", steps)
	}
}

func TestCreateJobUnknownPipelineAndChildPipeline(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: threePipelines()})

	request := planetest.NewJob("unknown-pipeline")
	request.Pipeline = "nonexistent"
	if _, err := create(t, p, request); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), `pipeline "nonexistent" does not exist`) {
		t.Fatalf("unknown pipeline: err = %v", err)
	}

	parentRequest := planetest.NewJob("parent-child-pipeline")
	parentRequest.Pipeline = "default"
	parentRequest.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Parent job"}
	created, err := create(t, p, parentRequest)
	if err != nil {
		t.Fatal(err)
	}
	parent := created.Job
	runner := p.NewRunner(t, "runner-1")
	completion := planetest.Succeeded("Done.")
	completion.Triggers = []runnerv1.TriggerRequest{{Step: "trigger-deploy", Pipeline: "deploy"}}
	runner.Complete(t, runner.Next(t).RunID, completion)

	if children := p.WaitForChildren(t, parent.Id, 1); children[0].Pipeline != "deploy" {
		t.Fatalf("children = %v, want one child on pipeline deploy", children)
	}
}

func TestAutomationsTakeAPipelineOnCreateUpdateListAndRun(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: threePipelines()})

	fast := onDefault("Run fast checks.")
	fast.Pipeline = "fast"
	created, err := createAutomation(t, p, "nightly-fast", fast)
	if err != nil || created.Spec.Pipeline != "fast" {
		t.Fatalf("created automation = %v, err = %v, want pipeline fast", created, err)
	}

	updated, err := updateAutomation(t, p, "nightly-fast", onDefault("Run default checks."))
	if err != nil || updated.Spec.Pipeline != "default" {
		t.Fatalf("updated automation = %v, err = %v, want pipeline default", updated, err)
	}
	missing := onDefault("Run it.")
	missing.Pipeline = "nonexistent"
	if _, err := updateAutomation(t, p, "nightly-fast", missing); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), `pipeline "nonexistent" does not exist`) {
		t.Fatalf("update with unknown pipeline: err = %v", err)
	}

	if listed := automationsOf(t, p); len(listed) != 1 || listed[0].Spec.Pipeline != "default" {
		t.Fatalf("listed automations = %v", listed)
	}

	override := "fast"
	started, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly-fast", Pipeline: &override})
	if err != nil || !started.Created || started.Job.Pipeline != "fast" {
		t.Fatalf("run with pipeline override = %v, err = %v, want a job on fast", started, err)
	}
	unknown := "nonexistent"
	if _, err := runAutomation(t, p, &jidokav1.RunAutomationRequest{Name: "nightly-fast", Pipeline: &unknown}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("run with unknown pipeline: err = %v", err)
	}
}

func TestSettingsReportThePipelineGitHubIssuesAndLinearUse(t *testing.T) {
	work := []runnerv1.Step{{Name: "work", Run: "true"}}
	options := planetest.Options{Factory: planetest.Pipelines(
		factory.Pipeline{Name: "fast", Steps: work}, factory.Pipeline{Name: "issues-pipe", Steps: work}, factory.Pipeline{Name: "linear-pipe", Steps: work},
	), Config: startsWith("fast")}
	p := planetest.Start(t, options)
	options.Config = func(settings *config.Config) {
		settings.Server.DefaultPipeline = "fast"
		settings.GitHubIssues = &config.GitHubIssues{Pipeline: "issues-pipe", Token: "ghp_test"}
		settings.Linear = config.Linear{AppUserID: "app-1", AllowedUsers: []string{"u1"}, Pipeline: "linear-pipe", Teams: map[string]string{"ENG": "owner/repo"}, Token: "lin_test"}
	}
	p = p.Beside(t, options)
	if issues := githubSettings(t, p, false).Issues; issues.Pipeline != "issues-pipe" {
		t.Fatalf("github issues settings = %v", issues)
	}
	if linear := planetest.Must(t, p.Operator.Setup.GetLinearSettings, &jidokav1.GetLinearSettingsRequest{}); linear.Pipeline != "linear-pipe" {
		t.Fatalf("linear settings = %v", linear)
	}
}
