package agentrunner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const localRun = "run_0123456789abcdef01234567"

func newLocal(t *testing.T, runnerConfig config.Runner) (*Local, string) {
	t.Helper()
	runnerConfig.DataDirectory = t.TempDir()
	runnerConfig.Slots = 1
	t.Setenv("GH_TOKEN", "fixture-github")
	local, err := NewLocal(runnerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return local, runnerConfig.DataDirectory
}

func localRequest(steps ...runnerv1.Step) runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID:         localRun,
		JobID:         "j_0123456789abcdef",
		Pipeline:      "default",
		Repository:    "owner/repo",
		Branch:        "jidoka/j_0123456789abcdef",
		Vars:          map[string]string{"repo": "owner/repo"},
		Prompt:        "THE PROMPT",
		Steps:         steps,
		TimeoutMillis: time.Minute.Milliseconds(),
		GitName:       "bot",
		GitEmail:      "bot@example.test",
	}
}

func TestNewLocalRequiresEveryVariableItPasses(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	cfg := config.Runner{Env: []string{"JIDOKA_TEST_KEY"}}
	_, err := NewLocal(cfg)
	if err == nil {
		t.Fatal("expected error for unset env variable")
	}
	for _, want := range []string{"JIDOKA_TEST_KEY", "runner.yaml", "login: true"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want substring %q", err.Error(), want)
		}
	}
	t.Setenv("JIDOKA_TEST_KEY", "y")
	if _, err := NewLocal(cfg); err != nil {
		t.Fatal(err)
	}
}

// Each slot needs a user of its own, without privileges, that this machine
// knows.
func TestNewLocalRefusesStepUsersItCannotGiveEachSlot(t *testing.T) {
	for _, test := range []struct {
		slots int
		users []string
		want  string
	}{
		{1, []string{"jidoka-no-such-user"}, "step_users: user: unknown user jidoka-no-such-user"},
		{1, []string{"root"}, "step_users: root is root; name a user without privileges"},
		{2, []string{"daemon"}, "step_users: each of the 2 slots needs a user of its own, and step_users names 1"},
		{2, []string{"daemon", "daemon"}, "step_users: daemon and daemon are both UID"},
	} {
		if _, err := NewLocal(config.Runner{DataDirectory: t.TempDir(), Slots: test.slots, StepUsers: test.users}); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%d slots, step_users %q: error = %v, want %q", test.slots, test.users, err, test.want)
		}
	}
}

// Only root can start a process as another user and leave it no capability.
func TestNewLocalNeedsRootToStartStepsAsAnotherUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the tests run as root")
	}
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewLocal(config.Runner{DataDirectory: t.TempDir(), StepUsers: []string{current.Username}})
	if want := "step_users: the runner must run as root to start steps as " + current.Username; err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestLocalStepsGetAPrivateHomeAndOnlyAllowedEnvironment(t *testing.T) {
	output := t.TempDir()
	t.Setenv("ANTHROPIC_API_KEY", "fixture-anthropic")
	t.Setenv("JIDOKA_PARENT_SECRET", "must-not-leak")
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "/opt/ms-playwright")
	local, data := newLocal(t, config.Runner{Env: []string{"ANTHROPIC_API_KEY"}})
	result := local.Execute(t.Context(), localRequest(runnerv1.Step{Name: "look", Run: "env > " + output + "/env; cat > " + output + "/prompt; pwd > " + output + "/pwd"}))
	if result.State != runner.StateSucceeded || result.Report == nil || result.Report.Summary != "Every step passed." {
		t.Fatalf("result = %+v", result)
	}
	environment, err := os.ReadFile(filepath.Join(output, "env"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(data, "work", localRun)
	for _, want := range []string{"ANTHROPIC_API_KEY=fixture-anthropic", "GH_TOKEN=fixture-github", "HOME=" + filepath.Join(root, "home"), "JIDOKA_REPO=owner/repo", "JIDOKA_BRANCH=jidoka/j_0123456789abcdef", "JIDOKA_JOB_ID=j_0123456789abcdef", "GIT_AUTHOR_NAME=bot", "PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright"} {
		if !strings.Contains(string(environment), want) {
			t.Fatalf("missing %s in:\n%s", want, environment)
		}
	}
	for _, unwanted := range []string{"must-not-leak"} {
		if strings.Contains(string(environment), unwanted) {
			t.Fatalf("%s reached the step:\n%s", unwanted, environment)
		}
	}
	if prompt, _ := os.ReadFile(filepath.Join(output, "prompt")); string(prompt) != "THE PROMPT" {
		t.Fatalf("prompt = %q", prompt)
	}
	if pwd, _ := os.ReadFile(filepath.Join(output, "pwd")); !strings.HasSuffix(strings.TrimSpace(string(pwd)), filepath.Join(localRun, "workspace")) {
		t.Fatalf("pwd = %q", pwd)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("workspace and private home were not removed: %v", err)
	}
}

func TestLocalStepsUseTheRunsOwnGitHubToken(t *testing.T) {
	output := t.TempDir()
	local, _ := newLocal(t, config.Runner{})
	request := localRequest(runnerv1.Step{Name: "look", Run: "printf %s \"$GH_TOKEN\" > " + output + "/token"})
	request.ForgeToken = "ghs_for_this_run"
	if result := local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if token, _ := os.ReadFile(filepath.Join(output, "token")); string(token) != "ghs_for_this_run" {
		t.Fatalf("token = %q", token)
	}
}

// A run that came with a forge token starts each step with a new one from
// the control plane.
func TestLocalStepsGetAFreshForgeTokenFromTheControlPlane(t *testing.T) {
	refresh := connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, func(_ context.Context, request *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
		if request.Header().Get("Authorization") != "Bearer runner-token" {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not the runner's token"))
		}
		return connect.NewResponse(&runnerv1.RefreshedToken{Token: "fresh-for-" + request.Msg.RunID}), nil
	}, connect.WithCodec(runnerv1.Codec{}))
	server := httptest.NewServer(http.StripPrefix("/api", refresh))
	t.Cleanup(server.Close)
	output := t.TempDir()
	local, _ := newLocal(t, config.Runner{ControlPlane: server.URL, TokenFile: tokenFile(t)})
	request := localRequest(runnerv1.Step{Name: "look", Run: "printf %s \"$GH_TOKEN\" > " + output + "/token"})
	request.ForgeToken = "first"
	if result := local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if token, _ := os.ReadFile(filepath.Join(output, "token")); string(token) != "fresh-for-"+localRun {
		t.Fatalf("token = %q", token)
	}
}

