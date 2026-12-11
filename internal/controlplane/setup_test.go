package controlplane

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/githubapp"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/sources"
)

type fakeApp struct {
	broken    bool
	installed map[string]bool
}

func (a fakeApp) Identity(context.Context) (githubapp.Identity, error) {
	if a.broken {
		return githubapp.Identity{}, errors.New("GitHub replied 401: bad JWT")
	}
	return githubapp.Identity{Slug: "jidokaagent", Name: "jidokaagent[bot]"}, nil
}

func (a fakeApp) Installed(_ context.Context, repository string) error {
	if a.installed[strings.ToLower(repository)] {
		return nil
	}
	return errors.New("the GitHub App is not installed on " + repository)
}

func check(setup *jidokav1.Setup, name string) *jidokav1.SetupCheck {
	for _, check := range setup.Checks {
		if check.Name == name {
			return check
		}
	}
	return &jidokav1.SetupCheck{}
}

func TestSetupListsWhatIsMissingUntilEveryRequiredCheckPasses(t *testing.T) {
	f := newFixture(t)
	f.server.app = fakeApp{installed: map[string]bool{"owner/repo": true}}
	setup := f.getSetup(t, false)
	if setup.Ready || !check(setup, "GitHub").Ok || check(setup, "Runner").Ok || check(setup, "Projects").Ok || check(setup, "Linear").Required {
		t.Fatalf("setup = %+v", setup)
	}
	if setup.InstallUrl != "https://github.com/apps/jidokaagent/installations/new" || !strings.Contains(check(setup, "GitHub").Detail, "jidokaagent[bot]") {
		t.Fatalf("setup = %+v", setup)
	}
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	added, err := f.addProject(t, "https://github.com/owner/repo/")
	if err != nil || !added.Ready || len(added.Projects) != 1 {
		t.Fatalf("setup = %v, err = %v", added, err)
	}
	if project := added.Projects[0]; project.Repository != "owner/repo" || project.Source != jidokav1.ProjectSource_PROJECT_SOURCE_APP || project.AddedBy != "runner-1" || project.Problem != "" {
		t.Fatalf("project = %v", project)
	}
	if repositories, err := f.repositories(f.token); err != nil || !slices.Contains(repositories, "owner/repo") {
		t.Fatalf("repositories = %v, err = %v", repositories, err)
	}
	removed, err := f.removeProject(t, "owner/repo")
	if err != nil || removed.Ready || len(removed.Projects) != 0 {
		t.Fatalf("setup = %v, err = %v", removed, err)
	}
}

func TestAddingAProjectNeedsARealNameAndTheAppInstalled(t *testing.T) {
	f := newFixture(t)
	f.server.app = fakeApp{}
	for _, repo := range []string{"not a repo", "owner/", "owner/missing", "codeberg.org/owner/repo"} {
		if _, err := f.addProject(t, repo); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%q: err = %v, want invalid_argument", repo, err)
		}
	}
	if projects, _ := f.server.factoryStore.Projects(t.Context()); len(projects) != 0 {
		t.Fatalf("projects = %+v", projects)
	}
}

func TestAddingAProjectStoresItsOwnerAndName(t *testing.T) {
	f := newFixture(t)
	for _, repo := range []string{"https://github.com/owner/one.git", "github.com/owner/two"} {
		if _, err := f.addProject(t, repo); err != nil {
			t.Fatalf("%q: %v", repo, err)
		}
	}
	projects, err := f.server.factoryStore.Projects(t.Context())
	if err != nil || len(projects) != 2 || projects[0].Repo != "owner/one" || projects[1].Repo != "owner/two" {
		t.Fatalf("projects = %+v, err = %v", projects, err)
	}
}

func TestSetupFlagsConfigReposTheAppCannotReach(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	f.server.app = fakeApp{}
	setup := f.getSetup(t, false)
	projects := check(setup, "Projects")
	if projects.Ok || setup.Projects[0].Source != jidokav1.ProjectSource_PROJECT_SOURCE_CONFIG || !strings.Contains(setup.Projects[0].Problem, "not installed") || projects.Link != setup.InstallUrl {
		t.Fatalf("setup = %+v", setup)
	}
	if _, err := f.removeProject(t, "owner/repo"); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("removing a config repo: err = %v, want failed_precondition", err)
	}
	if _, err := f.removeProject(t, "owner/other"); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("removing an unknown repo: err = %v, want not_found", err)
	}
}

