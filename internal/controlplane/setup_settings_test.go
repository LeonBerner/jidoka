package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func sameMessages[M proto.Message](t *testing.T, want, got []M) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("got %d messages, want %d:\n%v", len(got), len(want), got)
	}
	for i := range want {
		if !proto.Equal(want[i], got[i]) {
			t.Fatalf("message %d:\n got: %v\nwant: %v", i, prototext.Format(got[i]), prototext.Format(want[i]))
		}
	}
}

func githubSettings(t *testing.T, p *planetest.Plane, refresh bool) *jidokav1.GetGitHubSettingsResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Setup.GetGitHubSettings, &jidokav1.GetGitHubSettingsRequest{Refresh: refresh})
}

func TestGitHubSettingsWarnAboutUnprotectedBranchesAndAdminRights(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	settings := githubSettings(t, p, false)
	if settings.Handle != planetest.Handle || settings.App != nil || len(settings.Repositories) != 1 {
		t.Fatalf("settings = %v", settings)
	}
	if repo := settings.Repositories[0]; repo.Repository != "owner/repo" || repo.DefaultBranch != "main" || !repo.Protected || len(repo.Warnings) != 0 {
		t.Fatalf("repository = %v", repo)
	}

	p.GitHub.SetAccess(false, true)
	settings = githubSettings(t, p, true)
	warnings := settings.Repositories[0].Warnings
	if len(warnings) != 2 || !strings.Contains(warnings[0], "auto-merge is on") || !strings.Contains(warnings[1], "admin") {
		t.Fatalf("warnings = %q", warnings)
	}

	noAutoMerge := p.Beside(t, planetest.Options{Config: lists([]string{"owner/repo"}, nil)})
	settings = githubSettings(t, noAutoMerge, false)
	if strings.Contains(settings.Repositories[0].Warnings[0], "auto-merge") || !strings.Contains(settings.Repositories[0].Warnings[0], "no branch protection") {
		t.Fatalf("settings = %v", settings)
	}

	p.GitHub.Fail("gh: Bad credentials (HTTP 401)")
	settings = githubSettings(t, p, true)
	if !strings.Contains(settings.Repositories[0].Problem, "could not read") {
		t.Fatalf("repository = %v", settings.Repositories[0])
	}
}

func TestGitHubSettingsShowTheAppButNotItsKey(t *testing.T) {
	github := planetest.NewGitHubAPI(t)
	app := github.App(t)
	p := planetest.Start(t, planetest.Options{GitHubAPI: github, Config: withApp(app, "owner/repo")})
	github.RefuseApp("bad JWT")
	if settings := githubSettings(t, p, false); !strings.Contains(settings.App.Error, "bad JWT") {
		t.Fatalf("app = %v", settings.App)
	}
	github.RefuseApp("")
	settings := githubSettings(t, p, false)
	if settings.App == nil || settings.App.Id != app.ID || settings.App.Name != "jidokaagent[bot]" || settings.App.InstallUrl == "" || settings.App.Error != "" {
		t.Fatalf("app = %v", settings.App)
	}
	if repo := settings.Repositories[0]; !strings.Contains(repo.Problem, "not installed") || repo.DefaultBranch != "" {
		t.Fatalf("repository = %v", repo)
	}
	if body := protojson.Format(settings); strings.Contains(body, app.PrivateKeyFile) || strings.Contains(body, ".pem") {
		t.Fatalf("the key file leaked: %s", body)
	}
}

func TestGitHubSettingsChecksInstallationsInParallel(t *testing.T) {
	repos := []string{"owner/one", "owner/two", "owner/three"}
	p, github := startWithApp(t, repos, repos)
	met := github.Meet(len(repos))
	settings := githubSettings(t, p, false)
	if !met() {
		t.Fatal("Jidoka did not look at the installations at the same time")
	}
	if len(settings.Repositories) != 3 {
		t.Fatalf("repositories = %v", settings.Repositories)
	}
	for index, want := range repos {
		if got := settings.Repositories[index]; got.Repository != want || got.DefaultBranch != "main" || !got.Protected || got.Problem != "" {
			t.Fatalf("repo %d = %v, want %s", index, got, want)
		}
	}
}

