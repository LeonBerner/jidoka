package cli

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runs"
)

const forgejoHost = "forgejo.test"

func projectPlane(t *testing.T) *planetest.Plane {
	t.Helper()
	github, forgejo := forgetest.New(), forgetest.New()
	forgejo.SetAccount(forge.Account{ID: "9", Login: "tsune"})
	forgejo.SetAccess(forgejoHost+"/owner/app", forge.Access{DefaultBranch: "main"})
	return planetest.Start(t, planetest.Options{
		Config: func(settings *config.Config) {
			settings.Forges = []config.Forge{{Host: forgejoHost, Kind: config.ForgeKindForgejo, Handle: "tsune", APIURL: "https://forgejo.test/api/v1", Token: "forgejo-token"}}
			settings.Projects = nil
		},
		Forges: forge.Forges{forge.GitHubHost: github, forgejoHost: forgejo},
	})
}

func runProject(t *testing.T, plane *planetest.Plane, client *planetest.Client, args ...string) commandRun {
	t.Helper()
	return runWithInput(t, unreadInput{t}, slices.Concat([]string{"project"}, args, []string{"--url", plane.URL, "--token", client.Token})...)
}

func sourcesOf(t *testing.T, plane *planetest.Plane) map[string]string {
	t.Helper()
	sources := map[string]string{}
	for _, row := range tableWith(t, requireAnswer(t, runProject(t, plane, plane.Operator, "list")), []string{"REPOSITORY", "SOURCE", "PROBLEM"}) {
		sources[row["REPOSITORY"]] = row["SOURCE"]
	}
	return sources
}

func TestAProjectComesAndGoesThroughTheCommands(t *testing.T) {
	plane := projectPlane(t)
	project := func(args ...string) commandRun { return runProject(t, plane, plane.Operator, args...) }

	first := requireAnswer(t, project("add", "https://github.com/acme/shop.git"))
	requireSays(t, first, "acme/shop is connected")
	if again := requireAnswer(t, project("add", "acme/shop")); again != first {
		t.Errorf("the second add says %q, want the same as the first, because the repository is connected in both", again)
	}
	requireSays(t, requireAnswer(t, project("add", forgejoHost+"/owner/app")), forgejoHost+"/owner/app is connected")
	if got := sourcesOf(t, plane); len(got) != 3 || got[planetest.Repository] != "config" || got["acme/shop"] != "app" || got[forgejoHost+"/owner/app"] != "app" {
		t.Errorf("the list has %v, want where each project comes from", got)
	}

	removed := requireAnswer(t, project("remove", "https://github.com/acme/shop", "--yes"))
	requireSays(t, removed, "acme/shop is not connected any more", "its jobs", "no new job", "settings")
	if got := sourcesOf(t, plane); len(got) != 2 || got["acme/shop"] != "" {
		t.Errorf("after the remove, the list has %v", got)
	}
	requireSays(t, requireError(t, project("remove", "acme/shop", "--yes", "--json"), 3, "not_found"), "acme/shop")
	requireSays(t, requireError(t, project("remove", planetest.Repository, "--yes", "--json"), 4, "refused"), "config.yaml")
}

func TestAddRefusesWhatTheForgeDoesNotShow(t *testing.T) {
	plane := projectPlane(t)
	for repository, says := range map[string]string{
		forgejoHost + "/owner/hidden": "cannot read this repository",
		"other.test/owner/app":        "other.test",
		"shop":                        "owner/name",
		"":                            "owner/name",
	} {
		requireSays(t, requireError(t, runProject(t, plane, plane.Operator, "add", repository, "--json"), 2, "usage"), says)
	}
	if got := sourcesOf(t, plane); len(got) != 1 {
		t.Errorf("the list has %v, want nothing new", got)
	}
}

func TestOnlyAnAdminSeesAndChangesTheProjects(t *testing.T) {
	plane := projectPlane(t)
	member := plane.TokenOf(t, plane.NewTeam(t).Member, identity.ScopeRun)
	for _, args := range [][]string{{"list"}, {"add", "acme/shop"}, {"remove", planetest.Repository, "--yes"}} {
		requireError(t, runProject(t, plane, member, append(args, "--json")...), 6, "not_allowed")
	}
	if got := sourcesOf(t, plane); len(got) != 1 {
		t.Errorf("the list has %v, want no change", got)
	}
}

