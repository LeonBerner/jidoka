package controlplane

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

// newForgejoFixture is a control plane with a GitHub App installed on
// owner/repo and a Forgejo at forgejo.test that lists owner/app.
func newForgejoFixture(t *testing.T) (*fixture, *fakeforgejo.Server) {
	t.Helper()
	github := fakegh.Install(t, testConfig().GitHub.Handle)
	forgejo := fakeforgejo.New(t, "forgejo-token", fakeforgejo.User{Login: "jidoka", Email: "jidoka@forgejo.test"})
	forgejo.AddRepo("owner", "app").Admin = true
	forgejo.AddRepo("owner", "other")
	cfg := testConfig()
	cfg.Forges = []config.Forge{{Host: "forgejo.test", Kind: config.ForgeKindForgejo, Handle: "jidoka", Repositories: []string{"forgejo.test/owner/app"}, APIURL: forgejo.APIURL(), Token: "forgejo-token"}}
	store := openTestStore(t)
	server, err := New(cfg, store, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	server.app = fakeApp{installed: map[string]bool{"owner/repo": true}}
	token, err := store.CreateToken(t.Context(), "runner-1", tickets.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	t.Cleanup(web.Close)
	return &fixture{server: server, store: store, http: web, token: token, github: github}, forgejo
}

func TestSetupChecksEachForgejoAndItsRepositories(t *testing.T) {
	f, forgejo := newForgejoFixture(t)
	_, setup := f.setup(t, http.MethodGet, "/api/v1/setup", nil)
	host := check(setup, "forgejo.test")
	if !host.OK || !host.Required || host.Detail != "Connected to Forgejo as jidoka." {
		t.Fatalf("forgejo check = %+v", host)
	}
	if len(setup.Projects) != 1 || setup.Projects[0] != (ProjectView{Repo: "forgejo.test/owner/app", Source: "config"}) {
		t.Fatalf("projects = %+v", setup.Projects)
	}

	// A Forgejo project is checked on Forgejo, not against the GitHub App.
	if status, setup := f.setup(t, http.MethodPost, "/api/v1/projects", map[string]string{"repo": "https://forgejo.test/owner/other"}); status != http.StatusOK || len(setup.Projects) != 2 || setup.Projects[1].Repo != "forgejo.test/owner/other" || setup.Projects[1].Problem != "" {
		t.Fatalf("status = %d, setup = %+v", status, setup)
	}
	if status, _ := f.setup(t, http.MethodPost, "/api/v1/projects", map[string]string{"repo": "forgejo.test/owner/missing"}); status != http.StatusBadRequest {
		t.Fatalf("adding a repository Forgejo does not have: status = %d", status)
	}
	if status, setup := f.setup(t, http.MethodDelete, "/api/v1/projects/forgejo.test/owner/other", nil); status != http.StatusOK || len(setup.Projects) != 1 {
		t.Fatalf("status = %d, setup = %+v", status, setup)
	}
	if status, _ := f.setup(t, http.MethodDelete, "/api/v1/projects/forgejo.test/owner/app", nil); status != http.StatusConflict {
		t.Fatalf("removing a config repository: status = %d", status)
	}

	// A token Forgejo refuses fails the check and flags its repositories.
	forgejo.Update(func() { forgejo.Token = "rotated" })
	_, setup = f.setup(t, http.MethodGet, "/api/v1/setup?refresh=1", nil)
	if host := check(setup, "forgejo.test"); host.OK || !strings.Contains(host.Detail, "token is required") || !strings.Contains(host.Fix, "token_env") {
		t.Fatalf("forgejo check = %+v", host)
	}
	if setup.Ready || !strings.Contains(setup.Projects[0].Problem, "forgejo.test") {
		t.Fatalf("setup = %+v", setup)
	}
}

func TestSettingsShowForgejoRepositoryAccess(t *testing.T) {
	f, _ := newForgejoFixture(t)
	response, body := f.call(t, http.MethodGet, "/api/v1/settings/github", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	var settings GitHubSettings
	if err := json.Unmarshal(body, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Repositories) != 1 {
		t.Fatalf("repositories = %+v", settings.Repositories)
	}
	access := settings.Repositories[0]
	if access.Repo != "forgejo.test/owner/app" || access.DefaultBranch != "main" || access.Problem != "" || len(access.Warnings) != 2 || !strings.Contains(access.Warnings[0], "no branch protection") {
		t.Fatalf("access = %+v", access)
	}
}

// A Forgejo's issues block turns its poller on, off and over on a live
// reload, and a mistake in it changes nothing.
func TestReloadAppliesForgejoIssueSettingsLive(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "forgejo-token")
	rf := newReloadFixture(t)
	write := func(issues string) {
		writeFile(t, rf.configPath, `server:
  listen: 127.0.0.1:0
  database: .jidoka/tickets.db
  factory: factory
  default_preset: default
  run_timeout: 30m

github:
  handle: jidoka-bot
  repositories: [owner/alpha]

forges:
  - host: forgejo.test
    kind: forgejo
    handle: jidoka
    repositories: [owner/app, owner/site]
    api_url: https://forgejo.test/api/v1
    token_env: FORGEJO_TOKEN
`+issues)
	}
	reload := func() ReloadResult {
		t.Helper()
		status, result, message := rf.postReload(t, rf.token)
		if status != http.StatusOK {
			t.Fatalf("reload = %d %q", status, message)
		}
		return result
	}

	write("")
	reload()
	if pollers := rf.server.state().forgejoIssues; len(pollers) != 0 {
		t.Fatalf("pollers with no issues block = %+v", pollers)
	}

	write("    issues:\n      allowed_users: [alice]\n      repositories: [owner/site]\n      poll_seconds: 15\n")
	reload()
	pollers := rf.server.state().forgejoIssues
	if len(pollers) != 1 {
		t.Fatalf("pollers = %+v", pollers)
	}
	on := pollers[0]
	if on.Tracker.Name() != "forgejo" || on.Tracker.Scope() != "forgejo.test" || on.Interval != 15*time.Second || on.MaxJobsPerHour != 10 ||
		on.Rules.Preset != "default" || !slices.Equal(on.Rules.Repositories, []string{"forgejo.test/owner/site"}) || !slices.Equal(on.Rules.AllowedUsers, []string{"alice"}) {
		t.Fatalf("poller = %+v, rules = %+v", on, on.Rules)
	}

	if reload(); rf.server.state().forgejoIssues[0] != on {
		t.Fatal("a reload with no change replaced the poller")
	}

	write("    issues:\n      allowed_users: [alice, bob]\n      repositories: [owner/site]\n      poll_seconds: 15\n")
	result := reload()
	if !slices.Contains(result.Changed, "forges: changed forgejo.test (issues)") {
		t.Fatalf("changed = %q", result.Changed)
	}
	changed := rf.server.state().forgejoIssues
	if len(changed) != 1 || changed[0] == on || !slices.Equal(changed[0].Rules.AllowedUsers, []string{"alice", "bob"}) {
		t.Fatalf("pollers after a change = %+v", changed)
	}

	write("    issues:\n      allowed_users: [alice]\n      pipeline: missing\n")
	if status, _, message := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(message, `forges[0].issues.pipeline "missing" is not in the factory`) {
		t.Fatalf("reload with an unknown pipeline = %d %q", status, message)
	}
	if rf.server.state().forgejoIssues[0] != changed[0] {
		t.Fatal("a failed reload replaced the poller")
	}

	write("")
	reload()
	if pollers := rf.server.state().forgejoIssues; len(pollers) != 0 {
		t.Fatalf("pollers after removing the issues block = %+v", pollers)
	}
}
