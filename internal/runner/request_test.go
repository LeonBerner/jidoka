package runner

import (
	"errors"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestRunTokenPrefersTheRunsOwnToken(t *testing.T) {
	for _, test := range []struct{ own, fallback, want string }{
		{"ghs_run", "ghp_runner", "ghs_run"},
		{"", "ghp_runner", "ghp_runner"},
	} {
		if got, err := RunToken(runnerv1.RunRequest{ForgeToken: test.own}, test.fallback); err != nil || got != test.want {
			t.Fatalf("%+v: got %q, err = %v", test, got, err)
		}
	}
	if _, err := RunToken(runnerv1.RunRequest{}, ""); !errors.Is(err, ErrNoForgeToken) {
		t.Fatalf("error = %v", err)
	}
}

func TestTheRunnersTokenReadsOnlyGitHubRepositories(t *testing.T) {
	github, forgejo := runnerv1.ReadRepository{Repository: "acme/home"}, runnerv1.ReadRepository{Repository: "git.example.test/acme/home", ForgeKind: "forgejo"}
	request := runnerv1.RunRequest{ForgeToken: "own", Read: []runnerv1.ReadRepository{github}}
	if token, read, err := RunTokens(request, "runner's"); err != nil || token != "own" || len(read) != 1 || read[0] != "runner's" {
		t.Fatalf("token = %q, read = %q, err = %v", token, read, err)
	}
	request.Read = []runnerv1.ReadRepository{forgejo}
	if _, read, err := RunTokens(request, "runner's"); !errors.Is(err, ErrNoForgeToken) {
		t.Fatalf("read = %q, err = %v; want the runner's GitHub token kept from another forge", read, err)
	}
	request.Read[0].Token = "bot's"
	if _, read, err := RunTokens(request, "runner's"); err != nil || read[0] != "bot's" {
		t.Fatalf("read = %q, err = %v", read, err)
	}
}
