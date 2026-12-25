package agentrunner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
)

type executorFunc func(context.Context, runnerv1.RunRequest) runnerv1.Completion

func (e executorFunc) Execute(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
	return e(ctx, request)
}

func tokenFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("runner-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOnlyALocalRunnerProbesItsHarnesses(t *testing.T) {
	tokenFile := tokenFile(t)
	local, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, probed := local.InstalledHarnesses(); !probed {
		t.Fatal("a local runner did not probe")
	}
	kube, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile, Kubernetes: &config.Kubernetes{}}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if harnesses, probed := kube.InstalledHarnesses(); probed || harnesses != nil {
		t.Fatalf("a Kubernetes runner reported (%v, %v) from its own PATH", harnesses, probed)
	}
}

func TestTheHelloSaysWhatTheRunnerIs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	daemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile(t), Slots: 3, Labels: []string{"gpu", "macos"}}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Labels: []string{"gpu", "macos"}, Isolation: runnerv1.IsolationNone, Probed: true, Kind: "local", Slots: 3}
	if got := daemon.hello(); !reflect.DeepEqual(got, want) {
		t.Fatalf("hello = %+v, want %+v", got, want)
	}
}

func TestTheHelloSaysWhetherTheRunnerKeepsWarmWorkspaces(t *testing.T) {
	says := func(name string, executor sdk.Executor, runnerConfig config.Runner, want bool) {
		t.Helper()
		runnerConfig.ControlPlane, runnerConfig.TokenFile = "http://127.0.0.1:1", tokenFile(t)
		daemon, err := NewDaemon(runnerConfig, executor, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if got := daemon.hello().WarmWorkspaces; got != want {
			t.Errorf("the hello of a %s runner says warm_workspaces %v, want %v", name, got, want)
		}
	}
	off := config.Runner{DataDirectory: t.TempDir(), Slots: 1}
	local, err := NewLocal(off, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	says("local, not warm,", local, off, false)
	for _, kind := range runnerTypes {
		executor, runnerConfig := kind.build(t, t.TempDir())
		says(kind.name, executor, runnerConfig, runnerConfig.WarmWorkspaces)
	}
}

func TestALocalRunnerOffersTheACPProgramsOnItsPath(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude", "opencode"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	var log strings.Builder
	daemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile(t), ACP: []string{"opencode", "gemini"}}, nil, &log)
	if err != nil {
		t.Fatal(err)
	}
	if hello := daemon.hello(); strings.Join(hello.Harnesses, ",") != "steps,claude,acp:opencode" || !hello.Probed {
		t.Fatalf("hello = %+v", hello)
	}
	if want := "jidoka: warning: acp: gemini is not on PATH, so this runner takes no agent that runs it\n"; !strings.HasSuffix(log.String(), want) || strings.Contains(log.String(), "opencode") {
		t.Fatalf("log = %q, want %q", log.String(), want)
	}
}

func TestALocalRunnerWarnsWhenStepsCanReadItsCredentials(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*config.Runner)
		warns  bool
	}{
		"neither":    {func(*config.Runner) {}, true},
		"sandbox":    {func(c *config.Runner) { c.Sandbox.Enabled = true }, false},
		"step users": {func(c *config.Runner) { c.StepUsers = []string{"one"} }, false},
		"docker":     {func(c *config.Runner) { c.Docker = &config.Docker{} }, false},
	} {
		runnerConfig := config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile(t)}
		test.change(&runnerConfig)
		var log strings.Builder
		if _, err := NewDaemon(runnerConfig, nil, &log); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(log.String(), "can read the runner's credentials"); got != test.warns {
			t.Errorf("%s: warned = %v, want %v:\n%s", name, got, test.warns, log.String())
		}
	}
}