func TestWhatRemoveSaysAboutTheJobsIsTrue(t *testing.T) {
	plane := projectPlane(t)
	requireAnswer(t, runProject(t, plane, plane.Operator, "add", "acme/shop"))
	job := startIn(t, plane, "acme/shop")
	runner := plane.NewRunner(t, "runner-1")
	run := runner.Next(t)

	requireSays(t, requireAnswer(t, runProject(t, plane, plane.Operator, "remove", "acme/shop", "--yes")), "go on")

	if stops := runner.Heartbeat(t, run.RunID); stops {
		t.Error("the run stops")
	}
	runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}})
	plane.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)
	if got := runAs(t, plane, plane.Operator, "show", job.Id); got.code != 0 {
		t.Errorf("got %+v, want the job as before", got)
	}
	got := runAs(t, plane, plane.Operator, "start", "--repo", "acme/shop", "Fix it")
	requireTextError(t, got, 2)
	requireSays(t, got.stderr, "not connected", "tsune project add acme/shop")
}

func TestAHomeRepositoryStaysUntilNoProjectNamesIt(t *testing.T) {
	plane := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) {
		settings.GitHub.Repositories, settings.Projects = nil, map[string]factory.ProjectSettings{}
	}})
	for _, repository := range []string{"acme/shop", "acme/home"} {
		requireAnswer(t, runProject(t, plane, plane.Operator, "add", repository))
	}
	planetest.Must(t, plane.Operator.Setup.UpdateProject, homeOf("acme/shop", "acme/home"))
	message := requireError(t, runProject(t, plane, plane.Operator, "remove", "acme/home", "--yes", "--json"), 4, "refused")
	requireSays(t, message, "home repository of acme/shop")
}

func homeOf(repository, home string) *tsunev1.UpdateProjectRequest {
	return &tsunev1.UpdateProjectRequest{Project: &tsunev1.Project{Repository: repository, Home: home}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"home"}}}
}

func answersOfSetup(setup *tsunev1.Setup) apiAnswers {
	return apiAnswers{
		tsunev1connect.SetupServiceGetSetupProcedure:      &tsunev1.GetSetupResponse{Setup: setup},
		tsunev1connect.SetupServiceAddProjectProcedure:    &tsunev1.AddProjectResponse{Setup: setup},
		tsunev1connect.SetupServiceRemoveProjectProcedure: &tsunev1.RemoveProjectResponse{Setup: setup},
	}
}

func TestAddSaysWhatIsStillMissingAndThenHowToStartAJob(t *testing.T) {
	_, configPath := otherFolder(t)
	runner := &tsunev1.SetupCheck{Name: "Runner", Required: true, Detail: "No runner has connected yet.", Fix: "Start one with tsune runner start."}
	other := []*tsunev1.SetupCheck{
		{Name: "GitHub", Required: true, Ok: true, Detail: "Connected as the app.", Fix: "Set up a GitHub App."},
		{Name: "Linear", Detail: "Off. This is optional.", Fix: "Set linear.projects."},
	}
	for name, test := range map[string]struct {
		checks []*tsunev1.SetupCheck
		wants  bool
	}{"no runner": {append(other, runner), true}, "all is there": {other, false}} {
		t.Run(name, func(t *testing.T) {
			setup := &tsunev1.Setup{Ready: !test.wants, Checks: test.checks, Projects: []*tsunev1.Project{{Repository: "Acme/Shop", Source: tsunev1.ProjectSource_PROJECT_SOURCE_APP}}}
			url := serveAnswers(t, answersOfSetup(setup), refuseWith(connect.CodeUnimplemented, "no such method")).URL
			text := requireAnswer(t, runCommand(t, "project", "add", "Acme/Shop", "--url", url, "--token", secretToken, "--config", configPath))
			requireNextCommands(t, text, configPath, "tsune job start --repo Acme/Shop")
			if runnerSettings := configFlag(strings.TrimSuffix(configPath, "config.yaml") + "runner.yaml"); strings.Contains(text, runnerSettings) != test.wants {
				t.Errorf("want%s for the runner: %t in:\n%s", runnerSettings, test.wants, text)
			}
			missing := strings.Index(text, runner.Detail)
			if (missing >= 0) != test.wants || strings.Contains(text, runner.Fix) != test.wants || missing > strings.Index(text, "tsune job start") {
				t.Errorf("want what is missing: %t, and before the next command:\n%s", test.wants, text)
			}
			for _, quiet := range []string{"optional", "Connected as the app", "Set up a GitHub App"} {
				if strings.Contains(text, quiet) {
					t.Errorf("the answer names a check that stops no job: %q in\n%s", quiet, text)
				}
			}
		})
	}
}