func TestGitHubSettingsCachesLookupsUntilTTLAndInvalidatesOnProjectChanges(t *testing.T) {
	clock, github := planetest.NewClock(time.Now().UTC()), planetest.NewGitHubAPI(t)
	p := planetest.Start(t, planetest.Options{Clock: clock, GitHubAPI: github, Config: withApp(github.App(t, "owner/repo"))})
	addProject(t, p, "owner/repo")
	access := func(when string, refresh, protected, admin bool, looks int) {
		t.Helper()
		repositories := githubSettings(t, p, refresh).Repositories
		if len(repositories) != 1 || repositories[0].Protected != protected || repositories[0].Admin != admin || repositories[0].Problem != "" {
			t.Fatalf("%s: repositories = %v, want protected %v and admin %v", when, repositories, protected, admin)
		}
		if got := github.Looks("owner/repo"); got != looks {
			t.Fatalf("%s: %d looks at the installation, want %d", when, got, looks)
		}
	}

	access("at first", false, true, false, 1)
	first := len(p.GitHub.Calls())
	if first == 0 {
		t.Fatal("the first look at the repository did not call gh")
	}

	p.GitHub.SetAccess(false, true)
	clock.Advance(githubAnswerLasts / 2)
	access("within the time of an answer", false, true, false, 1)
	if calls := len(p.GitHub.Calls()); calls != first {
		t.Fatalf("gh calls grew from %d to %d within the time of an answer", first, calls)
	}
	access("after a refresh", true, false, true, 2)
	if calls := len(p.GitHub.Calls()); calls <= first {
		t.Fatalf("expected fresh gh calls on refresh: %d <= %d", calls, first)
	}

	p.GitHub.SetAccess(true, false)
	clock.Advance(githubAnswerLasts)
	access("after the time of an answer", false, true, false, 3)

	p.GitHub.Fail("gh: temporary 502")
	if settings := githubSettings(t, p, true); !strings.Contains(settings.Repositories[0].Problem, "could not read") {
		t.Fatalf("expected failure on refresh: %v", settings.Repositories[0])
	}
	p.GitHub.Recover()
	p.GitHub.SetAccess(false, false)
	access("at once after a failure", false, false, false, 4)

	if _, err := remove(t, p, "owner/repo"); err != nil {
		t.Fatalf("remove project: %v", err)
	}
	p.GitHub.SetAccess(true, false)
	addProject(t, p, "owner/repo")
	access("after remove and add", false, true, false, 5)
}

func TestGitHubSettingsIncludeGitHubIssuesStatusWithoutLeakingToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	off := githubSettings(t, p, false).Issues
	if off.Enabled || !strings.HasSuffix(off.Docs, "/docs/github-issues.md#set-it-up") {
		t.Fatalf("issues off = %v", off)
	}
	work := []runnerv1.Step{{Name: "work", Run: "true"}}
	with := func(issues config.GitHubIssues) *jidokav1.GetGitHubSettingsResponse {
		t.Helper()
		issues.AllowedApps = append(issues.AllowedApps, "77")
		settings := githubSettings(t, p.Beside(t, planetest.Options{
			Factory: planetest.Pipelines(factory.Pipeline{Name: "default", Steps: work}, factory.Pipeline{Name: "quick", Steps: work}),
			Config: func(settings *config.Config) {
				settings.GitHub.Repositories, settings.GitHubIssues = []string{"owner/repo", "owner/docs"}, &issues
			},
		}), false)
		if body := protojson.Format(settings); strings.Contains(body, issues.Token) {
			t.Fatalf("GitHub Issues token leaked: %s", body)
		}
		return settings
	}

	got := with(config.GitHubIssues{AllowedApps: []string{"78"}, Token: "ghp_super_secret_token"}).Issues
	if !got.Enabled || got.Label != "jidoka" || got.InProgressLabel != "" || !slices.Equal(got.AllowedApps, []string{"78", "77"}) || !slices.Equal(got.Repositories, []string{"owner/repo", "owner/docs"}) || got.Pipeline != "default" || got.PollInterval.AsDuration() != time.Minute || got.MaxJobsPerHour != 10 {
		t.Fatalf("issues on (defaults) = %v", got)
	}
	custom := with(config.GitHubIssues{
		Label:           "agent-work",
		InProgressLabel: "in-progress",
		Repositories:    []string{"owner/repo"},
		Pipeline:        "quick",
		PollSeconds:     30,
		MaxJobsPerHour:  5,
		Token:           "ghp_another_secret",
	}).Issues
	if !custom.Enabled || custom.Label != "agent-work" || custom.InProgressLabel != "in-progress" || !slices.Equal(custom.AllowedApps, []string{"77"}) || !slices.Equal(custom.Repositories, []string{"owner/repo"}) || custom.Pipeline != "quick" || custom.PollInterval.AsDuration() != 30*time.Second || custom.MaxJobsPerHour != 5 {
		t.Fatalf("issues on (custom) = %v", custom)
	}
}

