package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/forge"
)

func watching(issues config.GitHubIssues) func(*config.Config) {
	return func(settings *config.Config) {
		settings.GitHub.Repositories, settings.GitHubIssues = []string{"owner/alpha", "owner/beta"}, &issues
	}
}

func labelIssue(github *fakegh.GitHub, number, by int) {
	at := time.Now().UTC()
	github.SetPage("issues", 1, map[string]any{
		"number": number, "state": "open", "title": "Fix the toasts", "body": "Details", "user": map[string]any{"id": by, "login": "boss"},
		"html_url": "https://github.com/owner/beta/issues/5", "labels": []map[string]any{{"name": "tsune"}}, "updated_at": at,
	})
	github.SetPage("timeline-5", 1, map[string]any{"event": "labeled", "actor": map[string]any{"id": by, "login": "boss"}, "label": map[string]any{"name": "tsune"}, "created_at": at})
}

func polls(p *planetest.Plane) int {
	return len(slices.DeleteFunc(p.GitHub.Calls(), func(call string) bool { return !strings.Contains(call, "/issues?") }))
}

func TestGitHubIssuesPollerWiringAndValidation(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	settings := githubSettings(t, p.Beside(t, planetest.Options{Config: watching(config.GitHubIssues{Token: "ghp_test"})}), false).Issues
	if !settings.Enabled || !slices.Equal(settings.Repositories, []string{"owner/alpha", "owner/beta"}) || settings.Pipeline != "default" || settings.PollInterval.AsDuration() != time.Minute || settings.MaxJobsPerHour != 10 {
		t.Fatalf("settings = %v", settings)
	}

	stores, loaded := planetest.OpenStores(t), planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	refusesToStart(t, stores, loaded, "must also be listed in github.repositories", watching(config.GitHubIssues{Token: "ghp_test", Repositories: []string{"owner/unknown"}}))
	refusesToStart(t, stores, loaded, "not in the factory", watching(config.GitHubIssues{Token: "ghp_test", Pipeline: "nonexistent"}))
	t.Setenv(forge.GitHubTokenEnv, "")
	t.Setenv("GITHUB_TOKEN", "")
	refusesToStart(t, stores, loaded, forge.GitHubTokenEnv, watching(config.GitHubIssues{}))
	t.Setenv(forge.GitHubTokenEnv, " ")
	t.Setenv("GITHUB_TOKEN", "ghp_test")
	refusesToStart(t, stores, loaded, forge.GitHubTokenEnv, watching(config.GitHubIssues{}))
	t.Setenv(forge.GitHubTokenEnv, "")
	t.Setenv("GITHUB_TOKEN", "")

	github := planetest.NewGitHubAPI(t)
	app := github.App(t)
	withTheApp := p.Beside(t, planetest.Options{GitHubAPI: github, Config: func(settings *config.Config) {
		watching(config.GitHubIssues{})(settings)
		settings.GitHub.App = app
	}})
	if issues := githubSettings(t, withTheApp, false).Issues; !issues.Enabled {
		t.Fatalf("with a GitHub App and no token: issues = %v", issues)
	}
}

func TestTheLeaderStartsJobsFromGitHubIssues(t *testing.T) {
	p := planetest.Start(t, planetest.Options{
		Config:    watching(config.GitHubIssues{Token: "ghp_test", Repositories: []string{"Owner/Beta"}}),
		Intervals: controlplane.Intervals{Sources: 20 * time.Millisecond},
	})
	p.NewTeam(t)
	for deadline := time.Now().Add(soon); polls(p) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no poll")
		}
	}
	labelIssue(p.GitHub, 5, 1)
	var jobs []*tsunev1.Job
	for deadline := time.Now().Add(soon); len(jobs) == 0 || polls(p) < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("jobs = %v after %d polls, want one job and more polls", jobs, polls(p))
		}
		jobs = listed(t, p, &tsunev1.ListJobsRequest{}).Jobs
	}
	if job := jobs[0]; len(jobs) != 1 || job.Repository != "owner/beta" || job.Pipeline != "default" || job.Source != "github" || job.SourceUrl != "https://github.com/owner/beta/issues/5" {
		t.Fatalf("jobs = %v", jobs)
	}
}
