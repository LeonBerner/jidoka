package controlplane

import (
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// An empty home clears it.
func (f *fixture) setProjectHome(t *testing.T, repository, home string) (*jidokav1.Setup, error) {
	t.Helper()
	request := &jidokav1.SetProjectHomeRequest{Repository: repository, Home: home}
	response, err := f.setupClient().SetProjectHome(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Setup, nil
}

// homesIn is the home repository of each project in setup that has one.
func homesIn(setup *jidokav1.Setup) map[string]string {
	homes := map[string]string{}
	for _, project := range setup.Projects {
		if project.Home != "" {
			homes[project.Repository] = project.Home
		}
	}
	return homes
}

func TestSettingsSetsTheHomeRepositoryOfAProjectAddedInTheApp(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo", "Owner/Home"}, map[string]config.Project{"owner/repo": {Home: "Owner/Home"}})
	for _, repository := range []string{"owner/app", "owner/docs"} {
		if _, err := f.addProject(t, repository); err != nil {
			t.Fatal(err)
		}
	}
	setup, err := f.setProjectHome(t, "Owner/App", "https://github.com/owner/home")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"owner/repo": "Owner/Home", "owner/app": "Owner/Home"}; !maps.Equal(homesIn(setup), want) {
		t.Fatalf("homes = %v, want %v", homesIn(setup), want)
	}
	// A run in the home reads the projects that name it, from both places.
	if projects, err := f.server.homeProjects(t.Context(), "owner/home"); err != nil || !slices.Equal(projects, []string{"owner/app", "owner/repo"}) {
		t.Fatalf("the projects of the home = %v, %v", projects, err)
	}
	if projects, err := f.server.homeProjects(t.Context(), "owner/app"); err != nil || len(projects) != 0 {
		t.Fatalf("the projects of a repository that is no home = %v, %v", projects, err)
	}

	for _, refused := range []struct {
		name, repository, home string
		code                   connect.Code
		want                   string
	}{
		{"a project config.yaml lists", "owner/repo", "owner/docs", connect.CodeFailedPrecondition, "listed in config.yaml"},
		{"no such project", "owner/unknown", "owner/home", connect.CodeNotFound, "not a project"},
		{"a home repository that is no project", "owner/app", "owner/unknown", connect.CodeInvalidArgument, "owner/unknown, is not a project"},
		{"not a repository", "owner/app", "owner", connect.CodeInvalidArgument, "not a repository name"},
		{"itself", "owner/app", "Owner/App", connect.CodeInvalidArgument, "its own home repository"},
		{"one that has a home repository in Settings", "owner/docs", "owner/app", connect.CodeInvalidArgument, "has a home repository itself"},
		{"one that has a home repository in config.yaml", "owner/docs", "owner/repo", connect.CodeInvalidArgument, "has a home repository itself"},
	} {
		if _, err := f.setProjectHome(t, refused.repository, refused.home); codeOf(err) != refused.code || !strings.Contains(err.Error(), refused.want) {
			t.Fatalf("%s: err = %v, want %s with %q", refused.name, err, refused.code, refused.want)
		}
	}

	if setup, err = f.setProjectHome(t, "owner/app", ""); err != nil || homesIn(setup)["owner/app"] != "" {
		t.Fatalf("homes after clearing = %v, err = %v", homesIn(setup), err)
	}
}

func TestAHomeRepositoryCannotGetOneOrBeRemovedWhileAProjectNamesIt(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo"}, nil)
	for _, repository := range []string{"owner/home", "owner/app"} {
		if _, err := f.addProject(t, repository); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.setProjectHome(t, "owner/app", "owner/home"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.setProjectHome(t, "owner/home", "owner/repo"); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "has a home repository itself") {
		t.Fatalf("giving the home repository one: err = %v", err)
	}
	if _, err := f.removeProject(t, "Owner/Home"); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "the home repository of owner/app") {
		t.Fatalf("removing the home repository: err = %v", err)
	}
	if repositories, err := f.repositories(f.token); err != nil || !slices.Contains(repositories, "owner/home") {
		t.Fatalf("repositories = %v, err = %v, want owner/home kept", repositories, err)
	}
	if _, err := f.setProjectHome(t, "owner/app", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.removeProject(t, "owner/home"); err != nil {
		t.Fatalf("removing it once no project names it: %v", err)
	}
}

func TestAReloadNamesEachHomeRepositoryItChanges(t *testing.T) {
	before := map[string]config.Project{"owner/a": {Home: "owner/home"}, "owner/b": {Home: "owner/home"}}
	after := map[string]config.Project{"owner/a": {Home: "owner/home"}, "owner/c": {Home: "owner/home"}}
	want := []string{"projects.owner/b.home: owner/home -> none", "projects.owner/c.home: none -> owner/home"}
	if got := diffProjects(before, after); !slices.Equal(got, want) {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}

func githubSection(repositories ...string) string {
	return "github:\n  handle: jidoka-bot\n  repositories: [" + strings.Join(repositories, ", ") + "]\n"
}

func TestAReloadAppliesAHomeRepositoryAndRefusesOneThatBreaksSettings(t *testing.T) {
	rf := newReloadFixture(t)
	const alphaHome = "projects:\n  owner/alpha:\n    home: owner/home\n"
	rf.writeConfig(t, githubSection("owner/alpha", "owner/home", "owner/base"), alphaHome)
	status, result, errMsg := rf.postReload(t, rf.token)
	if status != http.StatusOK || !slices.Contains(result.Changed, "projects.owner/alpha.home: none -> owner/home") {
		t.Fatalf("status = %d, result = %+v, err = %q", status, result, errMsg)
	}
	if err := rf.server.factoryStore.AddProject(t.Context(), "owner/app", "alice"); err != nil {
		t.Fatal(err)
	}
	setup, err := rf.setProjectHome(t, "owner/app", "owner/home")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"owner/alpha": "owner/home", "owner/app": "owner/home"}
	if !maps.Equal(homesIn(setup), want) {
		t.Fatalf("homes = %v, want %v", homesIn(setup), want)
	}

	for name, broken := range map[string]struct {
		config []string
		want   string
	}{
		"the home repository is gone":            {[]string{githubSection("owner/alpha")}, "the home repository of owner/app, owner/home, is not a project"},
		"the home repository has one of its own": {[]string{githubSection("owner/alpha", "owner/home", "owner/base"), "projects:\n  owner/home:\n    home: owner/base\n"}, "has a home repository itself, owner/base"},
	} {
		t.Run(name, func(t *testing.T) {
			rf.writeConfig(t, broken.config...)
			if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, broken.want) {
				t.Fatalf("status = %d, err = %q, want %q", status, errMsg, broken.want)
			}
			if home := rf.server.state().config.Projects["owner/alpha"].Home; home != "owner/home" {
				t.Fatalf("after a refused reload owner/alpha's home repository is %q, want it unchanged", home)
			}
			next, err := config.LoadConfig(rf.configPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := New(next, Stores{Factory: rf.server.factoryStore}, &factory.Factory{Pipelines: rf.server.factory.Pipelines}, "test", io.Discard); err == nil || !strings.Contains(err.Error(), broken.want) {
				t.Fatalf("starting with it: err = %v, want %q", err, broken.want)
			}
		})
	}
}

// An agent may quote a private home repository, or a private project of the
// same home, in a public project's pull request, so start and reload say which
// pairs allow it.
func TestAPublicProjectWithAPrivateHomeIsWarnedAbout(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/open", "owner/closed", "owner/private-home", "owner/lost"}, map[string]config.Project{
		"owner/open": {Home: "owner/private-home"}, "owner/closed": {Home: "owner/private-home"},
	})
	access := func(repository string, private bool) {
		f.server.githubCache.setAccess(repository, forge.Access{DefaultBranch: "main", Private: private}, f.server.currentTime().Add(time.Hour), f.server.githubCache.generation())
	}
	access("owner/open", false)
	access("owner/closed", true)
	access("owner/private-home", true)
	warnings := f.server.homeWarnings(t.Context())
	if len(warnings) != 2 || !strings.Contains(warnings[0], "owner/open is public") || !strings.Contains(warnings[0], "owner/private-home is private") || !strings.Contains(warnings[1], "owner/closed, another project") {
		t.Fatalf("warnings = %q, want two about owner/open", warnings)
	}
	// A linked job in owner/open may read owner/closed, another project of the home.
	access("owner/private-home", false)
	warnings = f.server.homeWarnings(t.Context())
	if len(warnings) != 1 || !strings.Contains(warnings[0], "owner/open is public and owner/closed") {
		t.Fatalf("warnings = %q, want one about owner/closed", warnings)
	}
	access("owner/closed", false)
	if warnings := f.server.homeWarnings(t.Context()); len(warnings) != 0 {
		t.Fatalf("warnings about public repositories = %q", warnings)
	}
	for repository, want := range map[string]string{"Owner/Open": "owner/private-home", "owner/lost": ""} {
		if home, err := f.server.projectHome(t.Context(), repository); err != nil || home != want {
			t.Errorf("the home of %s = %q, %v; want %q", repository, home, err, want)
		}
	}
}
