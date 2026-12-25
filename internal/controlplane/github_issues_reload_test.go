package controlplane_test

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
)

func pollsOf(p *planetest.Plane, repository string) int {
	return len(slices.DeleteFunc(p.GitHub.Calls(), func(call string) bool { return !strings.Contains(call, "repos/"+repository+"/issues?") }))
}

func pollsAgain(t *testing.T, p *planetest.Plane, repository string, after int) {
	t.Helper()
	for deadline := time.Now().Add(soon); pollsOf(p, repository) <= after; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no new poll of %s after %d", repository, after)
		}
	}
}

func (r *reloadable) keepsItsPoller(t *testing.T, reload func()) {
	t.Helper()
	before, polled := githubSettings(t, r.Plane, false).Issues, -1
	for count := polls(r.Plane); count != polled; count = polls(r.Plane) {
		polled = count
		time.Sleep(100 * time.Millisecond)
	}
	reload()
	time.Sleep(100 * time.Millisecond)
	if after := githubSettings(t, r.Plane, false).Issues; !proto.Equal(after, before) || polls(r.Plane) != polled {
		t.Fatalf("issues = %v after %d more polls, want %v and the poller that ran", after, polls(r.Plane)-polled, before)
	}
}

func TestReloadGitHubIssuesEnableUpdateDisableAndRejectInvalid(t *testing.T) {
	t.Setenv(forge.GitHubTokenEnv, "ghp_reload_token")
	r := startReloadable(t, planetest.Options{})
	const both = "github:\n  handle: jidoka-bot\n  repositories:\n    - owner/alpha\n    - owner/beta\n"
	r.configure(t, both, "github_issues:\n  poll_seconds: 30\n  max_jobs_per_hour: 8\n")
	r.changes(t, "github_issues: enabled")
	if issues := githubSettings(t, r.Plane, false).Issues; !issues.Enabled || issues.PollInterval.AsDuration() != 30*time.Second || issues.MaxJobsPerHour != 8 || !slices.Equal(issues.Repositories, []string{"owner/alpha", "owner/beta"}) {
		t.Fatalf("issues = %v", issues)
	}
	pollsAgain(t, r.Plane, "owner/alpha", 0)
	pollsAgain(t, r.Plane, "owner/beta", 0)

	alpha, beta := pollsOf(r.Plane, "owner/alpha"), pollsOf(r.Plane, "owner/beta")
	r.configure(t, both, "github_issues:\n  label: bot-work\n  allowed_apps: [583231]\n  repositories: [owner/beta]\n  poll_seconds: 45\n  max_jobs_per_hour: 12\n")
	r.changes(t, "github_issues: updated (label, allowed_apps, repositories, poll_seconds, max_jobs_per_hour)")
	if issues := githubSettings(t, r.Plane, false).Issues; !issues.Enabled || issues.Label != "bot-work" || issues.PollInterval.AsDuration() != 45*time.Second || issues.MaxJobsPerHour != 12 || !slices.Equal(issues.Repositories, []string{"owner/beta"}) {
		t.Fatalf("updated issues = %v", issues)
	}
	pollsAgain(t, r.Plane, "owner/beta", beta)
	if again := pollsOf(r.Plane, "owner/alpha"); again != alpha {
		t.Fatalf("owner/alpha was polled %d more times after it left the list", again-alpha)
	}

	r.keepsItsPoller(t, func() {
		r.files.write(t, "pipelines/extra.yaml", "description: One more.\nsteps:\n  - name: work\n    run: true\n")
		r.changes(t, "pipeline added: extra")
	})
	r.keepsItsPoller(t, func() {
		r.configure(t, "github_issues:\n  pipeline: missing-pipeline\n")
		r.refuses(t, "missing-pipeline")
	})
	r.configure(t)
	r.changes(t, "github_issues: disabled")
	if issues := githubSettings(t, r.Plane, false).Issues; issues.Enabled {
		t.Fatalf("issues after disable = %v", issues)
	}
}

