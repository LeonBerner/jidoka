package controlplane

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const homeWarningTimeout = 20 * time.Second

// An agent that reads a private repository can quote it in a public pull
// request. A forge that gives no answer also gives a warning, so no warning means
// that the pairs are safe.
func (p connectedProjects) homeWarnings(ctx context.Context) []string {
	if p.factoryStore == nil {
		return nil
	}
	ctx, done := context.WithTimeout(ctx, homeWarningTimeout)
	defer done()
	projects, err := p.projects(ctx)
	if err != nil {
		return []string{"Jidoka could not look up the projects' home repositories: " + err.Error()}
	}
	type answer struct {
		private bool
		err     error
	}
	asked := map[string]answer{}
	private := func(repository string) (bool, error) {
		found, ok := asked[repository]
		if !ok {
			access, err := p.lookups.repoAccess(ctx, repository, false)
			found = answer{access.Private, err}
			asked[repository] = found
		}
		return found.private, found.err
	}
	var warnings []string
	for _, each := range projects {
		project, home := each.Repo, each.Home
		if home == "" {
			continue
		}
		closed, err := private(project)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Jidoka could not tell whether %s is public: %v", project, err))
			continue
		}
		if closed {
			continue
		}
		switch closed, err := private(home); {
		case err != nil:
			warnings = append(warnings, fmt.Sprintf("Jidoka could not tell whether %s is public and its home repository %s private: %v", project, home, err))
		case closed:
			warnings = append(warnings, fmt.Sprintf("the project %s is public and its home repository %s is private, so an agent may quote %s in a pull request everyone can read", project, home, home))
		}
		for _, other := range projects.UsersOf(home) {
			if strings.EqualFold(other, project) {
				continue
			}
			switch closed, err := private(other); {
			case err != nil:
				warnings = append(warnings, fmt.Sprintf("Jidoka could not tell whether %s, another project of the home repository of the public project %s, is private: %v", other, project, err))
			case closed:
				warnings = append(warnings, fmt.Sprintf("the project %s is public and %s, another project of its home repository %s, is private, so a linked job in %s may quote %s in a pull request everyone can read", project, other, home, project, other))
			}
		}
	}
	return warnings
}
