package controlplane_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const githubAnswerLasts = 30 * time.Second

func getSetup(t *testing.T, p *planetest.Plane, refresh bool) *jidokav1.Setup {
	t.Helper()
	return planetest.Must(t, p.Operator.Setup.GetSetup, &jidokav1.GetSetupRequest{Refresh: refresh}).Setup
}

func add(t *testing.T, p *planetest.Plane, repository string) (*jidokav1.Setup, error) {
	t.Helper()
	return setupOf(planetest.Call(t, p.Operator.Setup.AddProject, &jidokav1.AddProjectRequest{Repository: repository}))
}

func remove(t *testing.T, p *planetest.Plane, repository string) (*jidokav1.Setup, error) {
	t.Helper()
	return setupOf(planetest.Call(t, p.Operator.Setup.RemoveProject, &jidokav1.RemoveProjectRequest{Repository: repository}))
}

func check(setup *jidokav1.Setup, name string) *jidokav1.SetupCheck {
	for _, check := range setup.Checks {
		if check.Name == name {
			return check
		}
	}
	return &jidokav1.SetupCheck{}
}

func withApp(app *config.GitHubApp, repositories ...string) func(*config.Config) {
	return func(settings *config.Config) {
		settings.GitHub.App, settings.GitHub.Repositories, settings.Projects = app, repositories, nil
	}
}

func startWithApp(t *testing.T, installed, connected []string) (*planetest.Plane, *planetest.GitHubAPI) {
	t.Helper()
	github := planetest.NewGitHubAPI(t)
	return planetest.Start(t, planetest.Options{GitHubAPI: github, Config: withApp(github.App(t, installed...), connected...)}), github
}

func looks(github *planetest.GitHubAPI, want map[string]int) (map[string]int, bool) {
	got, same := map[string]int{}, true
	for repository, count := range want {
		got[repository] = github.Looks(repository)
		same = same && got[repository] == count
	}
	return got, same
}

func TestSetupListsWhatIsMissingUntilEveryRequiredCheckPasses(t *testing.T) {
	p, _ := startWithApp(t, []string{"owner/repo"}, nil)
	setup := getSetup(t, p, false)
	if setup.Ready || !check(setup, "GitHub").Ok || check(setup, "Runner").Ok || check(setup, "Projects").Ok || check(setup, "Linear").Required {
		t.Fatalf("setup = %+v", setup)
	}
	if setup.InstallUrl != "https://github.com/apps/jidokaagent/installations/new" || !strings.Contains(check(setup, "GitHub").Detail, "jidokaagent[bot]") {
		t.Fatalf("setup = %+v", setup)
	}
	isOnline(t, p.NewRunner(t, "vm"), laptop())
	added, err := add(t, p, "https://github.com/owner/repo/")
	if err != nil || !added.Ready || len(added.Projects) != 1 {
		t.Fatalf("setup = %v, err = %v", added, err)
	}
	if project := added.Projects[0]; project.Repository != "owner/repo" || project.Source != jidokav1.ProjectSource_PROJECT_SOURCE_APP || project.AddedBy != planetest.OperatorName || project.Problem != "" {
		t.Fatalf("project = %v", project)
	}
	if listed := planetest.Must(t, p.Operator.Setup.ListRepositories, &jidokav1.ListRepositoriesRequest{}); !slices.Contains(listed.Repositories, "owner/repo") {
		t.Fatalf("repositories = %v", listed.Repositories)
	}
	removed, err := remove(t, p, "owner/repo")
	if err != nil || removed.Ready || len(removed.Projects) != 0 {
		t.Fatalf("setup = %v, err = %v", removed, err)
	}
}

func TestAddingAProjectNeedsARealNameAndTheAppInstalled(t *testing.T) {
	p, _ := startWithApp(t, nil, nil)
	for _, repo := range []string{"not a repo", "owner/", "owner/missing", "codeberg.org/owner/repo"} {
		if _, err := add(t, p, repo); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%q: err = %v, want invalid_argument", repo, err)
		}
	}
	if projects := getSetup(t, p, false).Projects; len(projects) != 0 {
		t.Fatalf("projects = %+v", projects)
	}
}

func TestAddingAProjectStoresItsOwnerAndName(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: lists(nil, nil)})
	for _, repo := range []string{"https://github.com/owner/one.git", "github.com/owner/two"} {
		if _, err := add(t, p, repo); err != nil {
			t.Fatalf("%q: %v", repo, err)
		}
	}
	projects := getSetup(t, p, false).Projects
	if len(projects) != 2 || projects[0].Repository != "owner/one" || projects[1].Repository != "owner/two" {
		t.Fatalf("projects = %+v", projects)
	}
}

