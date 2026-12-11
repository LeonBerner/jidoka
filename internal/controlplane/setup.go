package controlplane

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/githubapp"
)

// githubApp is what the setup page asks of the GitHub App.
type githubApp interface {
	Identity(ctx context.Context) (githubapp.Identity, error)
	Installed(ctx context.Context, repository string) error
}

// docs is where the setup page sends people to read more.
const docs = "https://github.com/LeonBerner/jidoka/blob/main/docs/"

// hasGitHubToken reports whether the control plane process has a fallback
// GitHub token (GH_TOKEN or GITHUB_TOKEN) in its environment.
func hasGitHubToken() bool {
	return strings.TrimSpace(os.Getenv(config.GitHubTokenEnv)) != "" || strings.TrimSpace(os.Getenv("GITHUB_TOKEN")) != ""
}

func (s *Server) setup(ctx context.Context, refresh bool) (*jidokav1.Setup, error) {
	st := s.state()
	setup := &jidokav1.Setup{}
	github := &jidokav1.SetupCheck{Name: "GitHub", Required: true}
	switch {
	case st.app == nil && !hasGitHubToken():
		github.Ok = false
		github.Detail = "Neither a GitHub App nor GH_TOKEN is configured."
		github.Fix = "Configure github.app in config.yaml, or set GH_TOKEN in the control plane and runner environments."
		github.Link = docs + "github-app.md"
	case st.app == nil:
		github.Ok = true
		github.Detail = "No GitHub App is set, so runs use GH_TOKEN."
		github.Fix = "Set up a GitHub App so each run gets a short-lived token and commits as the app."
		github.Link = docs + "github-app.md"
	default:
		if identity, err := s.appIdentity(ctx, st.app, refresh); err != nil {
			github.Detail = "Jidoka cannot reach the GitHub App: " + err.Error()
			github.Fix = "Check github.app.id and the private key file in config.yaml."
		} else {
			github.Ok = true
			github.Detail = "Connected as " + identity.Name + "."
			setup.InstallUrl = identity.InstallURL()
		}
	}
	setup.Checks = append(setup.Checks, github)
	setup.Checks = append(setup.Checks, s.forgeChecks(ctx)...)

	runners, err := s.fleet.Runners(ctx)
	if err != nil {
		return setup, err
	}
	online := []string{}
	for _, runner := range fleet.Online(runners, s.now()) {
		online = append(online, runner.Name)
	}
	runnerCheck := &jidokav1.SetupCheck{Name: "Runner", Required: true, Ok: len(online) > 0}
	switch {
	case len(online) > 0:
		runnerCheck.Detail = fmt.Sprintf("%s online.", strings.Join(online, ", "))
	case len(runners) > 0:
		runnerCheck.Detail = "No runner has made contact in the last 90 seconds."
		runnerCheck.Fix = "Start one with jidoka runner start, and check it with jidoka runner check --repo <owner/name>."
	default:
		runnerCheck.Detail = "No runner has connected yet."
		runnerCheck.Fix = "Start one with jidoka runner start, and check it with jidoka runner check --repo <owner/name>."
	}
	setup.Checks = append(setup.Checks, runnerCheck)
	if check, ok := s.harnessCheck(st.factory, runners); ok {
		setup.Checks = append(setup.Checks, check)
	}

	setup.Projects, err = s.projects(ctx, refresh)
	if err != nil {
		return setup, err
	}
	projects := &jidokav1.SetupCheck{Name: "Projects", Required: true, Ok: len(setup.Projects) > 0}
	broken := 0
	for _, project := range setup.Projects {
		if project.Problem != "" {
			broken++
		}
	}
	switch {
	case len(setup.Projects) == 0:
		projects.Detail = "No repository is connected yet."
		projects.Fix = "Add one on the Projects page."
	case broken > 0:
		projects.Ok = false
		projects.Detail = fmt.Sprintf("The GitHub App cannot reach %d of %d repositories.", broken, len(setup.Projects))
		projects.Fix = "Install the app on them."
		projects.Link = setup.InstallUrl
	default:
		projects.Detail = fmt.Sprintf("%d connected.", len(setup.Projects))
	}
	setup.Checks = append(setup.Checks, projects)

	linear := &jidokav1.SetupCheck{Name: "Linear", Ok: st.linear != nil}
	if st.linear != nil {
		linear.Detail = "On. Issues assigned to the Jidoka app start jobs."
	} else {
		linear.Detail = "Off. This is optional."
		linear.Fix = "Set linear.projects or linear.teams in config.yaml, and the Linear app's LINEAR_CLIENT_ID and LINEAR_CLIENT_SECRET, to start jobs from Linear."
		linear.Link = docs + "linear.md#set-it-up"
	}
	setup.Checks = append(setup.Checks, linear)

	ghIssues := &jidokav1.SetupCheck{Name: "GitHub Issues", Ok: st.githubIssues != nil}
	if st.githubIssues != nil {
		label := st.config.GitHubIssues.EffectiveLabel()
		watched := watchedGitHubIssueRepos(st.config)
		repoWord := "repositories"
		if len(watched) == 1 {
			repoWord = "repository"
		}
		ghIssues.Detail = fmt.Sprintf("On. Open issues labeled %q in %d watched %s start jobs.", label, len(watched), repoWord)
	} else {
		ghIssues.Detail = "Off. This is optional."
		ghIssues.Fix = "Add a github_issues section to config.yaml with allowed_users to start jobs from labeled GitHub issues."
		ghIssues.Link = docs + "github-issues.md#set-it-up"
	}
	setup.Checks = append(setup.Checks, ghIssues)
	setup.Checks = append(setup.Checks, s.tracesCheck())

	if check, ok := factoryCheck(st.factory); ok {
		setup.Checks = append(setup.Checks, check)
		setup.FactoryUpdates = factoryUpdateMessages(st.factory.Updates)
	}

	setup.Ready = !slices.ContainsFunc(setup.Checks, func(check *jidokav1.SetupCheck) bool { return check.Required && !check.Ok })
	return setup, nil
}

