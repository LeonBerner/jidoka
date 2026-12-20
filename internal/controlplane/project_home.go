package controlplane

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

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

// projectHome is the home repository of repository's project now, or empty when
// it has none.
func (s *Server) projectHome(ctx context.Context, repository string) (string, error) {
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return "", err
	}
	homes, _ := projectHomes(s.state().config, added)
	for project, home := range homes {
		if strings.EqualFold(project, repository) {
			return home, nil
		}
	}
	return "", nil
}

// homeProjects are the projects whose home repository is repository now, in
// order: the ones a run in repository may read.
func (s *Server) homeProjects(ctx context.Context, repository string) ([]string, error) {
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return nil, err
	}
	homes, _ := projectHomes(s.state().config, added)
	return homeUsers(homes, repository), nil
}

// homeWarningTimeout bounds asking the forges which repositories are private.
const homeWarningTimeout = 20 * time.Second

// homeWarnings says which public projects have a private home repository, or a
// private project in the same home. It warns because an agent that reads one
// may quote it in a pull request that everyone can read. A job in a project
// reads its home, and a linked job of work planned in the home reads the home's
// other projects. A
// forge that gives no answer leaves a warning too, so silence means the pairs
// are fine.
func (s *Server) homeWarnings(ctx context.Context) []string {
	if s.factoryStore == nil {
		return nil
	}
	ctx, done := context.WithTimeout(ctx, homeWarningTimeout)
	defer done()
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return []string{"Jidoka could not look up the projects' home repositories: " + err.Error()}
	}
	homes, _ := projectHomes(s.state().config, added)
	type answer struct {
		private bool
		err     error
	}
	asked := map[string]answer{}
	private := func(repository string) (bool, error) {
		found, ok := asked[repository]
		if !ok {
			access, err := s.repoAccess(ctx, repository, false)
			found = answer{access.Private, err}
			asked[repository] = found
		}
		return found.private, found.err
	}
	var warnings []string
	for _, project := range slices.Sorted(maps.Keys(homes)) {
		home := homes[project]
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
		for _, other := range homeUsers(homes, home) {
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