func TestSetupFlagsConfigReposTheAppCannotReach(t *testing.T) {
	p, _ := startWithApp(t, nil, []string{"owner/repo"})
	setup := getSetup(t, p, false)
	projects := check(setup, "Projects")
	if projects.Ok || setup.Projects[0].Source != jidokav1.ProjectSource_PROJECT_SOURCE_CONFIG || !strings.Contains(setup.Projects[0].Problem, "not installed") || setup.InstallUrl == "" || projects.Link != setup.InstallUrl {
		t.Fatalf("setup = %+v", setup)
	}
	if _, err := remove(t, p, "owner/repo"); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("removing a config repo: err = %v, want failed_precondition", err)
	}
	if _, err := remove(t, p, "owner/other"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("removing an unknown repo: err = %v, want not_found", err)
	}
}

func TestSetupSaysWhenTheAppIsBrokenOrMissing(t *testing.T) {
	broken, github := startWithApp(t, nil, []string{"owner/repo"})
	isOnline(t, broken.NewRunner(t, "vm"), laptop())
	github.RefuseApp("bad JWT")
	if setup := getSetup(t, broken, false); check(setup, "GitHub").Ok || !strings.Contains(check(setup, "GitHub").Detail, "bad JWT") {
		t.Fatalf("setup = %+v", setup)
	}

	p := broken.Beside(t, planetest.Options{})
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	setup := getSetup(t, p, false)
	gh := check(setup, "GitHub")
	if setup.Ready || gh.Ok || !gh.Required || !strings.Contains(gh.Detail, "GH_TOKEN") || !strings.Contains(gh.Fix, "github.app") || gh.Link == "" {
		t.Fatalf("missing github credentials: setup = %+v, gh = %+v", setup, gh)
	}

	t.Setenv("GH_TOKEN", "ghp_testtoken")
	setup = getSetup(t, p, false)
	gh = check(setup, "GitHub")
	if !setup.Ready || !gh.Ok || !strings.Contains(gh.Detail, "GH_TOKEN") || gh.Link == "" {
		t.Fatalf("GH_TOKEN fallback: setup = %+v, gh = %+v", setup, gh)
	}

	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "ghp_fallback")
	setup = getSetup(t, p, false)
	if !setup.Ready || !check(setup, "GitHub").Ok {
		t.Fatalf("GITHUB_TOKEN fallback: setup = %+v", setup)
	}
}

func TestSetupRunnerCheckIncludesRepoFlagHint(t *testing.T) {
	clock := planetest.NewClock(time.Now().UTC())
	p := planetest.Start(t, planetest.Options{Clock: clock})
	const hint = "jidoka runner check --repo <owner/name>"
	if rc := check(getSetup(t, p, false), "Runner"); rc.Ok || !strings.Contains(rc.Fix, hint) {
		t.Fatalf("no runners: runner check = %+v", rc)
	}
	isOnline(t, p.NewRunner(t, "vm"), laptop())
	if rc := check(getSetup(t, p, false), "Runner"); !rc.Ok {
		t.Fatalf("an online runner: runner check = %+v", rc)
	}
	clock.Advance(2 * fleet.OnlineWindow)
	if rc := check(getSetup(t, p, false), "Runner"); rc.Ok || !strings.Contains(rc.Fix, hint) {
		t.Fatalf("offline runner: runner check = %+v", rc)
	}
}

