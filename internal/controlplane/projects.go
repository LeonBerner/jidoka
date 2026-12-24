package controlplane

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func projectsOf(cfg config.Config, added []factory.Project) factory.Projects {
	return factory.ListedProjects(cfg.Repositories(), cfg.Projects).With(added)
}

func (s *Server) projects(ctx context.Context) (factory.Projects, error) {
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return nil, err
	}
	return projectsOf(s.state().config, added), nil
}

func checkAddedHomes(ctx context.Context, cfg config.Config, store *factory.Store) error {
	if store == nil {
		return nil
	}
	added, err := store.Projects(ctx)
	if err != nil {
		return err
	}
	if err := projectsOf(cfg, added).CheckHomes(); err != nil {
		return fmt.Errorf("config.yaml does not fit the home repositories set in Settings: %w", err)
	}
	return nil
}

func (s *Server) projectCaps(ctx context.Context) (jobstore.ProjectCaps, error) {
	projects, err := s.projects(ctx)
	if err != nil {
		return nil, err
	}
	caps := jobstore.ProjectCaps{}
	for _, project := range projects {
		if project.MaxRunningJobs != nil {
			caps.Set(project.Repo, *project.MaxRunningJobs)
		}
	}
	return caps, nil
}

func (s *Server) projectAutoMerge(ctx context.Context, repository string) (bool, error) {
	projects, err := s.projects(ctx)
	project, _ := projects.Of(repository)
	return project.AutoMerge, err
}

func (s *Server) projectHome(ctx context.Context, repository string) (string, error) {
	projects, err := s.projects(ctx)
	project, _ := projects.Of(repository)
	return project.Home, err
}

func (s *Server) homeProjects(ctx context.Context, repository string) ([]string, error) {
	projects, err := s.projects(ctx)
	return projects.UsersOf(repository), err
}

func (a setupAPI) UpdateProject(ctx context.Context, request *connect.Request[jidokav1.UpdateProjectRequest]) (*connect.Response[jidokav1.UpdateProjectResponse], error) {
	s := a.server
	if err := s.updateProject(ctx, request.Msg.Project, request.Msg.UpdateMask.GetPaths()); err != nil {
		return nil, apiError(err)
	}
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.UpdateProjectResponse{Setup: setup}), nil
}

func (s *Server) updateProject(ctx context.Context, given *jidokav1.Project, settings []string) error {
	repository := given.GetRepository()
	var next config.Project
	if err := changeSettings(&next, given, settings); err != nil {
		return err
	}
	// A reload checks config.yaml against what is set here, so neither runs
	// during the other.
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	projects, err := s.projects(ctx)
	if err != nil {
		return err
	}
	if project, _ := projects.Of(repository); project.Listed {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this repository is listed in config.yaml; set %s under projects there", strings.Join(settings, ", ")))
	}
	if home, connected := projects.Of(next.Home); connected {
		given.Home = home.Repo
	}
	change := func(project *config.Project) error { return changeSettings(project, given, settings) }
	check := func(changed []factory.Project) error {
		if next.Home == "" {
			return nil
		}
		if err := projectsOf(s.state().config, changed).CheckHomes(); err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil
	}
	found, err := s.factoryStore.UpdateProject(ctx, repository, change, check)
	if err == nil && !found {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	return err
}

// projectSettings has each setting of a project that the web app changes, by
// its name in the contract and in config.yaml.
var projectSettings = map[string]func(project *config.Project, given *jidokav1.Project) error{
	"max_running_jobs": func(project *config.Project, given *jidokav1.Project) error {
		project.MaxRunningJobs = nil
		if given.MaxRunningJobs == nil {
			return nil
		}
		limit := int(given.GetMaxRunningJobs())
		if limit < 1 {
			return invalidArgument("max_running_jobs must be at least 1, or unset for no cap")
		}
		project.MaxRunningJobs = &limit
		return nil
	},
	"home": func(project *config.Project, given *jidokav1.Project) error {
		project.Home = ""
		if given.Home == "" {
			return nil
		}
		home, err := forge.ParseRepo(given.Home)
		if err != nil {
			return invalidArgument("%q is not a repository name like owner/name", given.Home)
		}
		project.Home = home.String()
		return nil
	},
	"auto_merge": func(project *config.Project, given *jidokav1.Project) error {
		project.AutoMerge = given.AutoMerge
		return nil
	},
	"daily_budget": func(project *config.Project, given *jidokav1.Project) (err error) {
		project.DailyBudget, err = budgetFromAPI("daily_budget", given.DailyBudget)
		return err
	},
}

func changeSettings(project *config.Project, given *jidokav1.Project, settings []string) error {
	if given == nil || len(settings) == 0 {
		return invalidArgument("give the project, and name each setting to change in update_mask")
	}
	for _, setting := range settings {
		change, ok := projectSettings[setting]
		if !ok {
			return invalidArgument("update_mask names %q, which is not a setting of a project", setting)
		}
		if err := change(project, given); err != nil {
			return err
		}
	}
	return nil
}

func capToAPI(limit *int) *int32 {
	if limit == nil {
		return nil
	}
	return new(int32(*limit))
}
