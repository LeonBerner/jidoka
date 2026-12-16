package controlplane

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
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
	stores := openTestStores(t)
	store := stores.Jobs
	server, err := New(cfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	server.app = fakeApp{installed: map[string]bool{"owner/repo": true}}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	t.Cleanup(web.Close)
	return &fixture{server: server, store: store, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token, github: github}, forgejo
}

func TestSetupChecksEachForgejoAndItsRepositories(t *testing.T) {
	f, forgejo := newForgejoFixture(t)
	setup := f.getSetup(t, false)
	host := check(setup, "forgejo.test")
	if !host.Ok || !host.Required || host.Detail != "Connected to Forgejo as jidoka." {
		t.Fatalf("forgejo check = %v", host)
	}
	if len(setup.Projects) != 1 || setup.Projects[0].Repository != "forgejo.test/owner/app" || setup.Projects[0].Source != jidokav1.ProjectSource_PROJECT_SOURCE_CONFIG {
		t.Fatalf("projects = %v", setup.Projects)
	}

	// A Forgejo project is checked on Forgejo, not against the GitHub App.
	added, err := f.addProject(t, "https://forgejo.test/owner/other")
	if err != nil || len(added.Projects) != 2 || added.Projects[1].Repository != "forgejo.test/owner/other" || added.Projects[1].Problem != "" {
		t.Fatalf("setup = %v, err = %v", added, err)
	}
	if _, err := f.addProject(t, "forgejo.test/owner/missing"); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("adding a repository Forgejo does not have: err = %v", err)
	}
	// A team that hides who may write code stops a project from being added.
	team := fakeforgejo.Team{ID: 1, Name: "readers", Units: map[string]string{"repo.code": "read", "repo.pulls": "read"}}
	hidden := forgejo.AddRepo("owner", "hidden")
	forgejo.Update(func() {
		hidden.Collaborators, hidden.Teams = map[int64]string{fakeforgejo.UserID("jidoka"): "write"}, []fakeforgejo.Team{team}
	})
	if _, err := f.addProject(t, "forgejo.test/owner/hidden"); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "add jidoka to that team on forgejo.test") {
		t.Fatalf("adding a repository with a hidden team: err = %v", err)
	}
	removed, err := f.removeProject(t, "forgejo.test/owner/other")
	if err != nil || len(removed.Projects) != 1 {
		t.Fatalf("setup = %v, err = %v", removed, err)
	}
	if _, err := f.removeProject(t, "forgejo.test/owner/app"); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("removing a config repository: err = %v", err)
	}

	// A token Forgejo refuses fails the check and flags its repositories.
	forgejo.Update(func() { forgejo.Token = "rotated" })
	setup = f.getSetup(t, true)
	if host := check(setup, "forgejo.test"); host.Ok || !strings.Contains(host.Detail, "token is required") || !strings.Contains(host.Fix, "token_env") {
		t.Fatalf("forgejo check = %v", host)
	}
	if setup.Ready || !strings.Contains(setup.Projects[0].Problem, "forgejo.test") {
		t.Fatalf("setup = %v", setup)
	}
}

func TestSettingsShowForgejoRepositoryAccess(t *testing.T) {
	f, forgejo := newForgejoFixture(t)
	app := forgejo.AddRepo("owner", "app")
	forgejo.Update(func() {
		app.Collaborators = map[int64]string{fakeforgejo.UserID("jidoka"): "write"}
		app.Teams = []fakeforgejo.Team{{ID: 1, Name: "readers", Units: map[string]string{"repo.pulls": "read"}}}
	})
	access := f.githubSettings(t, true).Repositories[0]
	if len(access.Warnings) != 2 || !strings.Contains(access.Warnings[1], "Jidoka cannot tell who may write code to owner/app") {
		t.Fatalf("access with a hidden team = %v", access)
	}
	forgejo.AddRepo("owner", "app").Admin = true
	settings := f.githubSettings(t, true)
	if len(settings.Repositories) != 1 {
		t.Fatalf("repositories = %v", settings.Repositories)
	}
	access = settings.Repositories[0]
	if access.Repository != "forgejo.test/owner/app" || access.DefaultBranch != "main" || access.Problem != "" || len(access.Warnings) != 2 || !strings.Contains(access.Warnings[0], "no branch protection") {
		t.Fatalf("access = %v", access)
	}
}

// A Forgejo's issues block turns its poller on, off and over on a live
// reload, and a mistake in it changes nothing.
func TestReloadAppliesForgejoIssueSettingsLive(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "forgejo-token")
	rf := newReloadFixture(t)
	write := func(issues string) {
		rf.writeConfig(t, `forges:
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

	write("    issues:\n      allowed_users: [42]\n      repositories: [owner/site]\n      poll_seconds: 15\n")
	reload()
	pollers := rf.server.state().forgejoIssues
	if len(pollers) != 1 {
		t.Fatalf("pollers = %+v", pollers)
	}
	on := pollers[0]
	if on.Tracker.Name() != "forgejo" || on.Tracker.Scope() != "forgejo.test" || on.Interval != 15*time.Second || on.MaxJobsPerHour != 10 ||
		on.Rules.DefaultPipeline != "default" || !slices.Equal(on.Rules.Repositories, []string{"forgejo.test/owner/site"}) || !slices.Equal(on.Rules.AllowedUsers, []string{"42"}) {
		t.Fatalf("poller = %+v, rules = %+v", on, on.Rules)
	}

	if reload(); rf.server.state().forgejoIssues[0] != on {
		t.Fatal("a reload with no change replaced the poller")
	}

	write("    issues:\n      allowed_users: [42, 1024]\n      repositories: [owner/site]\n      poll_seconds: 15\n")
	result := reload()
	if !slices.Contains(result.Changed, "forges: changed forgejo.test (issues)") {
		t.Fatalf("changed = %q", result.Changed)
	}
	changed := rf.server.state().forgejoIssues
	if len(changed) != 1 || changed[0] == on || !slices.Equal(changed[0].Rules.AllowedUsers, []string{"42", "1024"}) {
		t.Fatalf("pollers after a change = %+v", changed)
	}

	write("    issues:\n      allowed_users: [42]\n      pipeline: missing\n")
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
