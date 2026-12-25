package controlplane

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

type connectedProjects struct {
	current      *current
	factoryStore *factory.Store
	lookups      *forgeLookups
}

func (p connectedProjects) projects(ctx context.Context) (factory.Projects, error) {
	return p.current.Settings().AllProjects(ctx, p.factoryStore)
}

func (a setupAPI) UpdateProject(ctx context.Context, request *connect.Request[jidokav1.UpdateProjectRequest]) (*connect.Response[jidokav1.UpdateProjectResponse], error) {
	if err := a.updateProject(ctx, request.Msg.Project, request.Msg.UpdateMask.GetPaths()); err != nil {
		return nil, apicall.Error(err)
	}
	setup, err := a.setup(ctx, false)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.UpdateProjectResponse{Setup: setup}), nil
}

func (a setupAPI) updateProject(ctx context.Context, given *jidokav1.Project, settings []string) error {
	repository := given.GetRepository()
	var next factory.ProjectSettings
	if err := changeSettings(&next, given, settings); err != nil {
		return err
	}
	// A reload checks config.yaml against what is set here, so neither runs
	// during the other.
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	projects, err := a.projects(ctx)
	if err != nil {
		return err
	}
	if project, _ := projects.Of(repository); project.Listed {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this repository is listed in config.yaml; set %s under projects there", strings.Join(settings, ", ")))
	}
	if home, connected := projects.Of(next.Home); connected {
		given.Home = home.Repo
	}
	change := func(project *factory.ProjectSettings) error { return changeSettings(project, given, settings) }
	check := func(changed []factory.Project) error {
		if next.Home == "" {
			return nil
		}
		if err := a.current.Settings().Projects.With(changed).CheckHomes(); err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil
	}
	found, err := a.factoryStore.UpdateProject(ctx, repository, change, check)
	if err == nil && !found {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	return err
}

// projectSettings has each setting of a project that the web app changes, by
// its name in the contract and in config.yaml.
var projectSettings = map[string]func(project *factory.ProjectSettings, given *jidokav1.Project) error{
	"max_running_jobs": func(project *factory.ProjectSettings, given *jidokav1.Project) error {
		project.MaxRunningJobs = nil
		if given.MaxRunningJobs == nil {
			return nil
		}
		limit := int(given.GetMaxRunningJobs())
		if limit < 1 {
			return apicall.Invalid("max_running_jobs must be at least 1, or unset for no cap")
		}
		project.MaxRunningJobs = &limit
		return nil
	},
	"home": func(project *factory.ProjectSettings, given *jidokav1.Project) error {
		project.Home = ""
		if given.Home == "" {
			return nil
		}
		home, err := forge.ParseRepo(given.Home)
		if err != nil {
			return apicall.Invalid("%q is not a repository name like owner/name", given.Home)
		}
		project.Home = home.String()
		return nil
	},
	"auto_merge": func(project *factory.ProjectSettings, given *jidokav1.Project) error {
		project.AutoMerge = given.AutoMerge
		return nil
	},
	"daily_budget": func(project *factory.ProjectSettings, given *jidokav1.Project) (err error) {
		project.DailyBudget, err = budgetFromAPI("daily_budget", given.DailyBudget)
		return err
	},
}

func changeSettings(project *factory.ProjectSettings, given *jidokav1.Project, settings []string) error {
	if given == nil || len(settings) == 0 {
		return apicall.Invalid("give the project, and name each setting to change in update_mask")
	}
	for _, setting := range settings {
		change, ok := projectSettings[setting]
		if !ok {
			return apicall.Invalid("update_mask names %q, which is not a setting of a project", setting)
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
