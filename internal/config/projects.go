package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// Project holds the settings of a repository config.yaml lists, under its name
// in projects.
type Project struct {
	// MaxRunningJobs is how many of the project's jobs may run at once. A job
	// past it stays queued until one of them ends. Nil lets any number.
	MaxRunningJobs *int `yaml:"max_running_jobs"`
	// Home is the project's home repository, which holds the instructions,
	// skills and docs several projects share. Empty is none.
	Home string `yaml:"home"`
	// AutoMerge lets the control plane merge a pull request once its checks
	// pass and its review is clean. The merge gate must also approve it at low
	// risk.
	// Off is observe mode, where a person merges every pull request.
	AutoMerge bool `yaml:"auto_merge"`
	// DailyBudget caps what the project's runs may spend in a UTC day, in
	// tokens, US dollars or both. A run that would start past it fails its
	// job as over budget. Nil caps nothing.
	DailyBudget *runnerv1.Budget `yaml:"daily_budget"`
}

// checkProjects keys each project by the name listed lists it under, and checks
// its settings. A project added in the web app has its settings in Settings,
// so projects names only repositories config.yaml lists.
func checkProjects(projects map[string]Project, listed []string) (map[string]Project, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	indexOf := func(name string) int {
		return slices.IndexFunc(listed, func(repository string) bool { return strings.EqualFold(repository, name) })
	}
	checked := make(map[string]Project, len(projects))
	homes := map[string]string{}
	for name, project := range projects {
		ref, err := forge.ParseRepo(strings.TrimSpace(name))
		if err != nil {
			return nil, fmt.Errorf("projects: %w", err)
		}
		index := indexOf(ref.String())
		if index < 0 {
			return nil, fmt.Errorf("projects: %s is not in github.repositories or a forge's repositories. A project added in the web app has its settings in Settings", name)
		}
		repository := listed[index]
		if _, twice := checked[repository]; twice {
			return nil, fmt.Errorf("projects names %s twice", repository)
		}
		if limit := project.MaxRunningJobs; limit != nil && *limit < 1 {
			return nil, fmt.Errorf("projects: %s.max_running_jobs must be at least 1. Leave it out for no cap", name)
		}
		if budget := project.DailyBudget; budget != nil {
			if budget.IsZero() {
				return nil, fmt.Errorf("projects: %s.daily_budget: give tokens, usd or both. Leave it out for no cap", name)
			}
			if err := budget.Validate(); err != nil {
				return nil, fmt.Errorf("projects: %s.daily_budget: %w", name, err)
			}
		}
		if project.Home = strings.TrimSpace(project.Home); project.Home != "" {
			home, err := forge.ParseRepo(project.Home)
			if err != nil {
				return nil, fmt.Errorf("projects: %s.home: %w", name, err)
			}
			// The file cannot see the projects added in the web app, so it
			// names only those it lists.
			index := indexOf(home.String())
			if index < 0 {
				return nil, fmt.Errorf("projects: %s.home: %s is not in github.repositories or a forge's repositories. List it there, even when it was added in the web app", name, project.Home)
			}
			project.Home = listed[index]
			homes[repository] = project.Home
		}
		checked[repository] = project
	}
	if err := CheckHomes(homes, listed); err != nil {
		return nil, fmt.Errorf("projects: %w", err)
	}
	return checked, nil
}

// CheckHomes checks the home repository of each project that has one, by the
// project's name. A home repository is one of projects, and has no home
// repository itself.
func CheckHomes(homes map[string]string, projects []string) error {
	for _, project := range slices.Sorted(maps.Keys(homes)) {
		home := homes[project]
		if strings.EqualFold(project, home) {
			return fmt.Errorf("%s cannot be its own home repository", project)
		}
		if !slices.ContainsFunc(projects, func(name string) bool { return strings.EqualFold(name, home) }) {
			return fmt.Errorf("the home repository of %s, %s, is not a project", project, home)
		}
		for other, next := range homes {
			if strings.EqualFold(other, home) {
				return fmt.Errorf("the home repository of %s, %s, has a home repository itself, %s. A home repository cannot have one", project, home, next)
			}
		}
	}
	return nil
}
