package controlplane

import (
	"reflect"
	"slices"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
)

func capOf(limit int) factory.ProjectSettings { return factory.ProjectSettings{MaxRunningJobs: &limit} }

func projectChanges(before, after map[string]factory.ProjectSettings) []string {
	changed, _ := compare(&serverState{live: &live.Settings{}, config: config.Config{Projects: before}}, &serverState{live: &live.Settings{}, config: config.Config{Projects: after}})
	return changed
}

func TestAReloadNamesEachProjectCapItChanges(t *testing.T) {
	before := map[string]factory.ProjectSettings{"owner/a": capOf(1), "owner/b": capOf(2), "owner/c": {}}
	after := map[string]factory.ProjectSettings{"owner/a": capOf(1), "owner/b": capOf(3), "owner/d": capOf(1)}
	want := []string{
		"projects.owner/b.max_running_jobs: 2 -> 3",
		"projects.owner/d.max_running_jobs: none -> 1",
	}
	if got := projectChanges(before, after); !slices.Equal(got, want) {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}

func TestAReloadNamesEachHomeRepositoryItChanges(t *testing.T) {
	before := map[string]factory.ProjectSettings{"owner/a": {Home: "owner/home"}, "owner/b": {Home: "owner/home"}}
	after := map[string]factory.ProjectSettings{"owner/a": {Home: "owner/home"}, "owner/c": {Home: "owner/home"}}
	want := []string{"projects.owner/b.home: owner/home -> none", "projects.owner/c.home: none -> owner/home"}
	if got := projectChanges(before, after); !slices.Equal(got, want) {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}

func TestAReloadReportsEachSettingThatIsSet(t *testing.T) {
	type settings struct {
		part any
		skip string
	}
	for name, start := range map[string]func() settings{
		"projects": func() settings { return settings{part: &factory.ProjectSettings{}} },
		"linear": func() settings {
			return settings{part: &config.Linear{Teams: map[string]string{"ENG": "owner/a"}}, skip: "PollInterval"}
		},
		"github_issues": func() settings { return settings{part: &config.GitHubIssues{}} },
		"forges":        func() settings { return settings{part: &config.Forge{Host: "forge.test"}, skip: "Host"} },
	} {
		stateOf := func(part any) *serverState {
			state := &serverState{live: &live.Settings{}}
			switch part := part.(type) {
			case *factory.ProjectSettings:
				state.config.Projects = map[string]factory.ProjectSettings{"owner/a": *part}
			case *config.Linear:
				state.config.Linear = *part
			case *config.GitHubIssues:
				state.config.GitHubIssues = part
			case *config.Forge:
				state.config.Forges = []config.Forge{*part}
			}
			return state
		}
		kind := reflect.TypeOf(start().part).Elem()
		for index := range kind.NumField() {
			before, after := start(), start()
			if kind.Field(index).Name == before.skip {
				continue
			}
			set := reflect.ValueOf(after.part).Elem().Field(index)
			switch set.Kind() {
			case reflect.String:
				set.SetString("changed")
			case reflect.Bool:
				set.SetBool(true)
			case reflect.Int, reflect.Int64:
				set.SetInt(7)
			case reflect.Slice:
				set.Set(reflect.ValueOf([]string{"changed"}))
			case reflect.Map:
				set.Set(reflect.ValueOf(map[string]string{"changed": "owner/b"}))
			case reflect.Pointer:
				set.Set(reflect.New(set.Type().Elem()))
				if budget, ok := set.Interface().(*runnerv1.Budget); ok {
					budget.USD = new(5.0)
				}
			}
			if changed, _ := compare(stateOf(before.part), stateOf(after.part)); len(changed) != 1 {
				t.Errorf("%s: a new %s is reported as %q, want one line", name, kind.Field(index).Name, changed)
			}
		}
	}
}
