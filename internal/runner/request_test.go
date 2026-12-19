package runner

import (
	"errors"
	"slices"
	"strings"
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

// runnerEnv is a runner's environment, as RunTokens reads it.
func runnerEnv(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestTheRunnersTokenReadsOnlyGitHubRepositories(t *testing.T) {
	getenv := runnerEnv(map[string]string{"GH_TOKEN": "runner's"})
	github, forgejo := runnerv1.ReadRepository{Repository: "acme/home"}, runnerv1.ReadRepository{Repository: "git.example.test/acme/home", ForgeKind: "forgejo"}
	request := runnerv1.RunRequest{ForgeToken: "own", Read: []runnerv1.ReadRepository{github}}
	if tokens, err := RunTokens(request, getenv); err != nil || tokens.Forge != "own" || len(tokens.Read) != 1 || tokens.Read[0] != "runner's" {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}
	request.Read = []runnerv1.ReadRepository{forgejo}
	if tokens, err := RunTokens(request, getenv); !errors.Is(err, ErrNoForgeToken) {
		t.Fatalf("tokens = %+v, err = %v; want the runner's GitHub token kept from another forge", tokens, err)
	}
	request.Read[0].Token = "bot's"
	if tokens, err := RunTokens(request, getenv); err != nil || tokens.Read[0] != "bot's" {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}
}

// The agents of a run get the token the control plane made for them, and of a
// run on the runner's own GH_TOKEN, the runner's JIDOKA_READ_TOKEN. A runner's
// token that only reads never stands beside a token it did not pair with.
func TestAgentsGetATokenThatOnlyReads(t *testing.T) {
	both := runnerEnv(map[string]string{"GH_TOKEN": "runner's", "JIDOKA_READ_TOKEN": "runner's read"})
	for _, test := range []struct {
		name    string
		request runnerv1.RunRequest
		getenv  func(string) string
		forge   string
		agent   string
	}{
		{"the control plane's", runnerv1.RunRequest{ForgeToken: "app's", AgentToken: "app's read"}, both, "app's", "app's read"},
		{"the runner's", runnerv1.RunRequest{}, both, "runner's", "runner's read"},
		{"none beside a token of the run's own", runnerv1.RunRequest{ForgeToken: "bot's"}, both, "bot's", ""},
		{"none without JIDOKA_READ_TOKEN", runnerv1.RunRequest{}, runnerEnv(map[string]string{"GH_TOKEN": "runner's"}), "runner's", ""},
	} {
		tokens, err := RunTokens(test.request, test.getenv)
		if err != nil || tokens.Forge != test.forge || tokens.Agent != test.agent {
			t.Errorf("%s: tokens = %+v, err = %v; want %q and %q", test.name, tokens, err, test.forge, test.agent)
		}
	}
}

// Steps in a home repository are told which projects they may read and which
// were left out. Only the home repository needs a commit, and no name that is
// not a repository reaches a step.
func TestStepsAreToldOfTheProjectsTheyMayRead(t *testing.T) {
	commit := strings.Repeat("a", 40)
	request := runnerv1.RunRequest{
		Read:       []runnerv1.ReadRepository{{Repository: "acme/home", Commit: commit, Home: true}, {Repository: "acme/storefront"}, {Repository: "git.example.test/acme/payments"}},
		Unreadable: []string{"acme/secret"},
	}
	read, told, err := readEnvironment(request, []string{"one", "two", "two"}, "/control")
	if err != nil || len(read) != 3 || read[2].Token != "two" {
		t.Fatalf("read = %+v, err = %v", read, err)
	}
	for _, want := range []string{"JIDOKA_HOME_REPO=acme/home", "JIDOKA_READ_REPOS=acme/storefront git.example.test/acme/payments", "JIDOKA_UNREADABLE_REPOS=acme/secret"} {
		if !slices.Contains(told, want) {
			t.Errorf("steps are told %q, want %q", told, want)
		}
	}
	for name, bad := range map[string]runnerv1.RunRequest{
		"a home with no commit":        {Read: []runnerv1.ReadRepository{{Repository: "acme/home", Home: true}}},
		"a commit that is none":        {Read: []runnerv1.ReadRepository{{Repository: "acme/storefront", Commit: "main"}}},
		"a name that is no repository": {Unreadable: []string{"acme/secret; rm -rf /"}},
	} {
		if _, _, err := readEnvironment(bad, make([]string, len(bad.Read)), "/control"); err == nil {
			t.Errorf("%s was let through", name)
		}
	}
	if _, told, err := readEnvironment(runnerv1.RunRequest{}, nil, "/control"); err != nil || len(told) != 0 {
		t.Fatalf("a run that reads nothing is told %q, %v", told, err)
	}
}
