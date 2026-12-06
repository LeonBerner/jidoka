package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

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
	token, err := f.identity.CreateScopedToken(t.Context(), name, identity.RoleOperator, scope)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// A person's token cannot take runs, so it cannot get a run's GitHub token,
// and a runner's token cannot use the API or sign in.
func TestTokensOnlyDoWhatTheirRoleAllows(t *testing.T) {
	f := newFixture(t)
	operator := f.newToken(t, "alice", identity.RoleOperator)
	runner := f.newToken(t, "runner-2", identity.RoleRunner)
	for _, test := range []struct {
		name, method, path, token string
		body                      any
		want                      int
	}{
		{"operator polls", http.MethodPost, "/api/v1/runners/poll", operator, runnerv1.PollRequest{}, http.StatusForbidden},
		{"runner polls", http.MethodPost, "/api/v1/runners/poll", runner, runnerv1.PollRequest{}, http.StatusNoContent},
		{"operator lists jobs", http.MethodPost, jobProcedure("ListJobs"), operator, map[string]any{}, http.StatusOK},
		{"runner lists jobs", http.MethodPost, jobProcedure("ListJobs"), runner, map[string]any{}, http.StatusForbidden},
		{"runner adds a project", http.MethodPost, "/api/jidoka.v1.SetupService/AddProject", runner, map[string]string{"repository": "owner/other"}, http.StatusForbidden},
		{"runner signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": runner}, http.StatusForbidden},
		{"operator signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": operator}, http.StatusOK},
		// A token from before roles keeps working for both.
		{"old token polls", http.MethodPost, "/api/v1/runners/poll", f.token, runnerv1.PollRequest{}, http.StatusNoContent},
		{"old token lists jobs", http.MethodPost, jobProcedure("ListJobs"), f.token, map[string]any{}, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := f.call(t, test.method, test.path, test.token, test.body)
			if response.StatusCode != test.want {
				t.Fatalf("status = %d, want %d: %s", response.StatusCode, test.want, body)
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
	for _, path := range []string{"/heartbeat", "/events", "/complete"} {
		var body any = struct{}{}
		switch path {
		case "/events":
			body = runnerv1.RunEventBatch{}
		case "/complete":
			body = runnerv1.Completion{State: string(runs.Failed), Error: "forged"}
		}
		response, data := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+path, other, body)
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s by another runner = %d: %s", path, response.StatusCode, data)
		}
	}
	got, err := f.store.Run(t.Context(), run.RunID)
	if err != nil || got.Status != runs.Running {
		t.Fatalf("run = %+v, err = %v", got, err)
	}
	if response, data := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/heartbeat", f.token, struct{}{}); response.StatusCode != http.StatusOK {
		t.Fatalf("heartbeat by its runner = %d: %s", response.StatusCode, data)
	}
}

// A runner can get a new GitHub token for its own active run, for that run's
// repository only. No other runner can, and without a GitHub App there is
// none to give.
func TestARunnerGetsAFreshGitHubTokenForItsOwnRun(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	path := "/api/v1/runs/" + run.RunID + "/github-token"
	if response, body := f.call(t, http.MethodPost, path, f.token, struct{}{}); response.StatusCode != http.StatusNotFound {
		t.Fatalf("without an app = %d: %s", response.StatusCode, body)
	}
	app := forgetest.New()
	app.StepTokenFunc = func(_ context.Context, repository forge.RepoRef) (string, error) {
		return "fresh-for-" + repository.String(), nil
	}
	f.server.engine.Forges = app.Forges()
	response, body := f.call(t, http.MethodPost, path, f.token, struct{}{})
	var reply runnerv1.RefreshedToken
	if err := json.Unmarshal(body, &reply); err != nil || response.StatusCode != http.StatusOK || reply.Token != "fresh-for-owner/repo" {
		t.Fatalf("status = %d, body = %s, err = %v", response.StatusCode, body, err)
	}
	other := f.newToken(t, "runner-2", identity.RoleRunner)
	if response, body := f.call(t, http.MethodPost, path, other, struct{}{}); response.StatusCode != http.StatusForbidden {
		t.Fatalf("another runner = %d: %s", response.StatusCode, body)
	}
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/complete", f.token, runnerv1.Completion{State: string(runs.Failed), Error: "done"}); response.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", response.StatusCode, body)
	}
	if response, body := f.call(t, http.MethodPost, path, f.token, struct{}{}); response.StatusCode != http.StatusConflict {
		t.Fatalf("after the run ended = %d: %s", response.StatusCode, body)
	}
}