func TestLinearSettingsSayHowToTurnItOnAndNeverShowTheToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	settingsOf := func(p *planetest.Plane) *jidokav1.GetLinearSettingsResponse {
		t.Helper()
		return planetest.Must(t, p.Operator.Setup.GetLinearSettings, &jidokav1.GetLinearSettingsRequest{})
	}
	off := settingsOf(p)
	if off.Enabled || !slices.Equal(off.CredentialEnv, []string{"LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"}) || !strings.HasSuffix(off.Docs, "/docs/linear.md#set-it-up") {
		t.Fatalf("settings = %v", off)
	}

	linear := config.Linear{
		AppUserID:      "app-user",
		AllowedUsers:   []string{"alice-id", "bob-id"},
		Projects:       map[string]string{"Web App": "owner/web", "Jidoka": "owner/repo"},
		Teams:          map[string]string{"WEB": "owner/web", "ENG": "owner/repo"},
		Poll:           90 * time.Second,
		MaxJobsPerHour: 20,
		Token:          "lin_api_secret_value",
	}
	with := func(linear config.Linear) *jidokav1.GetLinearSettingsResponse {
		t.Helper()
		return settingsOf(p.Beside(t, planetest.Options{Config: func(settings *config.Config) {
			settings.GitHub.Repositories, settings.Linear = []string{"owner/repo", "owner/web"}, linear
		}}))
	}
	on := with(linear)
	wantProjects := []*jidokav1.LinearProjectRoute{{Project: "Jidoka", Repository: "owner/repo"}, {Project: "Web App", Repository: "owner/web"}}
	wantTeams := []*jidokav1.LinearTeamRoute{{Team: "ENG", Repository: "owner/repo"}, {Team: "WEB", Repository: "owner/web"}}
	if !on.Enabled || on.AppUserId != "app-user" || !slices.Equal(on.AllowedUsers, []string{"alice-id", "bob-id"}) || on.PollInterval.AsDuration() != 90*time.Second || on.Pipeline != "default" || on.MaxJobsPerHour != 20 {
		t.Fatalf("settings = %v", on)
	}
	sameMessages(t, wantProjects, on.Projects)
	sameMessages(t, wantTeams, on.Teams)
	if on.Renews || !slices.Equal(on.CredentialEnv, []string{"LINEAR_API_TOKEN"}) {
		t.Fatalf("a fixed token: settings = %v", on)
	}
	if body := protojson.Format(on); strings.Contains(body, "lin_api_secret_value") {
		t.Fatalf("the Linear token leaked: %s", body)
	}

	linear.Teams = nil
	projectsOnly := with(linear)
	sameMessages(t, wantProjects, projectsOnly.Projects)
	if !projectsOnly.Enabled || len(projectsOnly.Teams) != 0 {
		t.Fatalf("project-only settings = %v", projectsOnly)
	}

	linear.Token, linear.ClientID, linear.ClientSecret = "", "client-id-value", "client-secret-value"
	renewing := with(linear)
	if !renewing.Renews || !slices.Equal(renewing.CredentialEnv, []string{"LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"}) {
		t.Fatalf("client credentials: settings = %v", renewing)
	}
	if body := protojson.Format(renewing); strings.Contains(body, "client-secret-value") || strings.Contains(body, "client-id-value") {
		t.Fatalf("the Linear credentials leaked: %s", body)
	}
}

func TestListAgentsReturnsFrontMatterPromptAndUses(t *testing.T) {
	loaded := planetest.Pipelines(
		factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement"}, {Name: "review", Run: "jidoka agent review"}}},
		factory.Pipeline{Name: "quick", AgentOptions: contract.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}, Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement", AgentOptions: runnerv1.AgentOptions{Harness: "agy", Model: "gemini-4-neon-high"}}}},
	)
	loaded.Agents = map[string]contract.Agent{
		"implement": {Name: "implement", AgentOptions: contract.AgentOptions{Harness: "claude", Model: "opus"}, Prompt: "Implement the request."},
		"review":    {Name: "review", AgentOptions: contract.AgentOptions{Harness: "codex"}, Program: "/opt/codex", Prompt: "Review the diff."},
		"unused":    {Name: "unused", AgentOptions: contract.AgentOptions{Harness: "pi"}, Prompt: "Unused instructions."},
	}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	want := []*jidokav1.Agent{
		{
			Name: "implement", Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus")}, Prompt: "Implement the request.",
			Uses: []*jidokav1.AgentUse{
				{Pipeline: "default", Step: "implement", Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus")}},
				{Pipeline: "quick", Step: "implement", Options: &jidokav1.AgentOptions{Harness: new("agy"), Model: new("gemini-4-neon-high")}},
			},
		},
		{
			Name: "review", Options: &jidokav1.AgentOptions{Harness: new("codex")}, Command: "/opt/codex", Prompt: "Review the diff.",
			Uses: []*jidokav1.AgentUse{{Pipeline: "default", Step: "review", Options: &jidokav1.AgentOptions{Harness: new("codex")}}},
		},
		{Name: "unused", Options: &jidokav1.AgentOptions{Harness: new("pi")}, Prompt: "Unused instructions."},
	}
	sameMessages(t, want, planetest.Must(t, p.Operator.Agents.ListAgents, &jidokav1.ListAgentsRequest{}).Agents)
}
