package controlplane

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/sources"
)

func TestGitHubSettingsWarnAboutUnprotectedBranchesAndAdminRights(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	settings := f.githubSettings(t, false)
	if settings.Handle != "jidoka-bot" || settings.App != nil || !settings.AutoMerge || len(settings.Repositories) != 1 {
		t.Fatalf("settings = %v", settings)
	}
	if repo := settings.Repositories[0]; repo.Repository != "owner/repo" || repo.DefaultBranch != "main" || !repo.Protected || len(repo.Warnings) != 0 {
		t.Fatalf("repository = %v", repo)
	}

	f.github.SetAccess(false, true)
	settings = f.githubSettings(t, true)
	warnings := settings.Repositories[0].Warnings
	if len(warnings) != 2 || !strings.Contains(warnings[0], "auto-merge is on") || !strings.Contains(warnings[1], "admin") {
		t.Fatalf("warnings = %q", warnings)
	}

	off := false
	f.server.config.GitHub.AutoMerge = &off
	settings = f.githubSettings(t, false)
	if settings.AutoMerge || strings.Contains(settings.Repositories[0].Warnings[0], "auto-merge") || !strings.Contains(settings.Repositories[0].Warnings[0], "no branch protection") {
		t.Fatalf("settings = %v", settings)
	}

	f.github.Fail("gh: Bad credentials (HTTP 401)")
	settings = f.githubSettings(t, true)
	if !strings.Contains(settings.Repositories[0].Problem, "could not read") {
		t.Fatalf("repository = %v", settings.Repositories[0])
	}
}

func TestGitHubSettingsShowTheAppButNotItsKey(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	f.server.config.GitHub.App = &config.GitHubApp{ID: 42, PrivateKeyFile: "/secret/app-key.pem"}
	f.server.app = fakeApp{}
	settings := f.githubSettings(t, false)
	if settings.App == nil || settings.App.Id != 42 || settings.App.Name != "jidokaagent[bot]" || settings.App.InstallUrl == "" {
		t.Fatalf("app = %v", settings.App)
	}
	// The app is not installed on owner/repo, so GitHub is not asked about it.
	if repo := settings.Repositories[0]; !strings.Contains(repo.Problem, "not installed") || repo.DefaultBranch != "" {
		t.Fatalf("repository = %v", repo)
	}
	if body := protojson.Format(settings); strings.Contains(body, "app-key") || strings.Contains(body, "secret") {
		t.Fatalf("the key file leaked: %s", body)
	}
	f.server.app = fakeApp{broken: true}
	if settings := f.githubSettings(t, true); !strings.Contains(settings.App.Error, "bad JWT") {
		t.Fatalf("app = %v", settings.App)
	}
}

