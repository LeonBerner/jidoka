package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// config.yaml and the factory files stay the source of truth, so every call
// reads, except the ones that connect and disconnect a repository.
type setupAPI struct{ server *Server }

func (a setupAPI) GetSetup(ctx context.Context, request *connect.Request[jidokav1.GetSetupRequest]) (*connect.Response[jidokav1.GetSetupResponse], error) {
	setup, err := a.server.setup(ctx, request.Msg.Refresh)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.GetSetupResponse{Setup: setup}), nil
}

func (a setupAPI) AddProject(ctx context.Context, request *connect.Request[jidokav1.AddProjectRequest]) (*connect.Response[jidokav1.AddProjectResponse], error) {
	s := a.server
	ref, err := forge.ParseRepo(request.Msg.Repository)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not a repository name like owner/name", request.Msg.Repository))
	}
	if _, err := s.state().forges.For(ref); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	repository := ref.String()
	app := s.state().app
	if err := s.projectReachable(ctx, app, repository, true); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.permissionsReadable(ctx, ref); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	caller, _ := principalFromContext(ctx)
	if err := s.factoryStore.AddProject(ctx, repository, caller.Name); err != nil {
		return nil, apiError(err)
	}
	if app != nil {
		s.githubCache.invalidateAccess(repository)
	} else {
		s.githubCache.invalidateRepo(repository)
	}
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.AddProjectResponse{Setup: setup}), nil
}

var errConfigProject = errors.New("this repository is listed in config.yaml; remove it there")

var errConfigProjectCap = errors.New("this repository is listed in config.yaml; set its cap under projects there")

func (a setupAPI) SetProjectCap(ctx context.Context, request *connect.Request[jidokav1.SetProjectCapRequest]) (*connect.Response[jidokav1.SetProjectCapResponse], error) {
	s := a.server
	repository := request.Msg.Repository
	var limit *int
	if request.Msg.MaxRunningJobs != nil {
		value := int(request.Msg.GetMaxRunningJobs())
		if value < 1 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("max_running_jobs must be at least 1, or unset for no cap"))
		}
		limit = &value
	}
	if slices.ContainsFunc(s.intake.ConfigRepositories(), func(listed string) bool { return strings.EqualFold(listed, repository) }) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errConfigProjectCap)
	}
	found, err := s.factoryStore.SetProjectCap(ctx, repository, limit)
	if err != nil {
		return nil, apiError(err)
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.SetProjectCapResponse{Setup: setup}), nil
}

func (a setupAPI) SetProjectHome(ctx context.Context, request *connect.Request[jidokav1.SetProjectHomeRequest]) (*connect.Response[jidokav1.SetProjectHomeResponse], error) {
	s := a.server
	repository := request.Msg.Repository
	found, err := s.setProjectHome(ctx, repository, request.Msg.Home)
	if err != nil {
		return nil, apiError(err)
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.SetProjectHomeResponse{Setup: setup}), nil
}

func (a setupAPI) SetProjectAutoMerge(ctx context.Context, request *connect.Request[jidokav1.SetProjectAutoMergeRequest]) (*connect.Response[jidokav1.SetProjectAutoMergeResponse], error) {
	s := a.server
	repository := request.Msg.Repository
	if slices.ContainsFunc(s.intake.ConfigRepositories(), func(listed string) bool { return strings.EqualFold(listed, repository) }) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errConfigProjectAutoMerge)
	}
	found, err := s.factoryStore.SetProjectAutoMerge(ctx, repository, request.Msg.AutoMerge)
	if err != nil {
		return nil, apiError(err)
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.SetProjectAutoMergeResponse{Setup: setup}), nil
}