// tracesCheck says whether each job is sent as an OpenTelemetry trace. A
// reload keeps telemetry.otlp_endpoint as the control plane started with it.
func (s *Server) tracesCheck() *jidokav1.SetupCheck {
	on := s.state().config.Telemetry.OTLPEndpoint != ""
	check := &jidokav1.SetupCheck{Name: "OpenTelemetry", Ok: on}
	if on {
		check.Detail = "On. Each job is sent to the collector as one trace."
	} else {
		check.Detail = "Off. This is optional."
		check.Fix = "Set telemetry.otlp_endpoint in config.yaml to an OTLP/HTTP collector and restart the control plane to send each job as one trace."
		check.Link = docs + "configuration.md#job-traces"
	}
	return check
}

// forgeChecks are one check for each configured Forgejo: whether its token
// signs in as its handle.
func (s *Server) forgeChecks(ctx context.Context) []*jidokav1.SetupCheck {
	st := s.state()
	checks := make([]*jidokav1.SetupCheck, len(st.config.Forges))
	var wait sync.WaitGroup
	for index, entry := range st.config.Forges {
		wait.Go(func() {
			check := &jidokav1.SetupCheck{Name: entry.Host, Required: true}
			host, err := st.forges.For(forge.RepoRef{Host: entry.Host})
			var identity forge.Identity
			if err == nil {
				identity, err = host.Identity(ctx)
			}
			if err != nil {
				check.Detail = "Jidoka cannot sign in to " + entry.Host + ": " + err.Error()
				check.Fix = "Check that " + entry.TokenEnv + " holds an access token of " + entry.Handle + ", and the forge's api_url and handle in config.yaml (forges, token_env)."
				check.Link = docs + "forgejo.md"
			} else {
				check.Ok = true
				check.Detail = "Connected to Forgejo as " + identity.Name + "."
			}
			checks[index] = check
		})
	}
	wait.Wait()
	return checks
}

// projects lists every connected repository, and asks the GitHub App, or the
// repository's own forge off GitHub, about each.
func (s *Server) projects(ctx context.Context, refresh bool) ([]*jidokav1.Project, error) {
	app := s.state().app
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return nil, err
	}
	views := []*jidokav1.Project{}
	listed := s.state().config.Projects
	for _, repository := range s.intake.ConfigRepositories() {
		views = append(views, &jidokav1.Project{Repository: repository, Source: jidokav1.ProjectSource_PROJECT_SOURCE_CONFIG, MaxRunningJobs: projectCap(listed[repository].MaxRunningJobs)})
	}
	for _, project := range added {
		if slices.ContainsFunc(views, func(view *jidokav1.Project) bool { return strings.EqualFold(view.Repository, project.Repo) }) {
			continue
		}
		views = append(views, &jidokav1.Project{Repository: project.Repo, Source: jidokav1.ProjectSource_PROJECT_SOURCE_APP, AddedBy: project.AddedBy, MaxRunningJobs: projectCap(project.MaxRunningJobs)})
	}
	var wait sync.WaitGroup
	for index := range views {
		wait.Go(func() {
			if err := s.projectReachable(ctx, app, views[index].Repository, refresh); err != nil {
				views[index].Problem = err.Error()
			}
		})
	}
	wait.Wait()
	return views, nil
}

