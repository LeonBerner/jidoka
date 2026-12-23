package controlplane

import (
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
)

func capOf(limit int) config.Project { return config.Project{MaxRunningJobs: &limit} }

func TestAReloadNamesEachProjectCapItChanges(t *testing.T) {
	before := map[string]config.Project{"owner/a": capOf(1), "owner/b": capOf(2), "owner/c": {}}
	after := map[string]config.Project{"owner/a": capOf(1), "owner/b": capOf(3), "owner/d": capOf(1)}
	want := []string{
		"projects.owner/b.max_running_jobs: 2 -> 3",
		"projects.owner/d.max_running_jobs: none -> 1",
	}
	if got := diffProjects(before, after); !slices.Equal(got, want) {
		t.Fatalf("changes = %q, want %q", got, want)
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