func TestGitHubSettingsChecksInstallationsInParallel(t *testing.T) {
	f := newFixture(t)
	repos := []string{"owner/one", "owner/two", "owner/three"}
	f.server.intake.Repositories = repos
	app := newCountingApp(repos...)
	hook, allConcurrent := parallelBarrier(len(repos), 2*time.Second)
	app.onInstalled = hook
	f.server.app = app

	settings := f.githubSettings(t, false)
	if !allConcurrent() {
		t.Fatal("app.Installed was not called concurrently across projects")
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
	f := newFixture(t)
	clock := newTestClock()
	f.server.now = clock.Now
	app := newCountingApp("owner/repo")
	f.server.app = app

	if _, err := f.addProject(t, "owner/repo"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	// First visit populates identity, installed, and repository access caches.
	settings := f.githubSettings(t, false)
	if len(settings.Repositories) != 1 || !settings.Repositories[0].Protected || settings.Repositories[0].Admin {
		t.Fatalf("settings = %v", settings)
	}
	ghCallsAfterFirst := len(f.github.Calls())
	if ghCallsAfterFirst == 0 {
		t.Fatal("expected initial RepositoryAccess gh calls")
	}
	idCalls, repoCalls := app.counts()
	if idCalls != 1 || repoCalls["owner/repo"] != 1 {
		t.Fatalf("after first settings call: id=%d repos=%v", idCalls, repoCalls)
	}

	// Within TTL: repeated visits reuse cached identity, installed, and branch protection.
	f.github.SetAccess(false, true)
	clock.Advance(githubCacheTTL / 2)
	settings = f.githubSettings(t, false)
	if !settings.Repositories[0].Protected || settings.Repositories[0].Admin {
		t.Fatalf("expected cached access within TTL, got %v", settings.Repositories[0])
	}
	if len(f.github.Calls()) != ghCallsAfterFirst {
		t.Fatalf("gh calls grew from %d to %d within TTL", ghCallsAfterFirst, len(f.github.Calls()))
	}
	idCalls, repoCalls = app.counts()
	if idCalls != 1 || repoCalls["owner/repo"] != 1 {
		t.Fatalf("within TTL: id=%d repos=%v", idCalls, repoCalls)
	}

	// refresh bypasses the cache and updates cached values.
	settings = f.githubSettings(t, true)
	if settings.Repositories[0].Protected || !settings.Repositories[0].Admin {
		t.Fatalf("expected refreshed access, got %v", settings.Repositories[0])
	}
	ghCallsAfterRefresh := len(f.github.Calls())
	if ghCallsAfterRefresh <= ghCallsAfterFirst {
		t.Fatalf("expected fresh gh calls on refresh: %d <= %d", ghCallsAfterRefresh, ghCallsAfterFirst)
	}
	idCalls, repoCalls = app.counts()
	if idCalls != 2 || repoCalls["owner/repo"] != 2 {
		t.Fatalf("after refresh: id=%d repos=%v", idCalls, repoCalls)
	}

	// Advancing past TTL expires the cache and fetches fresh branch protection.
	f.github.SetAccess(true, false)
	clock.Advance(githubCacheTTL)
	settings = f.githubSettings(t, false)
	if !settings.Repositories[0].Protected || settings.Repositories[0].Admin {
		t.Fatalf("expected fresh access after TTL expiry, got %v", settings.Repositories[0])
	}
	idCalls, repoCalls = app.counts()
	if idCalls != 3 || repoCalls["owner/repo"] != 3 {
		t.Fatalf("after TTL expiry: id=%d repos=%v", idCalls, repoCalls)
	}

	// Transient RepositoryAccess errors are not cached and evict stale entries.
	f.github.Fail("gh: temporary 502")
	settings = f.githubSettings(t, true)
	if !strings.Contains(settings.Repositories[0].Problem, "could not read") {
		t.Fatalf("expected failure on refresh: %v", settings.Repositories[0])
	}
	f.github.Recover()
	f.github.SetAccess(false, false)
	settings = f.githubSettings(t, false)
	if settings.Repositories[0].Problem != "" || settings.Repositories[0].Protected {
		t.Fatalf("expected immediate recovery without waiting for TTL: %v", settings.Repositories[0])
	}

	// Removing and re-adding the project invalidates its cached entries immediately.
	if _, err := f.removeProject(t, "owner/repo"); err != nil {
		t.Fatalf("remove project: %v", err)
	}
	if ok, _ := f.server.githubCache.getInstalled("owner/repo", clock.Now()); ok {
		t.Fatal("expected removeProject to invalidate installed cache immediately")
	}
	if _, ok, _ := f.server.githubCache.getAccess("owner/repo", clock.Now()); ok {
		t.Fatal("expected removeProject to invalidate access cache immediately")
	}
	f.github.SetAccess(true, false)
	if _, err := f.addProject(t, "owner/repo"); err != nil {
		t.Fatalf("re-add project: %v", err)
	}
	settings = f.githubSettings(t, false)
	if len(settings.Repositories) != 1 || !settings.Repositories[0].Protected {
		t.Fatalf("expected fresh access after remove+add invalidation, got %v", settings.Repositories)
	}
}

func TestGitHubSettingsIncludeGitHubIssuesStatusWithoutLeakingToken(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	off := f.githubSettings(t, false).Issues
	if off.Enabled || !strings.HasSuffix(off.Docs, "github-issues.md#set-it-up") {
		t.Fatalf("issues off = %v", off)
	}

	// Enabled with inherited github.repositories and default label/pipeline/poll/limit.
	f.server.config.GitHub.Repositories = []string{"owner/repo", "owner/docs"}
	f.server.config.GitHubIssues = config.GitHubIssues{
		AllowedUsers: []string{"alice", "bob"},
		Token:        "ghp_super_secret_token",
	}
	f.server.githubIssues = &sources.Poller{}
	settings := f.githubSettings(t, false)
	got := settings.Issues
	if !got.Enabled || got.Label != "jidoka" || got.InProgressLabel != "" || !slices.Equal(got.AllowedUsers, []string{"alice", "bob"}) || !slices.Equal(got.Repositories, []string{"owner/repo", "owner/docs"}) || got.Pipeline != "default" || got.PollInterval.AsDuration() != time.Minute || got.MaxJobsPerHour != 10 {
		t.Fatalf("issues on (defaults) = %v", got)
	}
	if body := protojson.Format(settings); strings.Contains(body, "ghp_super_secret_token") {
		t.Fatalf("GitHub Issues token leaked: %s", body)
	}

	// Enabled with explicit repository subset and custom settings.
	f.server.config.GitHubIssues = config.GitHubIssues{
		Label:           "agent-work",
		InProgressLabel: "in-progress",
		AllowedUsers:    []string{"alice"},
		Repositories:    []string{"owner/repo"},
		Pipeline:        "quick",
		PollSeconds:     30,
		MaxJobsPerHour:  5,
		Token:           "ghp_another_secret",
	}
	settings = f.githubSettings(t, false)
	custom := settings.Issues
	if !custom.Enabled || custom.Label != "agent-work" || custom.InProgressLabel != "in-progress" || !slices.Equal(custom.AllowedUsers, []string{"alice"}) || !slices.Equal(custom.Repositories, []string{"owner/repo"}) || custom.Pipeline != "quick" || custom.PollInterval.AsDuration() != 30*time.Second || custom.MaxJobsPerHour != 5 {
		t.Fatalf("issues on (custom) = %v", custom)
	}
	if body := protojson.Format(settings); strings.Contains(body, "ghp_another_secret") {
		t.Fatalf("GitHub Issues token leaked: %s", body)
	}
}

func TestLinearSettingsSayHowToTurnItOnAndNeverShowTheToken(t *testing.T) {
	f := newFixture(t)
	off := f.linearSettings(t)
	if off.Enabled || !slices.Equal(off.CredentialEnv, []string{"LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"}) || !strings.HasSuffix(off.Docs, "linear.md#set-it-up") {
		t.Fatalf("settings = %v", off)
	}

	f.server.config.Linear = config.Linear{
		AppUserID:      "app-user",
		AllowedUsers:   []string{"alice-id", "bob-id"},
		Projects:       map[string]string{"Web App": "owner/web", "Jidoka": "owner/repo"},
		Teams:          map[string]string{"WEB": "owner/web", "ENG": "owner/repo"},
		Poll:           90 * time.Second,
		MaxJobsPerHour: 20,
		Token:          "lin_api_secret_value",
	}
	f.server.linear = &sources.Poller{}
	on := f.linearSettings(t)
	wantProjects := []*jidokav1.LinearProjectRoute{{Project: "Jidoka", Repository: "owner/repo"}, {Project: "Web App", Repository: "owner/web"}}
	wantTeams := []*jidokav1.LinearTeamRoute{{Team: "ENG", Repository: "owner/repo"}, {Team: "WEB", Repository: "owner/web"}}
	if !on.Enabled || on.AppUserId != "app-user" || !slices.Equal(on.AllowedUsers, []string{"alice-id", "bob-id"}) || on.PollInterval.AsDuration() != 90*time.Second || on.Pipeline != "default" || on.MaxJobsPerHour != 20 {
		t.Fatalf("settings = %v", on)
	}
	requireProtos(t, wantProjects, on.Projects)
	requireProtos(t, wantTeams, on.Teams)
	if on.Renews || !slices.Equal(on.CredentialEnv, []string{"LINEAR_API_TOKEN"}) {
		t.Fatalf("a fixed token: settings = %v", on)
	}
	if body := protojson.Format(on); strings.Contains(body, "lin_api_secret_value") {
		t.Fatalf("the Linear token leaked: %s", body)
	}

	// Project-only mappings return projects and no teams.
	f.server.config.Linear.Teams = nil
	projectsOnly := f.linearSettings(t)
	requireProtos(t, wantProjects, projectsOnly.Projects)
	if !projectsOnly.Enabled || len(projectsOnly.Teams) != 0 {
		t.Fatalf("project-only settings = %v", projectsOnly)
	}

	f.server.config.Linear.Token = ""
	f.server.config.Linear.ClientID = "client-id-value"
	f.server.config.Linear.ClientSecret = "client-secret-value"
	renewing := f.linearSettings(t)
	if !renewing.Renews || !slices.Equal(renewing.CredentialEnv, []string{"LINEAR_CLIENT_ID", "LINEAR_CLIENT_SECRET"}) {
		t.Fatalf("client credentials: settings = %v", renewing)
	}
	if body := protojson.Format(renewing); strings.Contains(body, "client-secret-value") || strings.Contains(body, "client-id-value") {
		t.Fatalf("the Linear credentials leaked: %s", body)
	}
}

func TestListAgentsReturnsFrontMatterPromptAndUses(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement"}, {Name: "review", Run: "jidoka agent review"}}},
			"quick":   {Name: "quick", Harness: "agy", Model: "gemini-4-neon-high", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement", Harness: "agy", Model: "gemini-4-neon-high"}}},
		},
		Agents: map[string]harness.Agent{
			"implement": {Name: "implement", Harness: "claude", Model: "opus", Prompt: "Implement the request."},
			"review":    {Name: "review", Harness: "codex", Program: "/opt/codex", Prompt: "Review the diff."},
			"unused":    {Name: "unused", Harness: "pi", Prompt: "Unused instructions."},
		},
	}
	want := []*jidokav1.Agent{
		{
			Name: "implement", Harness: "claude", Model: "opus", Prompt: "Implement the request.",
			Uses: []*jidokav1.AgentUse{
				{Pipeline: "default", Step: "implement", Harness: "claude", Model: "opus"},
				{Pipeline: "quick", Step: "implement", Harness: "agy", Model: "gemini-4-neon-high"},
			},
		},
		{
			Name: "review", Harness: "codex", Command: "/opt/codex", Prompt: "Review the diff.",
			Uses: []*jidokav1.AgentUse{{Pipeline: "default", Step: "review", Harness: "codex"}},
		},
		{Name: "unused", Harness: "pi", Prompt: "Unused instructions."},
	}
	requireProtos(t, want, f.agents(t))
}