func TestSetupSaysWhenTheAppIsBrokenOrMissing(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	f.server.app = fakeApp{broken: true}
	if setup := f.getSetup(t, false); check(setup, "GitHub").Ok || !strings.Contains(check(setup, "GitHub").Detail, "bad JWT") {
		t.Fatalf("setup = %+v", setup)
	}

	// Neither github.app nor GH_TOKEN/GITHUB_TOKEN configured: required GitHub check is incomplete.
	f.server.app = nil
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	setup := f.getSetup(t, false)
	gh := check(setup, "GitHub")
	if setup.Ready || gh.Ok || !gh.Required || !strings.Contains(gh.Detail, "GH_TOKEN") || !strings.Contains(gh.Fix, "github.app") || gh.Link == "" {
		t.Fatalf("missing github credentials: setup = %+v, gh = %+v", setup, gh)
	}

	// GH_TOKEN present without github.app satisfies the required check and keeps the optional GitHub App hint.
	t.Setenv("GH_TOKEN", "ghp_testtoken")
	setup = f.getSetup(t, false)
	gh = check(setup, "GitHub")
	if !setup.Ready || !gh.Ok || !strings.Contains(gh.Detail, "GH_TOKEN") || gh.Link == "" {
		t.Fatalf("GH_TOKEN fallback: setup = %+v, gh = %+v", setup, gh)
	}

	// GITHUB_TOKEN also satisfies the fallback check.
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "ghp_fallback")
	setup = f.getSetup(t, false)
	if !setup.Ready || !check(setup, "GitHub").Ok {
		t.Fatalf("GITHUB_TOKEN fallback: setup = %+v", setup)
	}
}

func TestSetupRunnerCheckIncludesRepoFlagHint(t *testing.T) {
	f := newFixture(t)
	now := time.Now().UTC()
	f.server.now = func() time.Time { return now }

	// No runner connected yet.
	setup := f.getSetup(t, false)
	rc := check(setup, "Runner")
	if rc.Ok || !strings.Contains(rc.Fix, "jidoka runner check --repo <owner/name>") {
		t.Fatalf("no runners: runner check = %+v", rc)
	}

	// Stale/offline runner.
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	now = time.Now().UTC().Add(2 * fleet.OnlineWindow)
	setup = f.getSetup(t, false)
	rc = check(setup, "Runner")
	if rc.Ok || !strings.Contains(rc.Fix, "jidoka runner check --repo <owner/name>") {
		t.Fatalf("offline runner: runner check = %+v", rc)
	}
}