func TestLocalWithoutAnyGitHubTokenFailsTheRun(t *testing.T) {
	local, _ := newLocal(t, config.Runner{})
	t.Setenv("GH_TOKEN", "")
	result := local.Execute(t.Context(), localRequest(runnerv1.Step{Name: "look", Run: "true"}))
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "github.app") {
		t.Fatalf("result = %+v", result)
	}
}

func TestLocalReportsSetupFailures(t *testing.T) {
	local, _ := newLocal(t, config.Runner{})
	for name, change := range map[string]func(*runnerv1.RunRequest){
		"bad run id": func(r *runnerv1.RunRequest) { r.RunID = "../escape" },
		"no steps":   func(r *runnerv1.RunRequest) { r.Steps = nil },
		"bad var":    func(r *runnerv1.RunRequest) { r.Vars = map[string]string{"Bad-Name": "x"} },
	} {
		t.Run(name, func(t *testing.T) {
			request := localRequest(runnerv1.Step{Name: "ok", Run: "true"})
			change(&request)
			if result := local.Execute(t.Context(), request); result.State != runner.StateFailed || result.Error == "" {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestLocalCancelledRunIsCancelled(t *testing.T) {
	local, _ := newLocal(t, config.Runner{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result := local.Execute(ctx, localRequest(runnerv1.Step{Name: "wait", Run: "sleep 30"})); result.State != runner.StateCancelled {
		t.Fatalf("result = %+v", result)
	}
}

func TestLocalWritesOneEventLogForAllSteps(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	result := local.Execute(t.Context(), localRequest(
		runnerv1.Step{Name: "first", Run: "echo one"},
		runnerv1.Step{Name: "second", Run: "echo two"},
	))
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	body, err := os.ReadFile(filepath.Join(data, "runs", localRun, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	started := []string{}
	for index, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var event runner.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Sequence != int64(index+1) {
			t.Fatalf("event %d has sequence %d", index+1, event.Sequence)
		}
		if event.Type == "step.started" {
			started = append(started, event.Message)
		}
	}
	if got := strings.Join(started, ", "); got != "name=first, name=second" {
		t.Fatalf("step events = %s", got)
	}
}

func gitCommand(t *testing.T, directory string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}

// bareRemote is a repository a step can clone and push to.
func bareRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	gitCommand(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	gitCommand(t, root, "init", "--quiet", "--initial-branch=main", seed)
	gitCommand(t, seed, "commit", "--quiet", "--allow-empty", "-m", "init")
	gitCommand(t, seed, "push", "--quiet", remote, "main")
	return remote
}
