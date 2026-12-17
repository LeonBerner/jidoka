package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

var errConfigProjectHome = errors.New("this repository is listed in config.yaml; set its home under projects there")

// projectHomes gives the home repository of each project that has one, and the
// names of all projects. As with caps, config.yaml decides for the
// repositories it lists, and added, from Settings, for the others.
func projectHomes(cfg config.Config, added []factory.Project) (homes map[string]string, projects []string) {
	homes = map[string]string{}
	for repository, project := range cfg.Projects {
		if project.Home != "" {
			homes[repository] = project.Home
		}
	}
	listed := cfg.Repositories()
	projects = slices.Clone(listed)
	for _, project := range added {
		if slices.ContainsFunc(listed, func(repository string) bool { return strings.EqualFold(repository, project.Repo) }) {
			continue
		}
		projects = append(projects, project.Repo)
		if project.Home != "" {
			homes[project.Repo] = project.Home
		}
	}
	return homes, projects
}

// checkAddedHomes checks cfg against the projects added in the web app, whose
// home repository can be one cfg lists. LoadConfig cannot see them.
func checkAddedHomes(ctx context.Context, cfg config.Config, store *factory.Store) error {
	if store == nil {
		return nil
	}
	added, err := store.Projects(ctx)
	if err != nil {
		return err
	}
	if err := config.CheckHomes(projectHomes(cfg, added)); err != nil {
		return fmt.Errorf("config.yaml does not fit the home repositories set in Settings: %w", err)
	}
	return nil
}

// homeUsers lists the projects whose home repository is repository, in order.
func homeUsers(homes map[string]string, repository string) []string {
	var users []string
	for project, home := range homes {
		if strings.EqualFold(home, repository) {
			users = append(users, project)
		}
	}
	slices.Sort(users)
	return users
}

// setProjectHome sets the home repository of a project added in the web app,
// or clears it when name is empty. It reports whether there is such a project.
func (s *Server) setProjectHome(ctx context.Context, repository, name string) (bool, error) {
	// A reload checks config.yaml against what is set here, so neither runs
	// during the other.
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	if slices.ContainsFunc(s.intake.ConfigRepositories(), func(listed string) bool { return strings.EqualFold(listed, repository) }) {
		return false, connect.NewError(connect.CodeFailedPrecondition, errConfigProjectHome)
	}
	if name == "" {
		return s.factoryStore.SetProjectHome(ctx, repository, "", func([]factory.Project) error { return nil })
	}
	ref, err := forge.ParseRepo(name)
	if err != nil {
		return false, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not a repository name like owner/name", name))
	}
	home := ref.String()
	connected, err := s.intake.Connected(ctx)
	if err != nil {
		return false, err
	}
	if index := slices.IndexFunc(connected, func(project string) bool { return strings.EqualFold(project, home) }); index >= 0 {
		home = connected[index]
	}
	return s.factoryStore.SetProjectHome(ctx, repository, home, func(next []factory.Project) error {
		if err := config.CheckHomes(projectHomes(s.state().config, next)); err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil
	})
}