func TestSetupFlagsAPipelineNoOnlineRunnerCanRun(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent implement"}, {Name: "review", Run: "jidoka agent review"}}}},
		Agents:    map[string]harness.Agent{"implement": {Name: "implement", Harness: "claude"}, "review": {Name: "review", Harness: "agy"}},
	}
	if setup := f.getSetup(t, false); check(setup, "Agents").Name != "" {
		t.Fatalf("an agents check with no runner online: %+v", check(setup, "Agents"))
	}
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps", "claude"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	setup := f.getSetup(t, false)
	if agents := check(setup, "Agents"); agents.Ok || agents.Required || !agents.Warning || !strings.Contains(agents.Detail, "default needs agy and claude") || !strings.Contains(agents.Fix, "Install the missing harness") || strings.Contains(agents.Fix, "runner.yaml") {
		t.Fatalf("agents = %+v", agents)
	}
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps", "agy", "claude"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if setup := f.getSetup(t, false); !check(setup, "Agents").Ok {
		t.Fatalf("agents = %+v", check(setup, "Agents"))
	}
	// A runner that looked and found no agents can run none of them.
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if setup := f.getSetup(t, false); check(setup, "Agents").Ok {
		t.Fatalf("a probed runner with no agents passed: %+v", check(setup, "Agents"))
	}
	// One that never looked, from an older Jidoka, is taken to run anything.
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if setup := f.getSetup(t, false); !check(setup, "Agents").Ok {
		t.Fatalf("agents = %+v", check(setup, "Agents"))
	}
	// A pipeline with runs_on fails the check until an online runner advertises its labels,
	// with a fix tailored to missing labels rather than missing harnesses.
	f.server.factory.Pipelines["ios"] = factory.Pipeline{Name: "ios", RunsOn: []string{"macos"}, Steps: []runnerv1.Step{{Name: "build", Run: "xcodebuild"}}}
	setup = f.getSetup(t, false)
	if agents := check(setup, "Agents"); agents.Ok || !strings.Contains(agents.Detail, "ios needs label macos") || !strings.Contains(agents.Fix, "runner.yaml") || !strings.Contains(agents.Fix, "runs_on") || strings.Contains(agents.Fix, "harness") {
		t.Fatalf("agents (missing label only) = %+v", agents)
	}
	// When both a harness and a label are missing across pipelines, Fix mentions both.
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps", "claude"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	setup = f.getSetup(t, false)
	if agents := check(setup, "Agents"); agents.Ok || !strings.Contains(agents.Fix, "harness") || !strings.Contains(agents.Fix, "runner.yaml") || !strings.Contains(agents.Fix, "runs_on") {
		t.Fatalf("agents (missing harness and label) = %+v", agents)
	}
	if err := f.fleet.RecordRunner(t.Context(), "mac-mini", runnerv1.Hello{Harnesses: []string{"steps", "agy", "claude"}, Labels: []string{"macos"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if setup := f.getSetup(t, false); !check(setup, "Agents").Ok {
		t.Fatalf("agents = %+v", check(setup, "Agents"))
	}
}

func TestSetupAndPipelinesReportOutdatedFactoryFiles(t *testing.T) {
	t.Setenv("GH_TOKEN", "ghp_testtoken")
	f := newFixture(t)
	f.connect(t)
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	// Up-to-date factory reports no Factory check and no updates.
	setup := f.getSetup(t, false)
	if !setup.Ready || check(setup, "Factory").Name != "" || len(setup.FactoryUpdates) != 0 {
		t.Fatalf("setup = %+v", setup)
	}
	if updates := f.pipelines(t).FactoryUpdates; len(updates) != 0 {
		t.Fatalf("unexpected factory updates in pipelines: %v", updates)
	}

	// Outdated, edited and missing files warn without marking setup unready.
	f.server.factory.Updates = []factory.FileUpdate{
		{Path: "agents/publish.md", Status: factory.FileEdited},
		{Path: "scripts/publish.sh", Status: factory.FileOutdated},
		{Path: "scripts/revise.sh", Status: factory.FileMissing},
	}
	setup = f.getSetup(t, false)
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
	if len(setup.FactoryUpdates) != 3 {
		t.Fatalf("factory_updates = %+v", setup.FactoryUpdates)
	}

	want := []*jidokav1.FactoryUpdate{
		{Path: "agents/publish.md", Status: jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_EDITED},
		{Path: "scripts/publish.sh", Status: jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_OUTDATED},
		{Path: "scripts/revise.sh", Status: jidokav1.FactoryFileStatus_FACTORY_FILE_STATUS_MISSING},
	}
	requireProtos(t, want, f.pipelines(t).FactoryUpdates)
}

func TestSetupIncludesLinearProjectsHintAndGitHubIssuesCheck(t *testing.T) {
	t.Setenv("GH_TOKEN", "ghp_testtoken")
	f := newFixture(t)
	f.connect(t)
	if err := f.fleet.RecordRunner(t.Context(), "vm", runnerv1.Hello{Harnesses: []string{"steps"}, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}

	// Off: Linear fix mentions both linear.projects and linear.teams, and
	// GitHub Issues appears as an optional check without marking setup unready.
	setup := f.getSetup(t, false)
	if !setup.Ready {
		t.Fatalf("setup = %+v", setup)
	}
	linearCheck := check(setup, "Linear")
	if linearCheck.Ok || linearCheck.Required || !strings.Contains(linearCheck.Fix, "linear.projects") || !strings.Contains(linearCheck.Fix, "linear.teams") {
		t.Fatalf("linear check = %+v", linearCheck)
	}
	ghIssues := check(setup, "GitHub Issues")
	if ghIssues.Ok || ghIssues.Required || !strings.Contains(ghIssues.Detail, "Off") || !strings.Contains(ghIssues.Fix, "github_issues") || !strings.HasSuffix(ghIssues.Link, "github-issues.md#set-it-up") {
		t.Fatalf("github issues off check = %+v", ghIssues)
	}

	// On with inherited github.repositories (single repo).
	f.server.config.GitHub.Repositories = []string{"owner/repo"}
	f.server.config.GitHubIssues = config.GitHubIssues{AllowedUsers: []string{"alice"}}
	f.server.githubIssues = &sources.Poller{}
	setup = f.getSetup(t, false)
	ghIssues = check(setup, "GitHub Issues")
	if !ghIssues.Ok || ghIssues.Required || !strings.Contains(ghIssues.Detail, `"jidoka"`) || !strings.Contains(ghIssues.Detail, "1 watched repository") {
		t.Fatalf("github issues on (1 repo) = %+v", ghIssues)
	}

	// On with custom label and multiple watched repos.
	f.server.config.GitHub.Repositories = []string{"owner/repo", "owner/docs"}
	f.server.config.GitHubIssues = config.GitHubIssues{
		Label:        "agent-work",
		AllowedUsers: []string{"alice"},
		Repositories: []string{"owner/repo", "owner/docs"},
	}
	setup = f.getSetup(t, false)
	ghIssues = check(setup, "GitHub Issues")
	if !ghIssues.Ok || ghIssues.Required || !strings.Contains(ghIssues.Detail, `"agent-work"`) || !strings.Contains(ghIssues.Detail, "2 watched repositories") {
		t.Fatalf("github issues on (2 repos) = %+v", ghIssues)
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type countingApp struct {
	mu             sync.Mutex
	broken         bool
	installed      map[string]bool
	identityCalls  int
	installedCalls map[string]int
	onInstalled    func(ctx context.Context, repository string)
}

func newCountingApp(installed ...string) *countingApp {
	repos := make(map[string]bool, len(installed))
	for _, repo := range installed {
		repos[strings.ToLower(repo)] = true
	}
	return &countingApp{
		installed:      repos,
		installedCalls: map[string]int{},
	}
}

func (a *countingApp) Identity(context.Context) (githubapp.Identity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.identityCalls++
	if a.broken {
		return githubapp.Identity{}, errors.New("GitHub replied 401: bad JWT")
	}
	return githubapp.Identity{Slug: "jidokaagent", Name: "jidokaagent[bot]"}, nil
}

func (a *countingApp) Installed(ctx context.Context, repository string) error {
	a.mu.Lock()
	hook := a.onInstalled
	a.mu.Unlock()
	if hook != nil {
		hook(ctx, repository)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key := strings.ToLower(repository)
	a.installedCalls[key]++
	if a.installed[key] {
		return nil
	}
	return errors.New("the GitHub App is not installed on " + repository)
}

func (a *countingApp) setBroken(broken bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.broken = broken
}

func (a *countingApp) setInstalled(repository string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.installed[strings.ToLower(repository)] = ok
}

func (a *countingApp) counts() (int, map[string]int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	copied := make(map[string]int, len(a.installedCalls))
	for k, v := range a.installedCalls {
		copied[k] = v
	}
	return a.identityCalls, copied
}

func parallelBarrier(n int, timeout time.Duration) (func(ctx context.Context, _ string), func() bool) {
	var mu sync.Mutex
	arrived := 0
	allArrived := make(chan struct{})
	timedOut := false
	hook := func(ctx context.Context, _ string) {
		mu.Lock()
		arrived++
		if arrived == n {
			close(allArrived)
		}
		mu.Unlock()
		select {
		case <-allArrived:
		case <-time.After(timeout):
			mu.Lock()
			timedOut = true
			mu.Unlock()
		case <-ctx.Done():
		}
	}
	ok := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return arrived == n && !timedOut
	}
	return hook, ok
}

func TestSetupChecksInstallationsInParallel(t *testing.T) {
	f := newFixture(t)
	repos := []string{"owner/one", "owner/two", "owner/three"}
	f.server.intake.Repositories = repos
	app := newCountingApp("owner/one", "owner/three")
	hook, allConcurrent := parallelBarrier(len(repos), 2*time.Second)
	app.onInstalled = hook
	f.server.app = app

	setup := f.getSetup(t, false)
	if !allConcurrent() {
		t.Fatal("app.Installed was not called concurrently across projects")
	}
	if len(setup.Projects) != 3 {
		t.Fatalf("projects = %+v", setup.Projects)
	}
	if setup.Projects[0].Repository != "owner/one" || setup.Projects[0].Problem != "" {
		t.Fatalf("project 0 = %+v", setup.Projects[0])
	}
	if setup.Projects[1].Repository != "owner/two" || !strings.Contains(setup.Projects[1].Problem, "not installed") {
		t.Fatalf("project 1 = %+v", setup.Projects[1])
	}
	if setup.Projects[2].Repository != "owner/three" || setup.Projects[2].Problem != "" {
		t.Fatalf("project 2 = %+v", setup.Projects[2])
	}
}

func TestSetupCachesIdentityAndInstallationsUntilTTLAndRefresh(t *testing.T) {
	f := newFixture(t)
	clock := newTestClock()
	f.server.now = clock.Now
	f.server.intake.Repositories = []string{"owner/ok", "owner/missing"}
	app := newCountingApp("owner/ok")
	f.server.app = app

	// First request populates cache for identity and installed repos, but does not cache errors.
	setup := f.getSetup(t, false)
	if !check(setup, "GitHub").Ok || setup.Projects[0].Problem != "" || setup.Projects[1].Problem == "" {
		t.Fatalf("setup = %+v", setup)
	}
	idCalls, repoCalls := app.counts()
	if idCalls != 1 || repoCalls["owner/ok"] != 1 || repoCalls["owner/missing"] != 1 {
		t.Fatalf("after first request: id=%d repos=%v", idCalls, repoCalls)
	}

	// Within TTL: cached identity and positive installation hit cache; failing repo is retried.
	clock.Advance(githubCacheTTL / 2)
	setup = f.getSetup(t, false)
	if setup.Projects[0].Problem != "" || setup.Projects[1].Problem == "" {
		t.Fatalf("within TTL setup = %+v", setup)
	}
	idCalls, repoCalls = app.counts()
	if idCalls != 1 || repoCalls["owner/ok"] != 1 || repoCalls["owner/missing"] != 2 {
		t.Fatalf("within TTL: id=%d repos=%v", idCalls, repoCalls)
	}

	// Installing the app on the previously missing repo shows up immediately without waiting for TTL.
	app.setInstalled("owner/missing", true)
	setup = f.getSetup(t, false)
	if setup.Projects[1].Problem != "" {
		t.Fatalf("expected immediate recovery: %+v", setup.Projects[1])
	}
	idCalls, repoCalls = app.counts()
	if idCalls != 1 || repoCalls["owner/ok"] != 1 || repoCalls["owner/missing"] != 3 {
		t.Fatalf("after recovery: id=%d repos=%v", idCalls, repoCalls)
	}

	// Now both repos are cached within TTL.
	f.getSetup(t, false)
	idCalls, repoCalls = app.counts()
	if idCalls != 1 || repoCalls["owner/ok"] != 1 || repoCalls["owner/missing"] != 3 {
		t.Fatalf("cached second check: id=%d repos=%v", idCalls, repoCalls)
	}

	// ?refresh=1 bypasses the cache immediately.
	f.getSetup(t, true)
	idCalls, repoCalls = app.counts()
	if idCalls != 2 || repoCalls["owner/ok"] != 2 || repoCalls["owner/missing"] != 4 {
		t.Fatalf("after refresh: id=%d repos=%v", idCalls, repoCalls)
	}

	// Advancing past TTL expires cached entries.
	clock.Advance(githubCacheTTL)
	f.getSetup(t, false)
	idCalls, repoCalls = app.counts()
	if idCalls != 3 || repoCalls["owner/ok"] != 3 || repoCalls["owner/missing"] != 5 {
		t.Fatalf("after TTL expiry: id=%d repos=%v", idCalls, repoCalls)
	}

	// Transient Identity errors are never cached and evict stale cached identity.
	app.setBroken(true)
	setup = f.getSetup(t, true)
	if check(setup, "GitHub").Ok {
		t.Fatalf("expected broken GitHub check: %+v", setup)
	}
	app.setBroken(false)
	setup = f.getSetup(t, false)
	if !check(setup, "GitHub").Ok {
		t.Fatalf("expected immediate recovery from identity error: %+v", setup)
	}
}

func TestProjectAddAndRemoveInvalidateGitHubCache(t *testing.T) {
	f := newFixture(t)
	clock := newTestClock()
	f.server.now = clock.Now
	f.server.intake.Repositories = []string{"owner/keep"}
	app := newCountingApp("owner/keep", "owner/temp")
	f.server.app = app

	// Populate cache for owner/keep.
	f.getSetup(t, false)
	_, repoCalls := app.counts()
	if repoCalls["owner/keep"] != 1 {
		t.Fatalf("repos = %v", repoCalls)
	}

	// Adding owner/temp checks it live and keeps owner/keep cached.
	if setup, err := f.addProject(t, "owner/temp"); err != nil || len(setup.Projects) != 2 {
		t.Fatalf("add: setup = %v, err = %v", setup, err)
	}
	_, repoCalls = app.counts()
	if repoCalls["owner/keep"] != 1 || repoCalls["owner/temp"] != 1 {
		t.Fatalf("after add: repos = %v", repoCalls)
	}

	// Removing owner/temp invalidates its cached entry immediately.
	if setup, err := f.removeProject(t, "owner/temp"); err != nil || len(setup.Projects) != 1 {
		t.Fatalf("remove: setup = %v, err = %v", setup, err)
	}
	_, repoCalls = app.counts()
	if repoCalls["owner/keep"] != 1 {
		t.Fatalf("after remove: repos = %v", repoCalls)
	}

	// If owner/temp is no longer installed, re-adding it within TTL must fail immediately.
	app.setInstalled("owner/temp", false)
	if _, err := f.addProject(t, "owner/temp"); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("re-add uninstalled repo: err = %v, want invalid_argument", err)
	}
	_, repoCalls = app.counts()
	if repoCalls["owner/temp"] != 2 {
		t.Fatalf("expected live check on re-add: repos = %v", repoCalls)
	}

	// Re-installing and re-adding succeeds and caches the fresh result.
	app.setInstalled("owner/temp", true)
	if setup, err := f.addProject(t, "owner/temp"); err != nil || len(setup.Projects) != 2 {
		t.Fatalf("re-add: setup = %v, err = %v", setup, err)
	}
	f.getSetup(t, false)
	_, repoCalls = app.counts()
	if repoCalls["owner/temp"] != 3 {
		t.Fatalf("expected cached hit after re-add: repos = %v", repoCalls)
	}
}

func TestSetupAndSettingsCacheRaceFree(t *testing.T) {
	f := newFixture(t)
	clock := newTestClock()
	f.server.now = clock.Now
	f.server.intake.Repositories = []string{"owner/one", "owner/two"}
	f.server.app = newCountingApp("owner/one", "owner/two", "owner/extra")

	ctx := t.Context()
	var wait sync.WaitGroup
	for i := range 8 {
		wait.Go(func() {
			for j := range 5 {
				switch (i + j) % 4 {
				case 0:
					_, _ = f.setupClient().GetSetup(ctx, withToken(connect.NewRequest(&jidokav1.GetSetupRequest{}), f.token))
				case 1:
					_, _ = f.setupClient().GetSetup(ctx, withToken(connect.NewRequest(&jidokav1.GetSetupRequest{Refresh: true}), f.token))
				case 2:
					_, _ = f.setupClient().GetGitHubSettings(ctx, withToken(connect.NewRequest(&jidokav1.GetGitHubSettingsRequest{}), f.token))
				case 3:
					_, _ = f.setupClient().AddProject(ctx, withToken(connect.NewRequest(&jidokav1.AddProjectRequest{Repository: "owner/extra"}), f.token))
					_, _ = f.setupClient().RemoveProject(ctx, withToken(connect.NewRequest(&jidokav1.RemoveProjectRequest{Repository: "owner/extra"}), f.token))
				}
			}
		})
	}
	wait.Wait()
}
