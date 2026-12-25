package controlplane_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
)

type setupAnswer interface{ GetSetup() *jidokav1.Setup }

func setupOf[A setupAnswer](answer A, err error) (*jidokav1.Setup, error) {
	return answer.GetSetup(), err
}

func lists(repositories []string, projects map[string]factory.ProjectSettings) func(*config.Config) {
	return func(settings *config.Config) {
		settings.GitHub.Repositories, settings.Projects = repositories, projects
	}
}

func addProject(t *testing.T, p *planetest.Plane, repository string) *jidokav1.Setup {
	t.Helper()
	return planetest.Must(t, p.Operator.Setup.AddProject, &jidokav1.AddProjectRequest{Repository: repository}).Setup
}

func updateProject(t *testing.T, by *planetest.Client, project *jidokav1.Project, settings ...string) (*jidokav1.Setup, error) {
	t.Helper()
	return setupOf(planetest.Call(t, by.Setup.UpdateProject, &jidokav1.UpdateProjectRequest{Project: project, UpdateMask: &fieldmaskpb.FieldMask{Paths: settings}}))
}

func setCap(t *testing.T, p *planetest.Plane, repository string, limit *int32) (*jidokav1.Setup, error) {
	t.Helper()
	return updateProject(t, p.Operator, &jidokav1.Project{Repository: repository, MaxRunningJobs: limit}, "max_running_jobs")
}

func setAutoMerge(t *testing.T, by *planetest.Client, repository string, on bool) (*jidokav1.Setup, error) {
	t.Helper()
	return updateProject(t, by, &jidokav1.Project{Repository: repository, AutoMerge: on}, "auto_merge")
}

func setDailyBudget(t *testing.T, by *planetest.Client, repository string, budget *jidokav1.Budget) (*jidokav1.Setup, error) {
	t.Helper()
	return updateProject(t, by, &jidokav1.Project{Repository: repository, DailyBudget: budget}, "daily_budget")
}

func projectIn(setup *jidokav1.Setup, repository string) *jidokav1.Project {
	for _, project := range setup.Projects {
		if project.Repository == repository {
			return project
		}
	}
	return nil
}

func startIn(t *testing.T, p *planetest.Plane, repository, key string) *jidokav1.Job {
	t.Helper()
	request := planetest.NewJob(key)
	request.Repository = repository
	return p.StartJob(t, request)
}

func projectCapOn(page *jidokav1.GetJobResponse) *jidokav1.ProjectCap {
	for _, reason := range page.GetWait().GetReasons() {
		if held := reason.GetProjectCap(); held != nil {
			return held
		}
	}
	return nil
}

func TestAProjectsCapComesFromTheFileThatListsItOrFromSettings(t *testing.T) {
	files := newFactoryFiles(t)
	files.configure(t, onDisk([]string{"owner/repo"}, "projects:\n  owner/repo:\n    max_running_jobs: 1\n"))
	p := files.start(t, planetest.Options{})
	for repository, limit := range map[string]int32{"Owner/Listed": 1, "owner/app": 1, "owner/free": 0} {
		addProject(t, p, repository)
		if limit > 0 {
			if _, err := setCap(t, p, repository, &limit); err != nil {
				t.Fatal(err)
			}
		}
	}
	files.configure(t, onDisk([]string{"owner/repo", "owner/listed"}, "projects:\n  owner/repo:\n    max_running_jobs: 1\n"))
	planetest.Must(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{})

	runner := p.NewRunner(t, "runner-1")
	for repository, capped := range map[string]bool{"owner/repo": true, "owner/listed": false, "owner/app": true, "owner/free": false} {
		startIn(t, p, repository, "first in "+repository)
		runner.Next(t)
		second := startIn(t, p, repository, "second in "+repository)
		p.Queued(t, second.Id)
		if got := projectCapOn(p.Job(t, second.Id)) != nil; got != capped {
			t.Errorf("a second job of %s waits for the project's cap = %t, want %t", repository, got, capped)
		}
		if _, err := cancel(t, p, second.Id); err != nil {
			t.Fatal(err)
		}
	}
}

func onDisk(repositories []string, more string) string {
	return "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: default\n" +
		"github:\n  handle: " + planetest.Handle + "\n  repositories: [" + strings.Join(repositories, ", ") + "]\n" + more
}

