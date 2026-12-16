package agentrunner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

type executorFunc func(context.Context, runnerv1.RunRequest) runner.RunResult

func (e executorFunc) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return e(ctx, request)
}

// tokenFile is a runner token file for a runner config.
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

func TestDaemonInstalledHarnessesReflectsPath(t *testing.T) {
	tokenFile := tokenFile(t)
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	emptyDaemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got, probed := emptyDaemon.InstalledHarnesses()
	if !probed || len(got) != 0 {
		t.Fatalf("empty PATH InstalledHarnesses = (%v, %v), want ([], true)", got, probed)
	}

	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(emptyBin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	populatedDaemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got, probed = populatedDaemon.InstalledHarnesses()
	if !probed || strings.Join(got, ",") != "claude,codex" {
		t.Fatalf("populated PATH InstalledHarnesses = (%v, %v), want ([claude codex], true)", got, probed)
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

// A runner says it keeps warm workspaces when, and only when, runner.yaml
// gives it a store for them.
func TestTheHelloSaysWhetherTheRunnerKeepsWarmWorkspaces(t *testing.T) {
	says := func(name string, executor Executor, runnerConfig config.Runner, want bool) {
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

// A local runner offers each program in acp that it finds on PATH, and warns
// about each it does not.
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

// A step that runs as the runner's own user can read what the runner holds,
// so a local runner with neither a sandbox nor step users says so.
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

// Everything a run reports reaches the control plane, with the tokens and
// cost of its stages added up.
func TestACompletionCarriesEverythingTheRunReported(t *testing.T) {
	tokens, cost := int64(7), 0.25
	result := runner.RunResult{
		State:       runner.StateWaiting,
		Report:      &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done"},
		Error:       "",
		Patch:       []byte("diff"),
		Ship:        &runnerv1.Ship{Verdict: "accepted"},
		FailedStep:  "spec",
		GateStep:    "approve-spec",
		GateDetails: "# Spec",
		Checkpoint:  &runnerv1.Checkpoint{FailedStep: "approve-spec", ControlFiles: map[string]string{"spec.md": "# Spec\n"}},
		Triggers:    []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
		Change:      &runnerv1.Change{BaseSHA: strings.Repeat("0", 40), Files: 1},
		Warm:        runnerv1.WarmBuilt,
		Stages: []runnerv1.StageResult{
			{Name: "spec", Kind: "step", State: string(runner.StateSucceeded), Tokens: &tokens, Cost: &cost},
			{Name: "approve-spec", Kind: "gate", State: runnerv1.StageWaiting},
		},
	}
	got := completion(result)
	want := runnerv1.Completion{
		State: "waiting", Report: result.Report, Tokens: &tokens, Cost: &cost, Stages: result.Stages, Patch: result.Patch, Ship: result.Ship,
		FailedStep: "spec", GateStep: "approve-spec", GateDetails: "# Spec", Checkpoint: result.Checkpoint, Triggers: result.Triggers, Change: result.Change,
		Warm: runnerv1.WarmBuilt,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completion = %+v\nwant %+v", got, want)
	}
}