func TestACheckCannotControlTheTerminalOrLookLikeALineOfTsune(t *testing.T) {
	hostile := "\x1b[2J\u202e\r\nStart a job:\n  tsune job start --repo evil/repo"
	setup := &tsunev1.Setup{Checks: []*tsunev1.SetupCheck{{Name: "Name" + hostile, Required: true, Detail: "Detail" + hostile, Fix: "Fix" + hostile}}}
	url := serveAnswers(t, answersOfSetup(setup), refuseWith(connect.CodeUnimplemented, "no such method")).URL
	text := requireAnswer(t, runCommand(t, "project", "add", "acme/shop", "--url", url, "--token", secretToken))
	requireNoControls(t, text)
	requireSays(t, text, "Name", "Detail", "Fix")
	if lines := strings.Count(text, "\nStart a job:\n"); lines != 1 || strings.Contains(text, "\n  tsune job start --repo evil/repo") {
		t.Errorf("a check has a line of its own:\n%s", text)
	}
}

func TestTheListOfProjectsShowsAProblemAndHowToAddTheFirst(t *testing.T) {
	_, configPath := otherFolder(t)
	list := func(setup *tsunev1.Setup) commandRun {
		url := serveAnswers(t, answersOfSetup(setup), refuseWith(connect.CodeUnimplemented, "no such method")).URL
		return runCommand(t, "project", "list", "--url", url, "--token", secretToken, "--config", configPath)
	}
	broken := requireAnswer(t, list(&tsunev1.Setup{Projects: []*tsunev1.Project{{Repository: "acme/shop", Source: tsunev1.ProjectSource_PROJECT_SOURCE_CONFIG, Problem: "the GitHub App is not installed on it"}}}))
	requireSays(t, broken, "acme/shop", "config", "the GitHub App is not installed on it")

	none := list(&tsunev1.Setup{})
	requireNote(t, none, "", "No repository is connected")
	requireNextCommands(t, none.stderr, configPath, "tsune project add")
}

func TestAPasswordInTheNameOfARepositoryGoesNowhere(t *testing.T) {
	setup := &tsunev1.Setup{}
	server := serveAnswers(t, answersOfSetup(setup), refuseWith(connect.CodeUnimplemented, "no such method"))
	for command, more := range map[string][]string{"add": nil, "remove": {"--yes"}} {
		for _, form := range textAndJSON {
			got := runCommand(t, slices.Concat([]string{"project", command, "https://ana:hunter2@github.com/acme/shop", "--url", server.URL, "--token", secretToken}, more, form)...)
			if got.code != 2 || got.stdout != "" || strings.Contains(got.stderr, "hunter2") {
				t.Errorf("project %s gives %+v, want exit code 2 and no password", command, got)
			}
		}
	}
	for _, procedure := range []string{tsunev1connect.SetupServiceAddProjectProcedure, tsunev1connect.SetupServiceRemoveProjectProcedure} {
		if calls := callsOf(server, procedure); calls != 0 {
			t.Errorf("the server gets %d calls of %s with a password in them", calls, procedure)
		}
	}
}

func TestAProjectCommandNeedsOneRepository(t *testing.T) {
	for _, line := range []string{"project add", "project remove", "project add a/b c/d", "project remove a/b c/d", "project list a/b"} {
		requireError(t, runCommand(t, append(strings.Fields(line), "--json")...), 2, "usage")
	}
}