// projectReachable says why Jidoka cannot work on a repository: on GitHub,
// when the GitHub App is not installed on it, and elsewhere, when its forge
// cannot read it.
func (s *Server) projectReachable(ctx context.Context, app githubApp, repository string, refresh bool) error {
	ref, err := forge.ParseRepo(repository)
	if err != nil {
		return err
	}
	if ref.Host == forge.GitHubHost {
		if app == nil {
			return nil
		}
		return s.appInstalled(ctx, app, repository, refresh)
	}
	if _, err := s.repoAccess(ctx, repository, refresh); err != nil {
		return fmt.Errorf("cannot read this repository on %s: %w", ref.Host, err)
	}
	return nil
}

// harnessCheck says whether an online runner has the harnesses each pipeline's
// agents need, its runs_on labels and its isolation. A runner that did not
// report harnesses, such as a Kubernetes runner, may have any of them. There is
// no check while no runner is online.
func (s *Server) harnessCheck(loaded *factory.Factory, runners []fleet.Runner) (*jidokav1.SetupCheck, bool) {
	online := fleet.Online(runners, s.now())
	if len(online) == 0 || loaded == nil {
		return nil, false
	}
	check := &jidokav1.SetupCheck{Name: "Agents", Ok: true, Detail: "Every pipeline can run on an online runner."}
	names := make([]string, 0, len(loaded.Pipelines))
	for name := range loaded.Pipelines {
		names = append(names, name)
	}
	sort.Strings(names)
	var stuck []string
	var missingHarness, missingLabel, missingIsolation bool
	for _, name := range names {
		pipeline := loaded.Pipelines[name]
		harnesses := loaded.Needs(pipeline)
		lacks := fleet.Lacking(online, fleet.Needs{Harnesses: harnesses, Labels: pipeline.RunsOn, Isolation: pipeline.Isolation})
		if lacks.Count() == 0 {
			continue
		}
		var parts []string
		if len(lacks.Harnesses) > 0 {
			missingHarness = true
			parts = append(parts, strings.Join(harnesses, " and "))
		}
		if len(lacks.Labels) > 0 {
			missingLabel = true
			word := "label"
			if len(pipeline.RunsOn) > 1 {
				word = "labels"
			}
			parts = append(parts, word+" "+strings.Join(pipeline.RunsOn, " and "))
		}
		if lacks.Isolation != runnerv1.IsolationNone {
			missingIsolation = true
			parts = append(parts, "isolation "+lacks.Isolation.String())
		}
		stuck = append(stuck, fmt.Sprintf("%s needs %s", name, strings.Join(parts, " and ")))
	}
	if len(stuck) > 0 {
		check.Ok = false
		check.Warning = true
		check.Detail = "No online runner can run these pipelines, so their jobs wait: " + strings.Join(stuck, "; ") + "."
		var fixes []string
		switch {
		case missingHarness && missingLabel:
			fixes = append(fixes, "Install the missing harness or add the missing labels in runner.yaml and restart the runner, or update the pipelines' agents and runs_on.")
		case missingLabel:
			fixes = append(fixes, "Add the missing labels in runner.yaml and restart the runner, or update the pipelines' runs_on.")
		case missingHarness:
			fixes = append(fixes, "Install the missing harness on a runner and restart it, or change the pipelines' agents.")
		}
		if missingIsolation {
			fixes = append(fixes, "Connect a runner with at least the isolation the pipelines need, or lower their isolation.")
		}
		check.Fix = strings.Join(fixes, " ")
		check.Link = docs + "runners.md"
	}
	return check, true
}

// factoryCheck reports shipped factory files that are out of date, edited
// against an older shipped version, or missing.
func factoryCheck(loaded *factory.Factory) (*jidokav1.SetupCheck, bool) {
	if loaded == nil || len(loaded.Updates) == 0 {
		return nil, false
	}
	names := make([]string, len(loaded.Updates))
	for i, update := range loaded.Updates {
		switch update.Status {
		case factory.FileEdited:
			names[i] = update.Path + " (edited)"
		case factory.FileMissing:
			names[i] = update.Path + " (missing)"
		default:
			names[i] = update.Path
		}
	}
	noun := fmt.Sprintf("%d factory files are", len(names))
	if len(names) == 1 {
		noun = "1 factory file is"
	}
	return &jidokav1.SetupCheck{
		Name:    "Factory",
		Ok:      false,
		Warning: true,
		Detail:  fmt.Sprintf("%s out of date: %s.", noun, strings.Join(names, ", ")),
		Fix:     "Run jidoka factory upgrade, then jidoka reload.",
	}, true
}
