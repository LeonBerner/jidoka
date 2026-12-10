package controlplane

import (
	"maps"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func capOf(limit int) config.Project { return config.Project{MaxRunningJobs: &limit} }

// listing makes config.yaml list repositories, with projects' settings.
func (f *fixture) listing(repositories []string, projects map[string]config.Project) {
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.server.config.GitHub.Repositories = repositories
	f.server.config.Projects = projects
	f.server.intake.Update(f.server.config.Server.EffectiveDefaultPipeline(), repositories, f.server.factory.Pipeline)
}

// A project's cap comes from config.yaml for a repository it lists, even one
// also added in the web app, and from Settings for one only the web app added.
func TestAProjectsCapComesFromTheFileThatListsItOrFromSettings(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo", "owner/listed"}, map[string]config.Project{"owner/repo": capOf(2), "owner/listed": {}})
	for repository, limit := range map[string]int{"Owner/Listed": 5, "owner/app": 1, "owner/free": 0} {
		if err := f.server.factoryStore.AddProject(t.Context(), repository, "alice"); err != nil {
			t.Fatal(err)
		}
		if limit > 0 {
			if _, err := f.server.factoryStore.SetProjectCap(t.Context(), repository, &limit); err != nil {
				t.Fatal(err)
			}
		}
	}
	caps, err := f.server.projectCaps(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := (jobstore.ProjectCaps{"owner/repo": 2, "owner/app": 1}); !maps.Equal(caps, want) {
		t.Fatalf("caps = %v, want %v", caps, want)
	}
}

func TestAReloadNamesEachProjectCapItChanges(t *testing.T) {
	before := map[string]config.Project{"owner/a": capOf(1), "owner/b": capOf(2), "owner/c": {}}
	after := map[string]config.Project{"owner/a": capOf(1), "owner/b": capOf(3), "owner/d": capOf(1)}
	want := []string{
		"projects.owner/b.max_running_jobs: 2 -> 3",
		"projects.owner/d.max_running_jobs: none -> 1",
	}
	if got := diffProjectCaps(before, after); !slices.Equal(got, want) {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}
