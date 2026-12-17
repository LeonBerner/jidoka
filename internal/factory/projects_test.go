package factory

import (
	"errors"
	"slices"
	"sync"
	"testing"
)

func anyProjects([]Project) error { return nil }

func TestProjectsAddedInTheAppAreKeptOnceAndCanBeRemoved(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()
	for _, repo := range []string{"owner/web", "owner/api", "Owner/API"} {
		if err := store.AddProject(ctx, repo, "octo"); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := store.Projects(ctx)
	if err != nil || len(projects) != 2 || projects[0].Repo != "owner/api" || projects[1].Repo != "owner/web" || projects[0].AddedBy != "octo" || projects[0].AddedAt.IsZero() {
		t.Fatalf("projects = %+v, err = %v", projects, err)
	}
	if removed, err := store.RemoveProject(ctx, "OWNER/web", anyProjects); err != nil || !removed {
		t.Fatalf("removed = %v, err = %v", removed, err)
	}
	if removed, err := store.RemoveProject(ctx, "owner/web", anyProjects); err != nil || removed {
		t.Fatalf("removed twice = %v, err = %v", removed, err)
	}
	if projects, _ := store.Projects(ctx); len(projects) != 1 {
		t.Fatalf("projects = %+v", projects)
	}
}

func TestAProjectAddedInTheAppKeepsItsCap(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()
	if err := store.AddProject(ctx, "owner/web", "octo"); err != nil {
		t.Fatal(err)
	}
	capOf := func() *int {
		t.Helper()
		projects, err := store.Projects(ctx)
		if err != nil || len(projects) != 1 {
			t.Fatalf("projects = %+v, err = %v", projects, err)
		}
		return projects[0].MaxRunningJobs
	}
	if limit := capOf(); limit != nil {
		t.Fatalf("a new project's cap = %d, want none", *limit)
	}
	two := 2
	if found, err := store.SetProjectCap(ctx, "Owner/Web", &two); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	if limit := capOf(); limit == nil || *limit != 2 {
		t.Fatalf("cap = %v, want 2", limit)
	}
	if found, err := store.SetProjectCap(ctx, "owner/web", nil); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	if limit := capOf(); limit != nil {
		t.Fatalf("cleared cap = %d, want none", *limit)
	}
	if found, err := store.SetProjectCap(ctx, "owner/other", &two); err != nil || found {
		t.Fatalf("a repository the app did not add: found = %v, err = %v", found, err)
	}
}

func TestAProjectAddedInTheAppStartsInObserveModeAndKeepsItsAutoMerge(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()
	for _, repo := range []string{"owner/web", "owner/docs"} {
		if err := store.AddProject(ctx, repo, "octo"); err != nil {
			t.Fatal(err)
		}
	}
	merging := func() []string {
		t.Helper()
		projects, err := store.Projects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var on []string
		for _, project := range projects {
			if project.AutoMerge {
				on = append(on, project.Repo)
			}
		}
		return on
	}
	if on := merging(); len(on) != 0 {
		t.Fatalf("new projects that auto-merge = %v, want none", on)
	}
	if found, err := store.SetProjectAutoMerge(ctx, "Owner/Web", true); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	if on := merging(); !slices.Equal(on, []string{"owner/web"}) {
		t.Fatalf("projects that auto-merge = %v, want owner/web alone", on)
	}
	if found, err := store.SetProjectAutoMerge(ctx, "owner/web", false); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	if on := merging(); len(on) != 0 {
		t.Fatalf("projects that auto-merge = %v, want none once it is off", on)
	}
	if found, err := store.SetProjectAutoMerge(ctx, "owner/other", true); err != nil || found {
		t.Fatalf("a repository the app did not add: found = %v, err = %v", found, err)
	}
}

func TestAProjectAddedInTheAppKeepsItsHomeRepositoryOnlyWhenTheCheckAcceptsIt(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()
	for _, repo := range []string{"owner/home", "owner/web"} {
		if err := store.AddProject(ctx, repo, "octo"); err != nil {
			t.Fatal(err)
		}
	}
	wantHome := func(want string) {
		t.Helper()
		projects, err := store.Projects(ctx)
		if err != nil || len(projects) != 2 || projects[0].Home != "" || projects[1].Home != want {
			t.Fatalf("projects = %+v, err = %v, want owner/web's home repository to be %q", projects, err, want)
		}
	}
	wantHome("")
	checked := func(next []Project) error {
		if len(next) != 2 || next[1].Home != "owner/home" {
			t.Errorf("the check got %+v, want the projects after the change", next)
		}
		return nil
	}
	if found, err := store.SetProjectHome(ctx, "Owner/Web", "owner/home", checked); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	wantHome("owner/home")

	refused := errors.New("refused")
	refuse := func([]Project) error { return refused }
	if found, err := store.SetProjectHome(ctx, "owner/web", "", refuse); !errors.Is(err, refused) || found {
		t.Fatalf("found = %v, err = %v, want the check's error", found, err)
	}
	if removed, err := store.RemoveProject(ctx, "owner/home", refuse); !errors.Is(err, refused) || removed {
		t.Fatalf("removed = %v, err = %v, want the check's error", removed, err)
	}
	wantHome("owner/home")

	if found, err := store.SetProjectHome(ctx, "owner/web", "", anyProjects); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	wantHome("")
	if found, err := store.SetProjectHome(ctx, "owner/other", "owner/home", refuse); err != nil || found {
		t.Fatalf("a repository the app did not add: found = %v, err = %v", found, err)
	}
}

func TestAHomeRepositoryIsNeverRemovedWhileAProjectTakesIt(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()
	gone := errors.New("the home repository is gone")
	named := errors.New("a project names it")
	has := func(projects []Project, matches func(Project) bool) bool {
		return slices.ContainsFunc(projects, matches)
	}
	isHome := func(project Project) bool { return project.Repo == "owner/home" }
	namesHome := func(project Project) bool { return project.Home == "owner/home" }
	for range 20 {
		for _, repo := range []string{"owner/home", "owner/web"} {
			if err := store.AddProject(ctx, repo, "octo"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.SetProjectHome(ctx, "owner/web", "", anyProjects); err != nil {
			t.Fatal(err)
		}
		var setErr, removeErr error
		var wait sync.WaitGroup
		wait.Go(func() {
			_, setErr = store.SetProjectHome(ctx, "owner/web", "owner/home", func(next []Project) error {
				if !has(next, isHome) {
					return gone
				}
				return nil
			})
		})
		wait.Go(func() {
			_, removeErr = store.RemoveProject(ctx, "owner/home", func(left []Project) error {
				if has(left, namesHome) {
					return named
				}
				return nil
			})
		})
		wait.Wait()
		if errors.Is(setErr, gone) == errors.Is(removeErr, named) {
			t.Fatalf("set err = %v, remove err = %v, want exactly one refused", setErr, removeErr)
		}
	}
}
