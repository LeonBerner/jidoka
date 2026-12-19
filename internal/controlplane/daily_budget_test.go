package controlplane

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func (f *fixture) setProjectDailyBudget(t *testing.T, token, repository string, budget *jidokav1.Budget) (*jidokav1.Setup, error) {
	t.Helper()
	request := &jidokav1.SetProjectDailyBudgetRequest{Repository: repository, DailyBudget: budget}
	response, err := f.setupClient().SetProjectDailyBudget(t.Context(), withToken(connect.NewRequest(request), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Setup, nil
}

func dailyBudgetOf(setup *jidokav1.Setup, repository string) *jidokav1.Budget {
	for _, project := range setup.Projects {
		if project.Repository == repository {
			return project.DailyBudget
		}
	}
	return nil
}

// config.yaml sets the daily budget of a project it lists, and Settings that of
// one added in the app. A scheduled job also gets its automation's.
func TestADailyBudgetComesFromTheFileOrSettingsAndTheAutomation(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo"}, map[string]config.Project{"owner/repo": {DailyBudget: &runnerv1.Budget{USD: new(50.0)}}})
	setup, err := f.addProject(t, "owner/app")
	if err != nil {
		t.Fatal(err)
	}
	if got := dailyBudgetOf(setup, "owner/repo"); got.GetUsd() != 50 {
		t.Fatalf("owner/repo's daily budget = %v, want $50", got)
	}
	if setup, err = f.setProjectDailyBudget(t, f.token, "Owner/App", &jidokav1.Budget{Tokens: new(int64(1_000_000))}); err != nil {
		t.Fatal(err)
	}
	if got := dailyBudgetOf(setup, "owner/app"); got.GetTokens() != 1_000_000 {
		t.Fatalf("owner/app's daily budget = %v, want 1M tokens", got)
	}
	if _, err := f.server.factoryStore.CreateAutomation(t.Context(), factory.SavedAutomation{
		Name: "nightly", Repo: "owner/app", Pipeline: "default", Prompt: "Tidy.", DailyBudget: &runnerv1.Budget{USD: new(5.0)},
	}); err != nil {
		t.Fatal(err)
	}
	project, automation, err := f.server.dailyBudgets(t.Context(), jobstore.Job{Repo: "owner/app", Source: "schedule:nightly"})
	if err != nil || project.Tokens == nil || *project.Tokens != 1_000_000 || automation.USD == nil || *automation.USD != 5 {
		t.Fatalf("daily budgets = %v and %v, err = %v", project, automation, err)
	}
	if _, automation, _ := f.server.dailyBudgets(t.Context(), jobstore.Job{Repo: "owner/app", Source: "web"}); automation != nil {
		t.Fatalf("a job no automation started has its daily budget %v", automation)
	}
	if setup, err = f.setProjectDailyBudget(t, f.token, "owner/app", nil); err != nil || dailyBudgetOf(setup, "owner/app") != nil {
		t.Fatalf("setup = %v, err = %v, want no daily budget", setup, err)
	}

	for _, refused := range []struct {
		name, token, repository string
		budget                  *jidokav1.Budget
		code                    connect.Code
		want                    string
	}{
		{"a project config.yaml lists", f.token, "owner/repo", &jidokav1.Budget{Usd: new(1.0)}, connect.CodeFailedPrecondition, "set daily_budget under projects there"},
		{"no such project", f.token, "owner/unknown", &jidokav1.Budget{Usd: new(1.0)}, connect.CodeNotFound, "not a project"},
		{"no unit", f.token, "owner/app", &jidokav1.Budget{}, connect.CodeInvalidArgument, "give tokens, usd or both"},
		{"below zero", f.token, "owner/app", &jidokav1.Budget{Usd: new(-1.0)}, connect.CodeInvalidArgument, "usd must be"},
		{"someone who is no admin", f.newScopedToken(t, "runs-only", identity.ScopeRun), "owner/app", &jidokav1.Budget{Usd: new(1.0)}, connect.CodePermissionDenied, ""},
	} {
		if _, err := f.setProjectDailyBudget(t, refused.token, refused.repository, refused.budget); codeOf(err) != refused.code || !strings.Contains(err.Error(), refused.want) {
			t.Errorf("%s: err = %v, want %s with %q", refused.name, err, refused.code, refused.want)
		}
	}
}