func TestSettingsSetsTheCapOfAProjectAddedInTheApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: lists([]string{"owner/repo"}, map[string]factory.ProjectSettings{"owner/repo": {MaxRunningJobs: new(3)}})})
	addProject(t, p, "owner/app")
	setup, err := setCap(t, p, "Owner/App", new(int32(2)))
	if err != nil {
		t.Fatal(err)
	}
	if listed, added := projectIn(setup, "owner/repo").GetMaxRunningJobs(), projectIn(setup, "owner/app").GetMaxRunningJobs(); len(setup.Projects) != 2 || listed != 3 || added != 2 {
		t.Fatalf("projects = %v, want caps of 3 and 2", setup.Projects)
	}
	if setup, err = setCap(t, p, "owner/app", nil); err != nil || projectIn(setup, "owner/app").GetMaxRunningJobs() != 0 {
		t.Fatalf("projects after clearing = %v, err = %v", setup.GetProjects(), err)
	}
	for _, refused := range []struct {
		repository string
		limit      int32
		code       connect.Code
	}{
		{"owner/repo", 1, connect.CodeFailedPrecondition},
		{"owner/unknown", 1, connect.CodeNotFound},
		{"owner/app", 0, connect.CodeInvalidArgument},
	} {
		if _, err := setCap(t, p, refused.repository, &refused.limit); planetest.CodeOf(err) != refused.code {
			t.Fatalf("setting the cap of %s to %d: err = %v, want %s", refused.repository, refused.limit, err, refused.code)
		}
	}
}

func TestAJobSaysItWaitsForItsProjectsCap(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: lists([]string{"owner/repo"}, map[string]factory.ProjectSettings{"owner/repo": {MaxRunningJobs: new(1)}})})
	runner := p.NewRunner(t, "runner-1")
	first := p.StartJob(t, planetest.NewJob("first"))
	runner.Next(t)
	second := p.StartJob(t, planetest.NewJob("second"))
	p.Queued(t, second.Id)
	if run := runner.Look(t); run != nil {
		t.Fatalf("the runner was given a run of %s past its project's cap", run.JobID)
	}
	page := p.Job(t, second.Id)
	if held := projectCapOn(page); held.GetRepository() != "owner/repo" || held.GetCap() != 1 || held.GetHeld() != 1 {
		t.Fatalf("the waiting job waits for %v, want the cap of owner/repo with its one place held", page.Wait)
	}
	if reasons := page.Wait.Reasons; len(reasons) != 2 || !slices.Equal(reasons[1].GetRunnersBusy().GetRunners(), []string{"runner-1"}) {
		t.Fatalf("the waiting job waits for %v, want runner-1's one slot after the cap", reasons)
	}
	if got := p.Job(t, first.Id).Wait; got != nil {
		t.Fatalf("the running job's page says it waits for %v", got)
	}

	if _, err := cancel(t, p, first.Id); err != nil {
		t.Fatal(err)
	}
	if held := projectCapOn(p.Job(t, second.Id)); held != nil {
		t.Fatalf("once the first job stopped, the waiting job still waits for %v", held)
	}
	if run := runner.Look(t); run == nil || run.JobID != second.Id {
		t.Fatalf("the runner was given %+v, want the run of %s", run, second.Id)
	}
}

