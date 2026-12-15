package controlplane

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (f *fixture) newToken(t *testing.T, name, role string) string {
	t.Helper()
	token, err := f.identity.CreateToken(t.Context(), name, role)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (f *fixture) newScopedToken(t *testing.T, name, scope string) string {
	t.Helper()
	token, err := f.identity.CreateScopedToken(t.Context(), name, identity.RoleOperator, scope, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// A person's token cannot take runs, so it cannot get a run's GitHub token,
// and only a full operator token signs in: a runner's or a scoped token cannot.
// TestEveryMethodFollowsTheAccessInTheContract holds the rest of the API.
func TestTokensOnlyDoWhatTheirRoleAllows(t *testing.T) {
	f := newFixture(t)
	operator := f.newToken(t, "alice", identity.RoleOperator)
	runner := f.newToken(t, "runner-2", identity.RoleRunner)
	for _, test := range []struct {
		name, method, path, token string
		body                      any
		want                      int
	}{
		{"operator asks for a run", http.MethodPost, exchangePath, operator, runnerv1.ExchangeRequest{}, http.StatusForbidden},
		{"runner asks for a run", http.MethodPost, exchangePath, runner, runnerv1.ExchangeRequest{}, http.StatusOK},
		{"runner signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": runner}, http.StatusForbidden},
		{"read token signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": f.newScopedToken(t, "watcher", identity.ScopeRead)}, http.StatusForbidden},
		{"run token signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": f.newScopedToken(t, "grokbot", identity.ScopeRun)}, http.StatusForbidden},
		{"operator signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": operator}, http.StatusOK},
		// A token from before roles keeps working as a runner.
		{"old token asks for a run", http.MethodPost, exchangePath, f.token, runnerv1.ExchangeRequest{}, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := f.call(t, test.method, test.path, test.token, test.body)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.want, response.Body)
			}
		})
	}
}

// One runner cannot keep alive, write into or finish a run another runner
// holds.
func TestARunnerCanOnlyReportOnItsOwnRuns(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	other := f.newToken(t, "runner-2", identity.RoleRunner)
	// The other runner is told to stop whatever it runs under that ID.
	if !f.heartbeat(t, other, run.RunID) {
		t.Fatal("a heartbeat by another runner was not answered with a cancel")
	}
	for name, ack := range map[string]runnerv1.Ack{
		"events":     f.sendEvents(t, other, run.RunID),
		"completion": f.complete(t, other, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "forged"}),
	} {
		if ack.Error == "" || ack.Retry || !strings.Contains(ack.Error, "another runner") {
			t.Fatalf("%s by another runner = %+v", name, ack)
		}
	}
	got, err := f.runs.Get(t.Context(), run.RunID)
	if err != nil || got.Status != runs.Running {
		t.Fatalf("run = %+v, err = %v", got, err)
	}
	if f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the heartbeat of its own runner was answered with a cancel")
	}
}

// A runner can get a new GitHub token for its own active run, for that run's
// repository only. No other runner can, and without a GitHub App there is
// none to give.
func TestARunnerGetsAFreshGitHubTokenForItsOwnRun(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if _, err := f.refreshToken(t, f.token, run.RunID); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("without an app: err = %v", err)
	}
	app := forgetest.New()
	app.StepTokenFunc = func(_ context.Context, repository forge.RepoRef) (string, error) {
		return "fresh-for-" + repository.String(), nil
	}
	f.server.engine.Forges = app.Forges()
	if token, err := f.refreshToken(t, f.token, run.RunID); err != nil || token != "fresh-for-owner/repo" {
		t.Fatalf("token = %q, err = %v", token, err)
	}
	other := f.newToken(t, "runner-2", identity.RoleRunner)
	if _, err := f.refreshToken(t, other, run.RunID); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("another runner: err = %v", err)
	}
	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "done"})
	if _, err := f.refreshToken(t, f.token, run.RunID); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("after the run ended: err = %v", err)
	}
}
