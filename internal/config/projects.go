package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// Project holds the settings of a repository config.yaml lists, under its name
// in projects.
type Project struct {
	// MaxRunningJobs is how many of the project's jobs may run at once. A job
	// past it stays queued until one of them ends. Nil lets any number.
	MaxRunningJobs *int `yaml:"max_running_jobs"`
}

// checkProjects keys each project by the name listed lists it under, and checks
// its settings. A project added in the web app has its settings in Settings,
// so projects names only repositories config.yaml lists.
func checkProjects(projects map[string]Project, listed []string) (map[string]Project, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	checked := make(map[string]Project, len(projects))
	for name, project := range projects {
		ref, err := forge.ParseRepo(strings.TrimSpace(name))
		if err != nil {
			return nil, fmt.Errorf("projects: %w", err)
		}
		index := slices.IndexFunc(listed, func(repository string) bool { return strings.EqualFold(repository, ref.String()) })
		if index < 0 {
			return nil, fmt.Errorf("projects: %s is not in github.repositories or a forge's repositories. Settings sets the cap of a project added in the web app", name)
		}
		repository := listed[index]
		if _, twice := checked[repository]; twice {
			return nil, fmt.Errorf("projects names %s twice", repository)
		}
		if limit := project.MaxRunningJobs; limit != nil && *limit < 1 {
			return nil, fmt.Errorf("projects: %s.max_running_jobs must be at least 1. Leave it out for no cap", name)
		}
		checked[repository] = project
	}
	return checked, nil
}
