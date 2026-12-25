package controlplane_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func setHome(t *testing.T, p *planetest.Plane, repository, home string) (*jidokav1.Setup, error) {
	t.Helper()
	return updateProject(t, p.Operator, &jidokav1.Project{Repository: repository, Home: home}, "home")
}

func TestSettingsSetsTheHomeRepositoryOfAProjectAddedInTheApp(t *testing.T) {
	github := homeOnForge("Owner/Home")
	for _, repository := range []string{"owner/app", "owner/repo"} {
		github.SetAccess(repository, forge.Access{DefaultBranch: "main"})
	}
	p := planetest.Start(t, planetest.Options{
		Config: lists([]string{"owner/repo", "Owner/Home"}, map[string]factory.ProjectSettings{"owner/repo": {Home: "Owner/Home"}}),
		Forges: github.Forges(),
	})
	addProject(t, p, "owner/app")
	addProject(t, p, "owner/docs")
	setup, err := setHome(t, p, "Owner/App", "https://github.com/owner/home")
	if err != nil {
		t.Fatal(err)
	}
	sameHomes(t, setup, map[string]string{"owner/repo": "Owner/Home", "owner/app": "Owner/Home"})

	runner := p.NewRunner(t, "runner-1")
	for _, test := range []struct {
		repository, home string
		projects         []string
	}{
		{"owner/home", "", []string{"owner/app", "owner/repo"}},
		{"owner/app", "Owner/Home", nil},
	} {
		startIn(t, p, test.repository, "a job of "+test.repository)
		run := runner.Next(t)
		var home string
		projects := run.Unreadable
		for _, read := range run.Read {
			if read.Home {
				home = read.Repository
			} else {
				projects = append(projects, read.Repository)
			}
		}
		slices.Sort(projects)
		if home != test.home || !slices.Equal(projects, test.projects) {
			t.Fatalf("a run of %s reads the home %q and the projects %v, want %q and %v", test.repository, home, projects, test.home, test.projects)
		}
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
		if _, err := setHome(t, p, refused.repository, refused.home); planetest.CodeOf(err) != refused.code || !strings.Contains(err.Error(), refused.want) {
			t.Fatalf("%s: err = %v, want %s with %q", refused.name, err, refused.code, refused.want)
		}
	}
	if setup, err = setHome(t, p, "owner/app", ""); err != nil {
		t.Fatal(err)
	}
	sameHomes(t, setup, map[string]string{"owner/repo": "Owner/Home"})
}

func TestAHomeRepositoryCannotGetOneOrBeRemovedWhileAProjectNamesIt(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	remove := func(repository string) error {
		_, err := planetest.Call(t, p.Operator.Setup.RemoveProject, &jidokav1.RemoveProjectRequest{Repository: repository})
		return err
	}
	addProject(t, p, "owner/home")
	addProject(t, p, "owner/app")
	if _, err := setHome(t, p, "owner/app", "owner/home"); err != nil {
		t.Fatal(err)
	}
	if _, err := setHome(t, p, "owner/home", "owner/repo"); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "has a home repository itself") {
		t.Fatalf("giving the home repository one: err = %v", err)
	}
	if err := remove("Owner/Home"); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "the home repository of owner/app") {
		t.Fatalf("removing the home repository: err = %v", err)
	}
	if setup := planetest.Must(t, p.Operator.Setup.GetSetup, &jidokav1.GetSetupRequest{}).Setup; projectIn(setup, "owner/home") == nil {
		t.Fatalf("projects = %v, want owner/home kept", setup.Projects)
	}
	if _, err := setHome(t, p, "owner/app", ""); err != nil {
		t.Fatal(err)
	}
	if err := remove("owner/home"); err != nil {
		t.Fatalf("removing it once no project names it: %v", err)
	}
}

func TestAReloadAppliesAHomeRepositoryAndRefusesOneThatBreaksSettings(t *testing.T) {
	files := newFactoryFiles(t)
	repositories := []string{"owner/alpha", "owner/home", "owner/base"}
	files.configure(t, onDisk(repositories, ""))
	p := files.start(t, planetest.Options{})
	files.configure(t, onDisk(repositories, "projects:\n  owner/alpha:\n    home: owner/home\n"))
	if changed := planetest.Must(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{}).Changed; !slices.Contains(changed, "projects.owner/alpha.home: none -> owner/home") {
		t.Fatalf("changed = %q", changed)
	}
	addProject(t, p, "owner/app")
	setup, err := setHome(t, p, "owner/app", "owner/home")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"owner/alpha": "owner/home", "owner/app": "owner/home"}
	sameHomes(t, setup, want)

	for name, broken := range map[string]struct{ config, want string }{
		"the home repository is gone":            {onDisk([]string{"owner/alpha"}, ""), "the home repository of owner/app, owner/home, is not a project"},
		"the home repository has one of its own": {onDisk(repositories, "projects:\n  owner/home:\n    home: owner/base\n"), "has a home repository itself, owner/base"},
	} {
		t.Run(name, func(t *testing.T) {
			files.configure(t, broken.config)
			if _, err := planetest.Call(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{}); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), broken.want) {
				t.Fatalf("err = %v, want %q", err, broken.want)
			}
			sameHomes(t, planetest.Must(t, p.Operator.Setup.GetSetup, &jidokav1.GetSetupRequest{}).Setup, want)

			next, err := config.LoadConfig(filepath.Join(string(files), "config.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := factory.LoadFor(next.Server.Factory, next.Server.EffectiveDefaultPipeline(), next.Repositories())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := controlplane.New(next, planetest.StoresOn(p.Stores.Database, p.Stores.Workflows), loaded, planetest.Version, p.Log); err == nil || !strings.Contains(err.Error(), broken.want) {
				t.Fatalf("starting with it: err = %v, want %q", err, broken.want)
			}
		})
	}
}

func TestAPublicProjectWithAPrivateHomeIsWarnedAbout(t *testing.T) {
	repositories := []string{"owner/open", "owner/closed", "owner/private-home", "owner/lost"}
	homes := "projects:\n  owner/open:\n    home: owner/private-home\n  owner/closed:\n    home: owner/private-home\n"
	for _, test := range []struct {
		name    string
		private []string
		want    [][]string
	}{
		{"with a private project beside it", []string{"owner/closed", "owner/private-home"},
			[][]string{{"owner/open is public", "owner/private-home is private"}, {"owner/closed, another project"}}},
		{"with a public home", []string{"owner/closed"}, [][]string{{"owner/open is public and owner/closed"}}},
		{"and nothing is private", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := homeOnForge("owner/private-home")
			for _, repository := range repositories {
				github.SetAccess(repository, forge.Access{DefaultBranch: "main", Private: slices.Contains(test.private, repository)})
			}
			files := newFactoryFiles(t)
			files.configure(t, onDisk(repositories, homes))
			p := files.start(t, planetest.Options{Forges: github.Forges()})
			warnings := planetest.Must(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{}).Warnings
			if len(warnings) != len(test.want) {
				t.Fatalf("warnings = %q, want %d", warnings, len(test.want))
			}
			for i, words := range test.want {
				for _, word := range words {
					if !strings.Contains(warnings[i], word) {
						t.Errorf("warning %d = %q, want %q in it", i, warnings[i], word)
					}
				}
			}
		})
	}
}