func (a setupAPI) RemoveProject(ctx context.Context, request *connect.Request[jidokav1.RemoveProjectRequest]) (*connect.Response[jidokav1.RemoveProjectResponse], error) {
	s := a.server
	repository := request.Msg.Repository
	if slices.ContainsFunc(s.intake.ConfigRepositories(), func(listed string) bool { return strings.EqualFold(listed, repository) }) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errConfigProject)
	}
	removed, err := s.factoryStore.RemoveProject(ctx, repository, func(left []factory.Project) error {
		homes, _ := projectHomes(s.state().config, left)
		if users := homeUsers(homes, repository); len(users) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s is the home repository of %s; change that first", repository, strings.Join(users, ", ")))
		}
		return nil
	})
	if err != nil {
		return nil, apiError(err)
	}
	if !removed {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	s.githubCache.invalidateRepo(repository)
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.RemoveProjectResponse{Setup: setup}), nil
}

func (a setupAPI) ListRepositories(ctx context.Context, _ *connect.Request[jidokav1.ListRepositoriesRequest]) (*connect.Response[jidokav1.ListRepositoriesResponse], error) {
	repositories, err := a.server.intake.Connected(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	readable, err := a.server.readable(ctx, repositories)
	if err != nil {
		return nil, apiError(err)
	}
	repositories = slices.DeleteFunc(repositories, func(repo string) bool { return !readable.Has(repo) })
	return connect.NewResponse(&jidokav1.ListRepositoriesResponse{Repositories: repositories}), nil
}

func watchedGitHubIssueRepos(cfg config.Config) []string {
	if len(cfg.GitHubIssues.Repositories) > 0 {
		return slices.Clone(cfg.GitHubIssues.Repositories)
	}
	return slices.Clone(cfg.GitHub.Repositories)
}

func (a setupAPI) GetGitHubSettings(ctx context.Context, request *connect.Request[jidokav1.GetGitHubSettingsRequest]) (*connect.Response[jidokav1.GetGitHubSettingsResponse], error) {
	s, refresh := a.server, request.Msg.Refresh
	st := s.state()
	ghIssues := st.config.GitHubIssues
	issues := &jidokav1.GitHubIssuesSettings{
		Enabled: st.githubIssues != nil,
		Docs:    docs + "github-issues.md#set-it-up",
	}
	if issues.Enabled {
		issues.Label = ghIssues.EffectiveLabel()
		issues.InProgressLabel = ghIssues.InProgressLabel
		issues.AllowedApps = slices.Clone(ghIssues.AllowedApps)
		issues.Repositories = watchedGitHubIssueRepos(st.config)
		issues.Pipeline = ghIssues.EffectivePipeline()
		if issues.Pipeline == "" {
			issues.Pipeline = st.config.Server.EffectiveDefaultPipeline()
		}
		issues.PollInterval = durationpb.New(ghIssues.PollInterval())
		issues.MaxJobsPerHour = int32(ghIssues.EffectiveMaxJobsPerHour())
	}
	response := &jidokav1.GetGitHubSettingsResponse{
		Handle: st.config.GitHub.Handle,
		Issues: issues,
	}
	if st.config.GitHub.App != nil || st.app != nil {
		response.App = &jidokav1.GitHubApp{}
		if st.config.GitHub.App != nil {
			response.App.Id = st.config.GitHub.App.ID
		}
		if st.app != nil {
			if identity, err := s.appIdentity(ctx, st.app, refresh); err != nil {
				response.App.Error = err.Error()
			} else {
				response.App.Name, response.App.InstallUrl = identity.Name, identity.InstallURL()
			}
		}
	}
	projects, err := s.projects(ctx, refresh)
	if err != nil {
		return nil, apiError(err)
	}
	response.Repositories = make([]*jidokav1.RepositoryAccess, len(projects))
	var wait sync.WaitGroup
	for index, project := range projects {
		response.Repositories[index] = &jidokav1.RepositoryAccess{Repository: project.Repository, Problem: project.Problem}
		if project.Problem != "" {
			continue
		}
		wait.Go(func() {
			response.Repositories[index] = s.repositoryAccess(ctx, project.Repository, project.AutoMerge, refresh)
		})
	}
	wait.Wait()
	return connect.NewResponse(response), nil
}

// permissionsReadable says why Jidoka cannot tell what people may do on a
// repository outside GitHub, where the bot needs to see some teams first. It
// asks about the bot itself, who may write there, as the people it will ask
// about may.
func (s *Server) permissionsReadable(ctx context.Context, ref forge.RepoRef) error {
	if ref.Host == forge.GitHubHost {
		return nil
	}
	st := s.state()
	host, err := st.forges.For(ref)
	if err != nil {
		return err
	}
	for _, entry := range st.config.Forges {
		if entry.Host != ref.Host {
			continue
		}
		account, err := host.Account(ctx, entry.Handle)
		if err != nil {
			return err
		}
		_, err = host.Permission(ctx, ref, account)
		return err
	}
	return nil
}

func (s *Server) repositoryAccess(ctx context.Context, repository string, autoMerge, refresh bool) *jidokav1.RepositoryAccess {
	view := &jidokav1.RepositoryAccess{Repository: repository}
	access, err := s.repoAccess(ctx, repository, refresh)
	if err != nil {
		name := "its forge"
		if ref, parseErr := forge.ParseRepo(repository); parseErr == nil {
			name = ref.ForgeName()
		}
		view.Problem = "Jidoka could not read this repository from " + name + ": " + err.Error()
		return view
	}
	view.DefaultBranch, view.Protected, view.Admin = access.DefaultBranch, access.Protected, access.Admin
	if !access.Protected {
		warning := access.DefaultBranch + " has no branch protection, so nothing requires checks or a review before a pull request merges."
		if autoMerge {
			warning = access.DefaultBranch + " has no branch protection, and auto-merge is on, so a job can merge its own pull request with no checks."
		}
		view.Warnings = append(view.Warnings, warning)
	}
	if ref, err := forge.ParseRepo(repository); err == nil {
		if err := s.permissionsReadable(ctx, ref); err != nil {
			view.Warnings = append(view.Warnings, "Jidoka "+err.Error()+".")
		}
	}
	if access.Admin {
		view.Warnings = append(view.Warnings, "The login is an admin here, so it can get around branch protection. Use a login with write access only.")
	}
	return view
}

func (a setupAPI) GetLinearSettings(context.Context, *connect.Request[jidokav1.GetLinearSettingsRequest]) (*connect.Response[jidokav1.GetLinearSettingsResponse], error) {
	st := a.server.state()
	linear := st.config.Linear
	response := &jidokav1.GetLinearSettingsResponse{
		Enabled:       st.linear != nil,
		CredentialEnv: []string{config.LinearClientIDEnv, config.LinearClientSecretEnv},
		Renews:        true,
		Docs:          docs + "linear.md#set-it-up",
	}
	if response.Enabled && !linear.UsesClientCredentials() {
		response.CredentialEnv = []string{config.LinearTokenEnv}
		response.Renews = false
	}
	if response.Enabled {
		response.AppUserId = linear.AppUserID
		response.AllowedUsers = slices.Clone(linear.AllowedUsers)
		response.Pipeline = linear.EffectivePipeline()
		if response.Pipeline == "" {
			response.Pipeline = st.config.Server.EffectiveDefaultPipeline()
		}
		for project, repository := range linear.Projects {
			response.Projects = append(response.Projects, &jidokav1.LinearProjectRoute{Project: project, Repository: repository})
		}
		sort.Slice(response.Projects, func(a, b int) bool { return response.Projects[a].Project < response.Projects[b].Project })
		for team, repository := range linear.Teams {
			response.Teams = append(response.Teams, &jidokav1.LinearTeamRoute{Team: team, Repository: repository})
		}
		sort.Slice(response.Teams, func(a, b int) bool { return response.Teams[a].Team < response.Teams[b].Team })
		response.PollInterval = durationpb.New(time.Duration(linear.Poll))
		response.MaxJobsPerHour = int32(linear.MaxJobsPerHour)
	}
	return connect.NewResponse(response), nil
}
