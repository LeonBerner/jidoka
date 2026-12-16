package agentrunner

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

func TestCheckRunsOneStepThatReachesTheRepository(t *testing.T) {
	var requests []runnerv1.RunRequest
	executor := executorFunc(func(_ context.Context, request runnerv1.RunRequest) runner.RunResult {
		requests = append(requests, request)
		return runner.RunResult{State: runner.StateSucceeded}
	})
	var output bytes.Buffer
	cfg := config.Runner{DataDirectory: t.TempDir(), Env: []string{"ANTHROPIC_API_KEY"}}
	if err := Check(t.Context(), executor, cfg, "owner/repo", &output); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != "ok: a step reached owner/repo, with 1 variables from env and 0 credentials\n" {
		t.Fatalf("output = %q", got)
	}
	if len(requests) != 1 {
		t.Fatalf("requests = %+v", requests)
	}
	request := requests[0]
	if !runnerv1.ValidRunID(request.RunID) || request.Repository != "owner/repo" || request.Vars["repo"] != "owner/repo" || !strings.HasPrefix(request.Branch, "jidoka/check-") {
		t.Fatalf("request = %+v", request)
	}
	if len(request.Steps) != 1 || request.Steps[0].Run != "git ls-remote 'https://github.com/owner/repo.git' HEAD > /dev/null" {
		t.Fatalf("steps = %+v", request.Steps)
	}
}

// The check reaches the repository on its own forge's host.
func TestCheckReachesTheRepositorysOwnHost(t *testing.T) {
	var requests []runnerv1.RunRequest
	executor := executorFunc(func(_ context.Context, request runnerv1.RunRequest) runner.RunResult {
		requests = append(requests, request)
		return runner.RunResult{State: runner.StateSucceeded}
	})
	cfg := config.Runner{DataDirectory: t.TempDir()}
	if err := Check(t.Context(), executor, cfg, "https://codeberg.org/team/app.git", io.Discard); err != nil {
		t.Fatal(err)
	}
	request := requests[0]
	if request.Repository != "codeberg.org/team/app" || request.Steps[0].Run != "git ls-remote 'https://codeberg.org/team/app.git' HEAD > /dev/null" {
		t.Fatalf("request = %+v", request)
	}
}

// warmExecutor is an executor that keeps warm workspaces in store.
type warmExecutor struct {
	executorFunc
	store *runner.WarmStore
}

func (w warmExecutor) WarmStore() *runner.WarmStore { return w.store }

// The check says how much disk the warm workspaces take, and where.
func TestCheckReportsTheSizeOfTheWarmWorkspaces(t *testing.T) {
	store, err := runner.OpenWarmStore(t.TempDir(), "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Directory(), "kept"), bytes.Repeat([]byte("x"), 3<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	executor := warmExecutor{executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
		return runner.RunResult{State: runner.StateSucceeded}
	}), store}
	var output bytes.Buffer
	if err := Check(t.Context(), executor, config.Runner{DataDirectory: t.TempDir()}, "owner/repo", &output); err != nil {
		t.Fatal(err)
	}
	if want := "warm workspaces: 3.0 MiB in " + store.Directory() + "\n"; !strings.HasSuffix(output.String(), want) {
		t.Fatalf("output = %q, want it to end %q", output.String(), want)
	}
}

func TestCheckRefusesARepositoryItCannotParse(t *testing.T) {
	executor := executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
		t.Fatal("a step ran")
		return runner.RunResult{}
	})
	if err := Check(t.Context(), executor, config.Runner{DataDirectory: t.TempDir()}, "owner/repo'; id", io.Discard); err == nil {
		t.Fatal("an invalid repository was checked")
	}
}

func TestCheckPrintsErrorAndFails(t *testing.T) {
	executor := executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
		return runner.RunResult{State: runner.StateFailed, Error: "step reach-repository: command exited with status 128"}
	})
	var output bytes.Buffer
	cfg := config.Runner{DataDirectory: t.TempDir()}
	if err := Check(t.Context(), executor, cfg, "owner/repo", &output); err == nil || !strings.Contains(output.String(), "failed: step reach-repository") {
		t.Fatalf("err = %v, output = %q", err, output.String())
	}
}
