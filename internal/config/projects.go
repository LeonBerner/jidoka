package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func checkProjects(projects map[string]factory.ProjectSettings, listed []string) (map[string]factory.ProjectSettings, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	indexOf := func(name string) int {
		return slices.IndexFunc(listed, func(repository string) bool { return strings.EqualFold(repository, name) })
	}
	checked := make(map[string]factory.ProjectSettings, len(projects))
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
		if err := project.Check("projects: " + name); err != nil {
			return nil, err
		}
		if project.Home = strings.TrimSpace(project.Home); project.Home != "" {
			home, err := forge.ParseRepo(project.Home)
			if err != nil {
				return nil, fmt.Errorf("projects: %s.home: %w", name, err)
			}
			index := indexOf(home.String())
			if index < 0 {
				return nil, fmt.Errorf("projects: %s.home: %s is not in github.repositories or a forge's repositories. List it there, even when it was added in the web app", name, project.Home)
			}
			project.Home = listed[index]
			homes[repository] = project.Home
		}
		checked[repository] = project
	}
	if err := factory.CheckHomes(homes, listed); err != nil {
		return nil, fmt.Errorf("projects: %w", err)
	}
	return checked, nil
}
