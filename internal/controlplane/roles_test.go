package controlplane_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestTokensOnlyDoWhatTheirRoleAllows(t *testing.T) {
	const signIn = "/api/jidoka.v1.IdentityService/SignIn"
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-2").Token
	old, err := p.Stores.Identity.CreateToken(t.Context(), "old", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, path string
		by         *planetest.Client
		body       any
		want       int
	}{
		{"operator asks for a run", planetest.ExchangePath, p.Operator, runnerv1.ExchangeRequest{}, http.StatusForbidden},
		{"runner asks for a run", planetest.ExchangePath, p.WithToken(runner), runnerv1.ExchangeRequest{}, http.StatusOK},
		{"runner signs in", signIn, p.Anyone(), map[string]string{"token": runner}, http.StatusForbidden},
		{"read token signs in", signIn, p.Anyone(), map[string]string{"token": p.HostToken(t, "watcher", identity.ScopeRead).Token}, http.StatusForbidden},
		{"run token signs in", signIn, p.Anyone(), map[string]string{"token": p.HostToken(t, "grokbot", identity.ScopeRun).Token}, http.StatusForbidden},
		{"operator signs in", signIn, p.Anyone(), map[string]string{"token": p.Operator.Token}, http.StatusOK},
		{"old token asks for a run", planetest.ExchangePath, p.WithToken(old), runnerv1.ExchangeRequest{}, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			if answer := test.by.Post(t, test.path, test.body); answer.Status != test.want {
				t.Fatalf("status = %d, want %d: %s", answer.Status, test.want, answer.Body)
			}
		})
	}
}

func TestARunnerCanOnlyReportOnItsOwnRuns(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	other := p.NewRunner(t, "runner-2")
	if !other.Heartbeat(t, run) {
		t.Fatal("a heartbeat by another runner was not answered with a cancel")
	}
	for name, ack := range map[string]runnerv1.Ack{
		"events":     other.SendEvents(t, run),
		"completion": other.Report(t, run, runnerv1.Completion{State: string(runs.Failed), Error: "forged"}),
	} {
		if ack.Error == "" || ack.Retry || !strings.Contains(ack.Error, "another runner") {
			t.Fatalf("%s by another runner = %+v", name, ack)
		}
	}
	output, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run})
	if err != nil || output.RunState != jidokav1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("run = %v, err = %v", output, err)
	}
	if runner.Heartbeat(t, run) {
		t.Fatal("the heartbeat of its own runner was answered with a cancel")
	}
}

func TestARunnerGetsNoFreshGitHubTokenWithoutAnApp(t *testing.T) {
	runner, run := startsARun(t, planetest.Start(t, planetest.Options{}))
	if _, err := runner.RefreshToken(t, run); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("err = %v, want NOT_FOUND", err)
	}
}

func TestARunnerGetsAFreshGitHubTokenForItsOwnRun(t *testing.T) {
	github := homeOnForge(planetest.Repository)
	github.StepTokenFunc = func(_ context.Context, repository forge.RepoRef, _ forge.TokenScope) (string, error) {
		return "fresh-for-" + repository.String(), nil
	}
	p := planetest.Start(t, planetest.Options{Forges: github.Forges()})
	runner, run := startsARun(t, p)
	if token, err := runner.RefreshToken(t, run); err != nil || token != "fresh-for-owner/repo" {
		t.Fatalf("token = %q, err = %v", token, err)
	}
	if _, err := p.NewRunner(t, "runner-2").RefreshToken(t, run); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("another runner: err = %v", err)
	}
	runner.Complete(t, run, broken)
	if _, err := runner.RefreshToken(t, run); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("after the run ended: err = %v", err)
	}
}