func TestAProjectsAutoMergeComesFromTheFileThatListsItOrFromSettings(t *testing.T) {
	files := newFactoryFiles(t)
	files.configure(t, onDisk([]string{"owner/repo"}, "projects:\n  owner/repo:\n    auto_merge: true\n"))
	p := files.start(t, planetest.Options{})
	for repository, on := range map[string]bool{"Owner/Listed": true, "owner/app": true, "owner/new": false} {
		addProject(t, p, repository)
		if on {
			if _, err := setAutoMerge(t, p.Operator, repository, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	files.configure(t, onDisk([]string{"owner/repo", "owner/listed"}, "projects:\n  owner/repo:\n    auto_merge: true\n"))
	planetest.Must(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{})

	runner := p.NewRunner(t, "runner-1")
	for repository, want := range map[string]string{"Owner/Repo": "true", "owner/listed": "false", "Owner/App": "true", "owner/new": "false"} {
		startIn(t, p, repository, "a job of "+repository)
		if got := runner.Next(t).Vars["auto_merge"]; got != want {
			t.Errorf("a run of %s has auto_merge = %q, want %q", repository, got, want)
		}
	}

	startIn(t, p, "owner/app", "a job of a project that goes")
	planetest.Must(t, p.Operator.Setup.RemoveProject, &jidokav1.RemoveProjectRequest{Repository: "owner/app"})
	if got := runner.Next(t).Vars["auto_merge"]; got != "false" {
		t.Errorf("a run of a project that is gone has auto_merge = %q, want false", got)
	}
}

func TestSettingsTurnsAutoMergeOnForAProjectAddedInTheApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	merging := func(setup *jidokav1.Setup) (on []string) {
		for _, project := range setup.GetProjects() {
			if project.AutoMerge {
				on = append(on, project.Repository)
			}
		}
		return on
	}
	if on := merging(addProject(t, p, "owner/app")); !slices.Equal(on, []string{"owner/repo"}) {
		t.Fatalf("projects that auto-merge = %v, want a new project in observe mode", on)
	}
	setup, err := setAutoMerge(t, p.Operator, "Owner/App", true)
	if err != nil {
		t.Fatal(err)
	}
	if on := merging(setup); !slices.Equal(on, []string{"owner/repo", "owner/app"}) {
		t.Fatalf("projects that auto-merge = %v, want both", on)
	}
	if setup, err = setAutoMerge(t, p.Operator, "owner/app", false); err != nil || slices.Contains(merging(setup), "owner/app") {
		t.Fatalf("setup = %v, err = %v, want owner/app back in observe mode", setup, err)
	}
	for _, refused := range []struct {
		name       string
		by         *planetest.Client
		repository string
		code       connect.Code
		want       string
	}{
		{"a project config.yaml lists", p.Operator, "owner/repo", connect.CodeFailedPrecondition, "set auto_merge under projects there"},
		{"no such project", p.Operator, "owner/unknown", connect.CodeNotFound, "not a project"},
		{"someone who is no admin", p.HostToken(t, "runs-only", identity.ScopeRun), "owner/app", connect.CodePermissionDenied, ""},
	} {
		if _, err := setAutoMerge(t, refused.by, refused.repository, true); planetest.CodeOf(err) != refused.code || !strings.Contains(err.Error(), refused.want) {
			t.Errorf("%s: err = %v, want %s with %q", refused.name, err, refused.code, refused.want)
		}
	}
}

func TestAChangeOfAProjectKeepsTheSettingsItDoesNotName(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	addProject(t, p, "owner/app")
	given := &jidokav1.Project{Repository: "owner/app", MaxRunningJobs: new(int32(2)), Home: "owner/repo", AutoMerge: true, DailyBudget: &jidokav1.Budget{Usd: new(5.0)}}
	if _, err := updateProject(t, p.Operator, given, "max_running_jobs", "home", "auto_merge", "daily_budget"); err != nil {
		t.Fatal(err)
	}
	setup, err := updateProject(t, p.Operator, &jidokav1.Project{Repository: "owner/app"}, "home", "daily_budget")
	if err != nil {
		t.Fatal(err)
	}
	if got := projectIn(setup, "owner/app"); got.GetMaxRunningJobs() != 2 || !got.AutoMerge || got.Home != "" || got.DailyBudget != nil {
		t.Fatalf("project = %v, want only the cap and auto-merge left", got)
	}
	for _, refused := range [][]string{nil, {"repository"}, {"auto_merge", "colour"}} {
		if _, err := updateProject(t, p.Operator, &jidokav1.Project{Repository: "owner/app"}, refused...); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("a mask of %q: err = %v, want %s", refused, err, connect.CodeInvalidArgument)
		}
	}
	if got := projectIn(planetest.Must(t, p.Operator.Setup.GetSetup, &jidokav1.GetSetupRequest{}).Setup, "owner/app"); !got.AutoMerge {
		t.Fatal("a refused change turned auto-merge off")
	}
}

func TestADailyBudgetComesFromTheFileOrSettingsAndTheAutomation(t *testing.T) {
	clock := planetest.NewClock(time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC))
	p := planetest.Start(t, planetest.Options{
		Clock:  clock,
		Config: lists([]string{"owner/repo"}, map[string]factory.ProjectSettings{"owner/repo": {DailyBudget: &runnerv1.Budget{USD: new(50.0)}}}),
	})
	if got := projectIn(addProject(t, p, "owner/app"), "owner/repo").DailyBudget; got.GetUsd() != 50 {
		t.Fatalf("owner/repo's daily budget = %v, want $50", got)
	}
	setup, err := setDailyBudget(t, p.Operator, "Owner/App", &jidokav1.Budget{Tokens: new(int64(1_000_000))})
	if err != nil {
		t.Fatal(err)
	}
	if got := projectIn(setup, "owner/app").DailyBudget; got.GetTokens() != 1_000_000 {
		t.Fatalf("owner/app's daily budget = %v, want 1M tokens", got)
	}
	planetest.Must(t, p.Operator.Automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "nightly", Spec: &jidokav1.AutomationSpec{
		Repository: "owner/app", Pipeline: "default", Prompt: "Tidy.", DailyBudget: &jidokav1.Budget{Usd: new(5.0)},
	}})

	runner := p.NewRunner(t, "runner-1")
	spends := func(id string, tokens int64, cost float64) {
		t.Helper()
		run := runner.Next(t)
		if run.JobID != id {
			t.Fatalf("run = %+v, want one of job %s", run, id)
		}
		done := planetest.Succeeded("Done.")
		done.Tokens, done.Cost = &tokens, &cost
		runner.Complete(t, run.RunID, done)
		p.WaitForState(t, id, jidokav1.JobState_JOB_STATE_DONE)
	}
	refused := func(id, scope, unit string, limit float64) {
		t.Helper()
		p.Queued(t, id)
		if run := runner.Look(t); run != nil {
			t.Fatalf("run = %+v, want none past the daily budget", run)
		}
		if over := p.WaitForState(t, id, jidokav1.JobState_JOB_STATE_FAILED).Job.OverBudget; over.GetScope() != scope || over.GetUnit() != unit || over.GetLimit() != limit {
			t.Fatalf("over budget = %v, want the %s's %v %s", over, scope, limit, unit)
		}
	}
	nightly := func() string {
		clock.Advance(time.Second)
		return planetest.Must(t, p.Operator.Automations.RunAutomation, &jidokav1.RunAutomationRequest{Name: "nightly"}).Job.Id
	}
	spends(nightly(), 10, 6)
	refused(nightly(), runnerv1.ScopeAutomation, runnerv1.UnitUSD, 5)
	spends(startIn(t, p, "owner/app", "no automation").Id, 1_000_000, 1)
	refused(startIn(t, p, "owner/app", "past the budget").Id, runnerv1.ScopeProject, runnerv1.UnitTokens, 1_000_000)
	spends(startIn(t, p, "owner/repo", "elsewhere").Id, 2_000_000, 1)

	if setup, err = setDailyBudget(t, p.Operator, "owner/app", nil); err != nil || projectIn(setup, "owner/app").DailyBudget != nil {
		t.Fatalf("setup = %v, err = %v, want no daily budget", setup, err)
	}
	if _, err := setDailyBudget(t, p.Operator, "owner/app", &jidokav1.Budget{Tokens: new(int64(1))}); err != nil {
		t.Fatal(err)
	}
	left := startIn(t, p, "owner/app", "before the project goes").Id
	planetest.Must(t, p.Operator.Setup.RemoveProject, &jidokav1.RemoveProjectRequest{Repository: "owner/app"})
	spends(left, 10, 1)
	addProject(t, p, "owner/app")
	for _, refused := range []struct {
		name       string
		by         *planetest.Client
		repository string
		budget     *jidokav1.Budget
		code       connect.Code
		want       string
	}{
		{"a project config.yaml lists", p.Operator, "owner/repo", &jidokav1.Budget{Usd: new(1.0)}, connect.CodeFailedPrecondition, "set daily_budget under projects there"},
		{"no such project", p.Operator, "owner/unknown", &jidokav1.Budget{Usd: new(1.0)}, connect.CodeNotFound, "not a project"},
		{"no unit", p.Operator, "owner/app", &jidokav1.Budget{}, connect.CodeInvalidArgument, "give tokens, usd or both"},
		{"below zero", p.Operator, "owner/app", &jidokav1.Budget{Usd: new(-1.0)}, connect.CodeInvalidArgument, "usd must be"},
		{"someone who is no admin", p.HostToken(t, "runs-only", identity.ScopeRun), "owner/app", &jidokav1.Budget{Usd: new(1.0)}, connect.CodePermissionDenied, ""},
	} {
		if _, err := setDailyBudget(t, refused.by, refused.repository, refused.budget); planetest.CodeOf(err) != refused.code || !strings.Contains(err.Error(), refused.want) {
			t.Errorf("%s: err = %v, want %s with %q", refused.name, err, refused.code, refused.want)
		}
	}
}

func homesIn(setup *jidokav1.Setup) map[string]string {
	homes := map[string]string{}
	for _, project := range setup.GetProjects() {
		if project.Home != "" {
			homes[project.Repository] = project.Home
		}
	}
	return homes
}

func sameHomes(t *testing.T, setup *jidokav1.Setup, want map[string]string) {
	t.Helper()
	if got := homesIn(setup); !maps.Equal(got, want) {
		t.Fatalf("homes = %v, want %v", got, want)
	}
}
