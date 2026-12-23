package controlplane_test

import (
	"io"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func onLinear(projects, teams map[string]string) func(*config.Config) {
	return func(settings *config.Config) {
		settings.GitHub.Repositories = []string{"owner/jidoka", "owner/airtime"}
		settings.Linear = config.Linear{AppUserID: "app-user", AllowedUsers: []string{"octo"}, Projects: projects, Teams: teams, Token: "lin_api_key"}
	}
}

func refusesToStart(t *testing.T, stores controlplane.Stores, loaded *factory.Factory, want string, changes ...func(*config.Config)) {
	t.Helper()
	settings := planetest.Config()
	for _, change := range changes {
		change(&settings)
	}
	if _, err := controlplane.New(settings, stores, loaded, planetest.Version, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("New = %v, want an error that says %s", err, want)
	}
}

func linearSettings(t *testing.T, p *planetest.Plane) *jidokav1.GetLinearSettingsResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Setup.GetLinearSettings, &jidokav1.GetLinearSettingsRequest{})
}

func TestLinearProjectsAndTeamsMustNameConnectedRepositories(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	both := linearSettings(t, p.Beside(t, planetest.Options{Config: onLinear(map[string]string{"Airtime": "Owner/Airtime"}, map[string]string{"ENG": "owner/jidoka"})}))
	if !both.Enabled || len(both.Projects) != 1 || both.Projects[0].Repository != "Owner/Airtime" || len(both.Teams) != 1 || both.Teams[0].Repository != "owner/jidoka" {
		t.Fatalf("settings = %v", both)
	}
	if alone := linearSettings(t, p.Beside(t, planetest.Options{Config: onLinear(map[string]string{"Airtime": "owner/airtime"}, nil)})); !alone.Enabled {
		t.Fatalf("projects alone: settings = %v", alone)
	}
	refusesToStart(t, planetest.OpenStores(t), planetest.Steps(runnerv1.Step{Name: "work", Run: "true"}), "linear.projects.Slip: owner/slip is not a connected repository",
		onLinear(map[string]string{"Slip": "owner/slip"}, map[string]string{"ENG": "owner/jidoka"}))
}

func TestLinearMayNameARepositoryAddedInTheWebApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	addProject(t, p, "owner/slip")
	settings := linearSettings(t, p.Beside(t, planetest.Options{Config: onLinear(map[string]string{"Slip": "Owner/Slip"}, map[string]string{"ENG": "owner/slip"})}))
	if !settings.Enabled || len(settings.Projects) != 1 || settings.Projects[0].Repository != "Owner/Slip" || len(settings.Teams) != 1 || settings.Teams[0].Repository != "owner/slip" {
		t.Fatalf("settings = %v", settings)
	}
}

func TestLinearRejectsPipelineWithRequiredInputs(t *testing.T) {
	work, empty := []runnerv1.Step{{Name: "work", Run: "true"}}, ""
	loaded := planetest.Pipelines(
		factory.Pipeline{Name: "default", Inputs: map[string]factory.Input{"notes": {Default: &empty}}, Steps: work},
		factory.Pipeline{Name: "deploy", Inputs: map[string]factory.Input{"environment": {Description: "Target env"}}, Steps: work},
	)
	linear := onLinear(nil, map[string]string{"ENG": "owner/jidoka"})
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	if settings := linearSettings(t, p.Beside(t, planetest.Options{Factory: loaded, Config: linear})); !settings.Enabled {
		t.Fatalf("optional-input pipeline refused: settings = %v", settings)
	}
	stores := planetest.OpenStores(t)
	refusesToStart(t, stores, loaded, "required inputs (environment)", linear, func(settings *config.Config) { settings.Linear.Pipeline = "deploy" })
	refusesToStart(t, stores, loaded, "required inputs (environment)", linear, startsWith("deploy"))
}

func TestLinearNeedsCredentialsToStart(t *testing.T) {
	stores, loaded := planetest.OpenStores(t), planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	linear := onLinear(nil, map[string]string{"ENG": "owner/jidoka"})
	refusesToStart(t, stores, loaded, config.LinearClientIDEnv, linear, func(settings *config.Config) { settings.Linear.Token = "" })
	refusesToStart(t, stores, loaded, "set both", linear, func(settings *config.Config) { settings.Linear.Token, settings.Linear.ClientID = "", "client-id" })
}
