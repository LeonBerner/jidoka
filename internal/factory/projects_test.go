package factory

import "testing"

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
	if removed, err := store.RemoveProject(ctx, "OWNER/web"); err != nil || !removed {
		t.Fatalf("removed = %v, err = %v", removed, err)
	}
	if removed, err := store.RemoveProject(ctx, "owner/web"); err != nil || removed {
		t.Fatalf("removed twice = %v, err = %v", removed, err)
	}
	if projects, _ := store.Projects(ctx); len(projects) != 1 {
		t.Fatalf("projects = %+v", projects)
	}
}

// A project added in the app keeps the cap it was given, in any case of its
// name, until it is cleared. A repository the app did not add has none to set.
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
