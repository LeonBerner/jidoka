package controlplane

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/config"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// config.yaml's projects decide for the repositories it lists, and Settings
// for those added in the web app.
func (s *Server) projectCaps(ctx context.Context) (jobstore.ProjectCaps, error) {
	cfg := s.state().config
	caps := jobstore.ProjectCaps{}
	for repository, project := range cfg.Projects {
		if project.MaxRunningJobs != nil {
			caps.Set(repository, *project.MaxRunningJobs)
		}
	}
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return nil, err
	}
	listed := cfg.Repositories()
	for _, project := range added {
		inConfig := slices.ContainsFunc(listed, func(repository string) bool { return strings.EqualFold(repository, project.Repo) })
		if project.MaxRunningJobs != nil && !inConfig {
			caps.Set(project.Repo, *project.MaxRunningJobs)
		}
	}
	return caps, nil
}

// A changed cap counts from the next claim.
func diffProjects(prev, next map[string]config.Project) []string {
	capOf := func(projects map[string]config.Project, repository string) string {
		if limit := projects[repository].MaxRunningJobs; limit != nil {
			return strconv.Itoa(*limit)
		}
		return "none"
	}
	homeOf := func(projects map[string]config.Project, repository string) string {
		return cmp.Or(projects[repository].Home, "none")
	}
	repositories := slices.AppendSeq(slices.Collect(maps.Keys(prev)), maps.Keys(next))
	slices.Sort(repositories)
	var changed []string
	for _, repository := range slices.Compact(repositories) {
		if before, after := capOf(prev, repository), capOf(next, repository); before != after {
			changed = append(changed, fmt.Sprintf("projects.%s.max_running_jobs: %s -> %s", repository, before, after))
		}
		if before, after := homeOf(prev, repository), homeOf(next, repository); before != after {
			changed = append(changed, fmt.Sprintf("projects.%s.home: %s -> %s", repository, before, after))
		}
		if before, after := prev[repository].AutoMerge, next[repository].AutoMerge; before != after {
			changed = append(changed, fmt.Sprintf("projects.%s.auto_merge: %t -> %t", repository, before, after))
		}
		if before, after := prev[repository].DailyBudget.String(), next[repository].DailyBudget.String(); before != after {
			changed = append(changed, fmt.Sprintf("projects.%s.daily_budget: %s -> %s", repository, before, after))
		}
	}
	return changed
}

func projectCap(limit *int) *int32 {
	if limit == nil {
		return nil
	}
	return new(int32(*limit))
}