func requiredInputPipelines() map[string]map[string]*string {
	return map[string]map[string]*string{
		"default":  {"notes": new("")},
		"optional": {"notes": new(""), "region": new("us-east-1")},
		"deploy":   {"environment": nil},
		"multi":    {"target": nil, "environment": nil, "notes": new("")},
	}
}

var requiredInputCases = []struct {
	name                      string
	pipeline, defaultPipeline string
	refused                   string
}{
	{"a pipeline whose inputs all have defaults, one of them empty", "optional", "default", ""},
	{"the default pipeline, whose input has a default", "", "default", ""},
	{"a pipeline that needs an input", "deploy", "default", `"deploy" declares required inputs (environment)`},
	{"a pipeline that needs two inputs, named in order", "multi", "default", `"multi" declares required inputs (environment, target)`},
	{"a default pipeline that needs an input", "", "deploy", `"deploy" declares required inputs (environment)`},
}

func TestGitHubIssuesRejectsPipelineWithRequiredInputs(t *testing.T) {
	var pipelines []factory.Pipeline
	for name, inputs := range requiredInputPipelines() {
		declared := map[string]factory.Input{}
		for input, value := range inputs {
			declared[input] = factory.Input{Default: value}
		}
		pipelines = append(pipelines, factory.Pipeline{Name: name, Inputs: declared, Steps: []runnerv1.Step{{Name: "work", Run: "true"}}})
	}
	loaded := planetest.Pipelines(pipelines...)
	p, stores := planetest.Start(t, planetest.Options{}), planetest.OpenStores(t)
	for _, test := range requiredInputCases {
		settings := func(settings *config.Config) {
			watching(config.GitHubIssues{Token: "ghp_test", Pipeline: test.pipeline})(settings)
			startsWith(test.defaultPipeline)(settings)
		}
		if test.refused != "" {
			refusesToStart(t, stores, loaded, test.refused, settings)
			if test.pipeline != "" {
				refusesToStart(t, stores, loaded, "github_issues.pipeline", settings)
			}
			continue
		}
		if issues := githubSettings(t, p.Beside(t, planetest.Options{Factory: loaded, Config: settings}), false).Issues; !issues.Enabled || issues.Pipeline != cmp.Or(test.pipeline, test.defaultPipeline) {
			t.Errorf("%s: issues = %v", test.name, issues)
		}
	}
}

func TestReloadGitHubIssuesRejectsPipelineWithRequiredInputs(t *testing.T) {
	t.Setenv(forge.GitHubTokenEnv, "ghp_reload_token")
	r := startReloadable(t, planetest.Options{})
	writePipeline := func(name string, inputs map[string]*string) {
		t.Helper()
		pipeline := "description: " + name + ".\ninputs:\n"
		for input, value := range inputs {
			pipeline += "  " + input + ":\n    description: " + input + "\n"
			if value != nil {
				pipeline += "    default: \"" + *value + "\"\n"
			}
		}
		r.files.write(t, "pipelines/"+name+".yaml", pipeline+"steps:\n  - name: work\n    run: echo "+name+"\n")
	}
	for name, inputs := range requiredInputPipelines() {
		writePipeline(name, inputs)
	}

	for _, test := range requiredInputCases {
		before := polls(r.Plane)
		configure := func() {
			r.configure(t, "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: "+test.defaultPipeline+"\n  run_timeout: 30m\n", "github_issues:\n  pipeline: \""+test.pipeline+"\"\n")
		}
		if test.refused == "" {
			configure()
			r.reload(t)
			if issues := githubSettings(t, r.Plane, false).Issues; !issues.Enabled || issues.Pipeline != cmp.Or(test.pipeline, test.defaultPipeline) {
				t.Fatalf("%s: issues = %v", test.name, issues)
			}
			pollsAgain(t, r.Plane, "owner/alpha", before)
			continue
		}
		r.keepsItsPoller(t, func() {
			configure()
			r.refuses(t, test.refused)
			if test.pipeline != "" {
				r.refuses(t, "github_issues.pipeline")
			}
		})
	}

	r.keepsItsPoller(t, func() {
		r.configure(t, "github_issues: {}\n")
		writePipeline("default", map[string]*string{"env": nil})
		r.refuses(t, `"default" declares required inputs (env)`)
	})
	if pipeline := r.pipeline(t, "default"); len(pipeline.Inputs) != 1 || pipeline.Inputs[0].Name != "notes" {
		t.Fatalf("a refused reload changed the factory: %v", pipeline)
	}
}

