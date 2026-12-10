package controlplane

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// projectCaps is how many of each project's jobs may run at once: what
// config.yaml's projects say for the repositories it lists, and what Settings
// says for those added in the web app.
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

// diffProjectCaps names each project whose cap in config.yaml a reload changes.
// The next claim reads the new cap.
func diffProjectCaps(prev, next map[string]config.Project) []string {
	capOf := func(projects map[string]config.Project, repository string) string {
		if limit := projects[repository].MaxRunningJobs; limit != nil {
			return strconv.Itoa(*limit)
		}
		return "none"
	}
	repositories := slices.AppendSeq(slices.Collect(maps.Keys(prev)), maps.Keys(next))
	slices.Sort(repositories)
	var changed []string
	for _, repository := range slices.Compact(repositories) {
		if before, after := capOf(prev, repository), capOf(next, repository); before != after {
			changed = append(changed, fmt.Sprintf("projects.%s.max_running_jobs: %s -> %s", repository, before, after))
		}
	}
	return changed
}

// projectCap is a project's cap as the API sends it: unset for none.
func projectCap(limit *int) *int32 {
	if limit == nil {
		return nil
	}
	return new(int32(*limit))
}

// places says which jobs wait for their project's cap: each project's cap, and
// how many places its jobs hold.
type places struct {
	caps jobstore.ProjectCaps
	held jobstore.Places
}

// places reads the caps and the places held now.
func (s *Server) places(ctx context.Context) (places, error) {
	caps, err := s.projectCaps(ctx)
	if err != nil {
		return places{}, err
	}
	held, err := s.store.Places(ctx)
	return places{caps: caps, held: held}, err
}

// waitingFor is the cap a job in state waits for, or 0 when it does not wait
// for its project's cap.
func (p places) waitingFor(record jobstore.Job, state jidokav1.JobState) int32 {
	if state != jidokav1.JobState_JOB_STATE_QUEUED {
		return 0
	}
	return int32(p.caps.WaitsFor(record, p.held))
}