func TestSetupFlagsAPipelineNoOnlineRunnerCanRun(t *testing.T) {
	agents := func(pipelines ...factory.Pipeline) *factory.Factory {
		loaded := planetest.Pipelines(append(pipelines, factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement"}, {Name: "review", Run: "jidoka agent review"}}})...)
		loaded.Agents = map[string]contract.Agent{"implement": {Name: "implement", AgentOptions: contract.AgentOptions{Harness: "claude"}}, "review": {Name: "review", AgentOptions: contract.AgentOptions{Harness: "agy"}}}
		return loaded
	}
	p := planetest.Start(t, planetest.Options{Factory: agents()})
	if found := check(getSetup(t, p, false), "Agents"); found.Name != "" {
		t.Fatalf("an agents check with no runner online: %+v", found)
	}
	vm := p.NewRunner(t, "vm")
	unprobed := laptop()
	unprobed.Probed = false

	isOnline(t, vm, laptop("claude"))
	if found := check(getSetup(t, p, false), "Agents"); found.Ok || found.Required || !found.Warning || !strings.Contains(found.Detail, "default needs agy and claude") || !strings.Contains(found.Fix, "Install the missing harness") || strings.Contains(found.Fix, "runner.yaml") {
		t.Fatalf("agents = %+v", found)
	}
	isOnline(t, vm, laptop("agy", "claude"))
	if found := check(getSetup(t, p, false), "Agents"); !found.Ok {
		t.Fatalf("agents = %+v", found)
	}
	isOnline(t, vm, laptop())
	if found := check(getSetup(t, p, false), "Agents"); found.Ok {
		t.Fatalf("a probed runner with no agents passed: %+v", found)
	}
	isOnline(t, vm, unprobed)
	if found := check(getSetup(t, p, false), "Agents"); !found.Ok {
		t.Fatalf("agents = %+v", found)
	}

	p = p.Beside(t, planetest.Options{Factory: agents(factory.Pipeline{Name: "ios", RunsOn: []string{"macos"}, Steps: []runnerv1.Step{{Name: "build", Run: "xcodebuild"}}})})
	if found := check(getSetup(t, p, false), "Agents"); found.Ok || !strings.Contains(found.Detail, "ios needs label macos") || !strings.Contains(found.Fix, "runner.yaml") || !strings.Contains(found.Fix, "runs_on") || strings.Contains(found.Fix, "harness") {
		t.Fatalf("agents (missing label only) = %+v", found)
	}
	isOnline(t, vm, laptop("claude"))
	if found := check(getSetup(t, p, false), "Agents"); found.Ok || !strings.Contains(found.Fix, "harness") || !strings.Contains(found.Fix, "runner.yaml") || !strings.Contains(found.Fix, "runs_on") {
		t.Fatalf("agents (missing harness and label) = %+v", found)
	}
	mac := laptop("agy", "claude")
	mac.Labels = []string{"macos"}
	isOnline(t, p.NewRunner(t, "mac-mini"), mac)
	if found := check(getSetup(t, p, false), "Agents"); !found.Ok {
		t.Fatalf("agents = %+v", found)
	}
}

func TestSetupAndPipelinesReportOutdatedFactoryFiles(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	t.Setenv("GH_TOKEN", "ghp_testtoken")
	isOnline(t, p.NewRunner(t, "vm"), laptop())
	setup := getSetup(t, p, false)
	if !setup.Ready || check(setup, "Factory").Name != "" || len(setup.FactoryUpdates) != 0 {
		t.Fatalf("setup = %+v", setup)
	}
	pipelines := func() []*jidokav1.FactoryUpdate {
		return planetest.Must(t, p.Operator.Pipelines.ListPipelines, &jidokav1.ListPipelinesRequest{}).FactoryUpdates
	}
	if updates := pipelines(); len(updates) != 0 {
		t.Fatalf("unexpected factory updates in pipelines: %v", updates)
	}

	outdated := planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	outdated.Updates = []factory.FileUpdate{
		{Path: "agents/publish.md", Status: factory.FileEdited},
		{Path: "scripts/publish.sh", Status: factory.FileOutdated},
		{Path: "scripts/revise.sh", Status: factory.FileMissing},
	}
	p = p.Beside(t, planetest.Options{Factory: outdated})
	setup = getSetup(t, p, false)
	factoryCheck := check(setup, "Factory")
	if !setup.Ready || factoryCheck.Ok || factoryCheck.Required || !factoryCheck.Warning {
		t.Fatalf("setup = %+v, factoryCheck = %+v", setup, factoryCheck)
	}
	for _, want := range []string{"3 factory files are out of date", "agents/publish.md (edited)", "scripts/publish.sh", "scripts/revise.sh (missing)"} {
		if !strings.Contains(factoryCheck.Detail, want) {
			t.Fatalf("detail = %q, want %q", factoryCheck.Detail, want)
		}
	}
	if !strings.Contains(factoryCheck.Fix, "jidoka factory upgrade") || !strings.Contains(factoryCheck.Fix, "jidoka reload") || strings.Contains(factoryCheck.Fix, "restart") {
		t.Fatalf("fix = %q", factoryCheck.Fix)
	}
	want := []*jidokav1.FactoryUpdate{
		{Path: "agents/publish.md", Status: jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_EDITED},
		{Path: "scripts/publish.sh", Status: jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_OUTDATED},
		{Path: "scripts/revise.sh", Status: jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_MISSING},
	}
	sameMessages(t, want, setup.FactoryUpdates)
	sameMessages(t, want, pipelines())
}

func TestSetupIncludesLinearProjectsHintAndGitHubIssuesCheck(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	t.Setenv("GH_TOKEN", "ghp_testtoken")
	isOnline(t, p.NewRunner(t, "vm"), laptop())

	setup := getSetup(t, p, false)
	if !setup.Ready {
		t.Fatalf("setup = %+v", setup)
	}
	linearCheck := check(setup, "Linear")
	if linearCheck.Ok || linearCheck.Required || !strings.Contains(linearCheck.Fix, "linear.projects") || !strings.Contains(linearCheck.Fix, "linear.teams") {
		t.Fatalf("linear check = %+v", linearCheck)
	}
	ghIssues := check(setup, "GitHub Issues")
	if ghIssues.Ok || ghIssues.Required || !strings.Contains(ghIssues.Detail, "Off") || !strings.Contains(ghIssues.Fix, "github_issues") || !strings.HasSuffix(ghIssues.Link, "/docs/github-issues.md#set-it-up") {
		t.Fatalf("github issues off check = %+v", ghIssues)
	}

	for _, test := range []struct {
		repositories []string
		issues       config.GitHubIssues
		label, count string
	}{
		{[]string{"owner/repo"}, config.GitHubIssues{}, `"jidoka"`, "1 watched repository"},
		{[]string{"owner/repo", "owner/docs"}, config.GitHubIssues{Label: "agent-work", Repositories: []string{"owner/repo", "owner/docs"}}, `"agent-work"`, "2 watched repositories"},
	} {
		watching := p.Beside(t, planetest.Options{Config: func(settings *config.Config) {
			settings.GitHub.Repositories, settings.GitHubIssues = test.repositories, &test.issues
		}})
		ghIssues := check(getSetup(t, watching, false), "GitHub Issues")
		if !ghIssues.Ok || ghIssues.Required || !strings.Contains(ghIssues.Detail, test.label) || !strings.Contains(ghIssues.Detail, test.count) {
			t.Fatalf("github issues on %v = %+v", test.repositories, ghIssues)
		}
	}
}

func TestSetupSaysWhetherJobsAreTraced(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if got := check(getSetup(t, p, false), "OpenTelemetry"); got.Ok || got.Required || got.Warning || !strings.Contains(got.Fix, "telemetry.otlp_endpoint") || !strings.HasSuffix(got.Link, "/docs/monitoring.md#turn-on-job-traces") {
		t.Errorf("with no endpoint, the check = %+v", got)
	}
	traced := p.Beside(t, planetest.Options{Config: func(settings *config.Config) { settings.Telemetry.OTLPEndpoint = "http://127.0.0.1:4318" }})
	if got := check(getSetup(t, traced, false), "OpenTelemetry"); !got.Ok || got.Fix != "" {
		t.Errorf("with an endpoint, the check = %+v", got)
	}
}

func TestSetupChecksInstallationsInParallel(t *testing.T) {
	repos := []string{"owner/one", "owner/two", "owner/three"}
	p, github := startWithApp(t, []string{"owner/one", "owner/three"}, repos)
	met := github.Meet(len(repos))
	setup := getSetup(t, p, false)
	if !met() {
		t.Fatal("Jidoka did not look at the installations at the same time")
	}
	if len(setup.Projects) != 3 {
		t.Fatalf("projects = %+v", setup.Projects)
	}
	for index, repository := range repos {
		project := setup.Projects[index]
		if missing := strings.Contains(project.Problem, "not installed"); project.Repository != repository || missing != (repository == "owner/two") || (!missing && project.Problem != "") {
			t.Fatalf("project %d = %+v", index, project)
		}
	}
}

func TestSetupCachesIdentityAndInstallationsUntilTTLAndRefresh(t *testing.T) {
	clock, github := planetest.NewClock(time.Now().UTC()), planetest.NewGitHubAPI(t)
	p := planetest.Start(t, planetest.Options{Clock: clock, GitHubAPI: github, Config: withApp(github.App(t, "owner/ok"), "owner/ok", "owner/missing")})
	github.RefuseApp("bad JWT")
	if setup := getSetup(t, p, true); check(setup, "GitHub").Ok {
		t.Fatalf("expected broken GitHub check: %+v", setup)
	}
	github.RefuseApp("")
	ok, missing := github.Looks("owner/ok"), github.Looks("owner/missing")

	for _, step := range []struct {
		name          string
		before        func()
		refresh       bool
		ok, missing   int
		missingIsGone bool
	}{
		{"at once after a refusal", func() {}, false, 0, 1, false},
		{"within the time of an answer", func() { clock.Advance(githubAnswerLasts / 2) }, false, 0, 2, false},
		{"at once after an install", func() { github.Install("owner/missing", true) }, false, 0, 3, true},
		{"again", func() {}, false, 0, 3, true},
		{"after a refresh", func() {}, true, 1, 4, true},
		{"after the time of an answer", func() { clock.Advance(githubAnswerLasts) }, false, 2, 5, true},
	} {
		step.before()
		setup := getSetup(t, p, step.refresh)
		if !check(setup, "GitHub").Ok || setup.Projects[0].Problem != "" || (setup.Projects[1].Problem == "") != step.missingIsGone {
			t.Fatalf("%s: setup = %+v", step.name, setup)
		}
		if got, same := looks(github, map[string]int{"owner/ok": ok + step.ok, "owner/missing": missing + step.missing}); !same {
			t.Fatalf("%s: looks = %v, want %d and %d more than %d and %d", step.name, got, step.ok, step.missing, ok, missing)
		}
	}
}

func TestProjectAddAndRemoveInvalidateGitHubCache(t *testing.T) {
	clock, github := planetest.NewClock(time.Now().UTC()), planetest.NewGitHubAPI(t)
	p := planetest.Start(t, planetest.Options{Clock: clock, GitHubAPI: github, Config: withApp(github.App(t, "owner/keep", "owner/temp"), "owner/keep")})
	looked := func(when string, want map[string]int) {
		t.Helper()
		if got, same := looks(github, want); !same {
			t.Fatalf("%s: looks = %v, want %v", when, got, want)
		}
	}

	getSetup(t, p, false)
	looked("at first", map[string]int{"owner/keep": 1})
	if setup, err := add(t, p, "owner/temp"); err != nil || len(setup.Projects) != 2 {
		t.Fatalf("add: setup = %v, err = %v", setup, err)
	}
	looked("after add", map[string]int{"owner/keep": 1, "owner/temp": 1})
	if setup, err := remove(t, p, "owner/temp"); err != nil || len(setup.Projects) != 1 {
		t.Fatalf("remove: setup = %v, err = %v", setup, err)
	}
	looked("after remove", map[string]int{"owner/keep": 1})

	github.Install("owner/temp", false)
	if _, err := add(t, p, "owner/temp"); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("re-add uninstalled repo: err = %v, want invalid_argument", err)
	}
	looked("a live look on re-add", map[string]int{"owner/temp": 2})

	github.Install("owner/temp", true)
	if setup, err := add(t, p, "owner/temp"); err != nil || len(setup.Projects) != 2 {
		t.Fatalf("re-add: setup = %v, err = %v", setup, err)
	}
	getSetup(t, p, false)
	looked("a cached answer after re-add", map[string]int{"owner/temp": 3})
}

func TestSetupAndSettingsCacheRaceFree(t *testing.T) {
	p, _ := startWithApp(t, []string{"owner/one", "owner/two", "owner/extra"}, []string{"owner/one", "owner/two"})
	ctx, setup := t.Context(), p.Operator.Setup
	var wait sync.WaitGroup
	for i := range 8 {
		wait.Go(func() {
			for j := range 5 {
				switch (i + j) % 4 {
				case 0:
					_, _ = setup.GetSetup(ctx, connect.NewRequest(&jidokav1.GetSetupRequest{}))
				case 1:
					_, _ = setup.GetSetup(ctx, connect.NewRequest(&jidokav1.GetSetupRequest{Refresh: true}))
				case 2:
					_, _ = setup.GetGitHubSettings(ctx, connect.NewRequest(&jidokav1.GetGitHubSettingsRequest{}))
				case 3:
					_, _ = setup.AddProject(ctx, connect.NewRequest(&jidokav1.AddProjectRequest{Repository: "owner/extra"}))
					_, _ = setup.RemoveProject(ctx, connect.NewRequest(&jidokav1.RemoveProjectRequest{Repository: "owner/extra"}))
				}
			}
		})
	}
	wait.Wait()
}
