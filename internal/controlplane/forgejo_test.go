package controlplane_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
)

func TestSetupChecksEachForgejoAndItsRepositories(t *testing.T) {
	forgejo := newForgejo(t)
	p := planetest.Start(t, planetest.Options{Config: onForgejo(forgejo)})
	setup := getSetup(t, p, false)
	host := check(setup, "forgejo.test")
	if !host.Ok || !host.Required || host.Detail != "Connected to Forgejo as jidoka." {
		t.Fatalf("forgejo check = %v", host)
	}
	if len(setup.Projects) != 1 || setup.Projects[0].Repository != "forgejo.test/owner/app" || setup.Projects[0].Source != jidokav1.ProjectSource_PROJECT_SOURCE_CONFIG {
		t.Fatalf("projects = %v", setup.Projects)
	}

	added, err := add(t, p, "https://forgejo.test/owner/other")
	if err != nil || len(added.Projects) != 2 || added.Projects[1].Repository != "forgejo.test/owner/other" || added.Projects[1].Problem != "" {
		t.Fatalf("setup = %v, err = %v", added, err)
	}
	if _, err := add(t, p, "forgejo.test/owner/missing"); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("adding a repository Forgejo does not have: err = %v", err)
	}
	team := fakeforgejo.Team{ID: 1, Name: "readers", Units: map[string]string{"repo.code": "read", "repo.pulls": "read"}}
	hidden := forgejo.AddRepo("owner", "hidden")
	forgejo.Update(func() {
		hidden.Collaborators, hidden.Teams = map[int64]string{fakeforgejo.UserID("jidoka"): "write"}, []fakeforgejo.Team{team}
	})
	if _, err := add(t, p, "forgejo.test/owner/hidden"); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "add jidoka to that team on forgejo.test") {
		t.Fatalf("adding a repository with a hidden team: err = %v", err)
	}
	removed, err := remove(t, p, "forgejo.test/owner/other")
	if err != nil || len(removed.Projects) != 1 {
		t.Fatalf("setup = %v, err = %v", removed, err)
	}
	if _, err := remove(t, p, "forgejo.test/owner/app"); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("removing a config repository: err = %v", err)
	}

	forgejo.Update(func() { forgejo.Token = "rotated" })
	setup = getSetup(t, p, true)
	if host := check(setup, "forgejo.test"); host.Ok || !strings.Contains(host.Detail, "token is required") || !strings.Contains(host.Fix, "token_env") {
		t.Fatalf("forgejo check = %v", host)
	}
	if setup.Ready || !strings.Contains(setup.Projects[0].Problem, "forgejo.test") {
		t.Fatalf("setup = %v", setup)
	}
}

func TestSettingsShowForgejoRepositoryAccess(t *testing.T) {
	forgejo := newForgejo(t)
	p := planetest.Start(t, planetest.Options{Config: onForgejo(forgejo)})
	app := forgejo.AddRepo("owner", "app")
	forgejo.Update(func() {
		app.Collaborators = map[int64]string{fakeforgejo.UserID("jidoka"): "write"}
		app.Teams = []fakeforgejo.Team{{ID: 1, Name: "readers", Units: map[string]string{"repo.pulls": "read"}}}
	})
	access := githubSettings(t, p, true).Repositories[0]
	if len(access.Warnings) != 2 || !strings.Contains(access.Warnings[1], "Jidoka cannot tell who may write code to owner/app") {
		t.Fatalf("access with a hidden team = %v", access)
	}
	forgejo.AddRepo("owner", "app").Admin = true
	settings := githubSettings(t, p, true)
	if len(settings.Repositories) != 1 {
		t.Fatalf("repositories = %v", settings.Repositories)
	}
	access = settings.Repositories[0]
	if access.Repository != "forgejo.test/owner/app" || access.DefaultBranch != "main" || access.Problem != "" || len(access.Warnings) != 2 || !strings.Contains(access.Warnings[0], "no branch protection") {
		t.Fatalf("access = %v", access)
	}
}