func TestScopedTokensLimitHTTPRoutes(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	readToken := f.newScopedToken(t, "watcher", identity.ScopeRead)
	runToken := f.newScopedToken(t, "grokbot", identity.ScopeRun)
	operatorToken := f.newToken(t, "alice", identity.RoleOperator)

	for _, test := range []struct {
		name, method, path, token string
		body                      any
		want                      int
	}{
		{"read lists jobs", http.MethodPost, jobProcedure("ListJobs"), readToken, map[string]any{}, http.StatusOK},
		{"read gets a job", http.MethodPost, jobProcedure("GetJob"), readToken, map[string]string{"jobId": "t_missing"}, http.StatusNotFound},
		{"read lists a run's events", http.MethodPost, "/api/jidoka.v1.RunService/ListRunEvents", readToken, map[string]string{"runId": "run_missing"}, http.StatusNotFound},
		{"read gets a run's patch", http.MethodPost, "/api/jidoka.v1.RunService/GetRunPatch", readToken, map[string]string{"runId": "run_missing"}, http.StatusNotFound},
		{"read lists automations", http.MethodPost, "/api/jidoka.v1.AutomationService/ListAutomations", readToken, map[string]any{}, http.StatusOK},
		{"read lists pipelines", http.MethodPost, "/api/jidoka.v1.PipelineService/ListPipelines", readToken, map[string]any{}, http.StatusOK},
		{"read lists agents", http.MethodPost, "/api/jidoka.v1.AgentService/ListAgents", readToken, map[string]any{}, http.StatusOK},
		{"read cannot run an automation", http.MethodPost, "/api/jidoka.v1.AutomationService/RunAutomation", readToken, map[string]string{"name": "missing"}, http.StatusForbidden},
		{"read cannot create an automation", http.MethodPost, "/api/jidoka.v1.AutomationService/CreateAutomation", readToken, map[string]any{}, http.StatusForbidden},
		{"run runs an automation", http.MethodPost, "/api/jidoka.v1.AutomationService/RunAutomation", runToken, map[string]string{"name": "missing"}, http.StatusNotFound},
		{"run cannot reload", http.MethodPost, "/api/jidoka.v1.PipelineService/Reload", runToken, map[string]any{}, http.StatusForbidden},
		{"read cannot reload", http.MethodPost, "/api/jidoka.v1.PipelineService/Reload", readToken, map[string]any{}, http.StatusForbidden},
		{"read cannot run job", http.MethodPost, jobProcedure("CreateJob"), readToken, createJobBody("k-read"), http.StatusForbidden},
		{"read cannot cancel job", http.MethodPost, jobProcedure("CancelJob"), readToken, map[string]string{"jobId": "t_missing"}, http.StatusForbidden},
		{"read cannot rerun job", http.MethodPost, jobProcedure("RerunJob"), readToken, map[string]string{"jobId": "t_missing"}, http.StatusForbidden},
		{"read cannot approve a gate", http.MethodPost, jobProcedure("ApproveGate"), readToken, map[string]string{"jobId": "t_missing"}, http.StatusForbidden},
		{"read cannot deny a gate", http.MethodPost, jobProcedure("DenyGate"), readToken, map[string]string{"jobId": "t_missing"}, http.StatusForbidden},
		{"read cannot delete job", http.MethodPost, jobProcedure("DeleteJob"), readToken, map[string]string{"jobId": "t_missing"}, http.StatusForbidden},
		{"run cannot delete job", http.MethodPost, jobProcedure("DeleteJob"), runToken, map[string]string{"jobId": "t_missing"}, http.StatusForbidden},
		{"run cancels a job", http.MethodPost, jobProcedure("CancelJob"), runToken, map[string]string{"jobId": "t_missing"}, http.StatusNotFound},
		{"operator deletes a job", http.MethodPost, jobProcedure("DeleteJob"), operatorToken, map[string]string{"jobId": "t_missing"}, http.StatusNotFound},
		{"read cannot list tokens", http.MethodPost, "/api/jidoka.v1.TokenService/ListTokens", readToken, map[string]any{}, http.StatusForbidden},
		{"read cannot sign in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": readToken}, http.StatusForbidden},
		{"run lists jobs", http.MethodPost, jobProcedure("ListJobs"), runToken, map[string]any{}, http.StatusOK},
		{"run starts job", http.MethodPost, jobProcedure("CreateJob"), runToken, createJobBody("k-run"), http.StatusOK},
		{"run cannot list tokens", http.MethodPost, "/api/jidoka.v1.TokenService/ListTokens", runToken, map[string]any{}, http.StatusForbidden},
		{"run cannot add project", http.MethodPost, "/api/jidoka.v1.SetupService/AddProject", runToken, map[string]string{"repository": "owner/other"}, http.StatusForbidden},
		{"run cannot sign in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": runToken}, http.StatusForbidden},
		{"operator lists tokens", http.MethodPost, "/api/jidoka.v1.TokenService/ListTokens", operatorToken, map[string]any{}, http.StatusOK},
		{"operator signs in", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", map[string]string{"token": operatorToken}, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, body := f.call(t, test.method, test.path, test.token, test.body)
			if response.StatusCode != test.want {
				t.Fatalf("status = %d, want %d: %s", response.StatusCode, test.want, body)
			}
		})
	}
}