func labelFor(github *fakegh.GitHub, number int, labels ...string) {
	at := time.Now().UTC()
	var on, events []map[string]any
	for _, label := range labels {
		on = append(on, map[string]any{"name": label})
		events = append(events, map[string]any{"event": "labeled", "actor": map[string]any{"id": 1, "login": "boss"}, "label": map[string]any{"name": label}, "created_at": at})
	}
	github.SetPage(fmt.Sprintf("timeline-%d", number), 1, events...)
	github.SetPage("issues", 1, map[string]any{
		"number": number, "state": "open", "title": "Build feature", "body": "Details", "user": map[string]any{"id": 1, "login": "boss"},
		"html_url": fmt.Sprintf("https://github.com/owner/alpha/issues/%d", number), "labels": on, "updated_at": at,
	})
}

func TestReloadFactoryPipelinesUpdatesTrackerLabelRoutingLive(t *testing.T) {
	t.Setenv(forge.GitHubTokenEnv, "ghp_reload_token")
	r := startReloadable(t, planetest.Options{Intervals: controlplane.Intervals{Sources: 20 * time.Millisecond}}, "github_issues: {}\n")
	r.NewTeam(t)
	refused := func(number int, why string) {
		t.Helper()
		var posted []fakegh.Post
		for deadline := time.Now().Add(soon); ; time.Sleep(5 * time.Millisecond) {
			posted = slices.DeleteFunc(r.GitHub.Posted(), func(post fakegh.Post) bool { return post.Number != number })
			if len(posted) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no comment on issue %d", number)
			}
		}
		if len(posted) != 1 || !strings.Contains(posted[0].Body, why) {
			t.Fatalf("comments on issue %d = %+v, want one that says %q", number, posted, why)
		}
	}
	jobs := func(count int) []*jidokav1.Job {
		t.Helper()
		found := listed(t, r.Plane, &jidokav1.ListJobsRequest{}).Jobs
		for deadline := time.Now().Add(soon); len(found) < count && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			found = listed(t, r.Plane, &jidokav1.ListJobsRequest{}).Jobs
		}
		if len(found) != count {
			t.Fatalf("jobs = %v, want %d", found, count)
		}
		return found
	}

	pollsAgain(t, r.Plane, "owner/alpha", 0)
	labelFor(r.GitHub, 1, "jidoka", "pipeline:spec-and-build")
	refused(1, `pipeline "spec-and-build" does not exist`)
	jobs(0)

	r.files.write(t, "pipelines/spec-and-build.yaml", "description: Spec and build pipeline.\nsteps:\n  - name: work\n    run: echo spec-and-build\n")
	r.changes(t, "pipeline added: spec-and-build")
	labelFor(r.GitHub, 2, "jidoka", "pipeline:spec-and-build")
	if started := jobs(1)[0]; started.Pipeline != "spec-and-build" || started.SourceUrl != "https://github.com/owner/alpha/issues/2" {
		t.Fatalf("job = %v, want one of spec-and-build", started)
	}

	r.files.write(t, "pipelines/spec-and-build.yaml", "description: Spec and build requiring input.\ninputs:\n  environment:\n    description: Target environment\nsteps:\n  - name: work\n    run: echo spec-and-build\n")
	r.changes(t, "pipeline updated: spec-and-build")
	labelFor(r.GitHub, 3, "jidoka", "pipeline:spec-and-build")
	refused(3, "required inputs (environment)")
	jobs(1)
}
