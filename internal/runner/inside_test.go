package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestReadRequestAllowsLargeCheckpointAndRejectsOversize(t *testing.T) {
	t.Run("accepts 4 MiB factory files plus 4 MiB raw checkpoint", func(t *testing.T) {
		var req runnerv1.RunRequest
		req.Files = map[string]string{
			"prompts/large.md": strings.Repeat("f", 4<<20),
		}
		req.ResumeFromStep = "verify"
		req.Checkpoint = &runnerv1.Checkpoint{
			FailedStep: "verify",
			HeadSHA:    strings.Repeat("a", 40),
			BaseRef:    "origin/HEAD",
			BaseSHA:    strings.Repeat("b", 40),
			Patch:      bytes.Repeat([]byte("p"), 3<<20),
			Worktree:   bytes.Repeat([]byte("w"), 1<<20),
		}
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) <= 8<<20 || len(body) > 16<<20 {
			t.Fatalf("expected realistic resumed payload between 8 MiB and 16 MiB, got %d bytes", len(body))
		}
		path := filepath.Join(t.TempDir(), "request.json")
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadRequest(path)
		if err != nil {
			t.Fatalf("ReadRequest rejected valid %d-byte resumed request: %v", len(body), err)
		}
		if got.ResumeFromStep != "verify" || len(got.Files["prompts/large.md"]) != 4<<20 {
			t.Fatalf("decoded request files/resume mismatch: resume=%q fileLen=%d", got.ResumeFromStep, len(got.Files["prompts/large.md"]))
		}
		if got.Checkpoint == nil || len(got.Checkpoint.Patch) != 3<<20 || len(got.Checkpoint.Worktree) != 1<<20 {
			t.Fatalf("decoded checkpoint mismatch")
		}
	})

	t.Run("rejects request larger than 16 MiB", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "request.json")
		oversize := `"` + strings.Repeat("x", 16<<20) + `"`
		if err := os.WriteFile(path, []byte(oversize), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ReadRequest(path)
		if err == nil || !strings.Contains(err.Error(), "size limit") {
			t.Fatalf("expected size limit error, got %v", err)
		}
	})
}

func TestRunInsideWithoutAnyGitHubTokenFails(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	result := RunInside(t.Context(), runnerv1.RunRequest{Repository: "owner/repo"}, t.TempDir(), t.TempDir(), t.TempDir())
	if result.State != StateFailed || !strings.Contains(result.Error, "GH_TOKEN") {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunInsideThatRunsOutOfTimeBeforeItsStepsTimesOut(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	ctx, cancel := context.WithDeadline(t.Context(), time.Now())
	defer cancel()
	result := RunInside(ctx, runnerv1.RunRequest{Repository: "owner/repo"}, t.TempDir(), t.TempDir(), t.TempDir())
	if result.State != StateTimedOut || result.Error == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunInsideWithoutARepositoryNeedsNoTokenAndShowsHowItStarted(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv(WarmEnv, "Warm workspace 3f2a91c (built in 2s)")
	request := stepsRequest(runnerv1.Step{Name: "setup", Run: `test -z "${TSUNE_WARM:-}"`})
	request.Repository, request.Vars = "", nil
	runtime := t.TempDir()
	result := RunInside(t.Context(), request, t.TempDir(), t.TempDir(), runtime)
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if output := stepOutput(t, filepath.Join(runtime, "runs", request.RunID, "events.jsonl"), "setup"); output != "Warm workspace 3f2a91c (built in 2s)\n" {
		t.Fatalf("the setup step printed %q", output)
	}
}

func TestInsideEnvironmentDropsHomeTokensAndClusterDetails(t *testing.T) {
	environ := []string{"PATH=/bin", "HOME=/x", "GH_TOKEN=g", "GITHUB_TOKEN=g", "TSUNE_FORGE_AGENT_TOKEN=a", "ANTHROPIC_API_KEY=a", "AWS_REGION=r", "KUBERNETES_SERVICE_HOST=10.0.0.1", "GIT_DIR=/other", "TSUNE_WARM=Warm workspace 3f2a91c"}
	if got := strings.Join(insideEnvironment(environ), " "); got != "PATH=/bin ANTHROPIC_API_KEY=a AWS_REGION=r" {
		t.Fatalf("environment = %s", got)
	}
}

func TestRunInsideGivesStepsTheAgentsTokenItWasPassed(t *testing.T) {
	for _, passed := range []string{"read-token", ""} {
		t.Setenv("GH_TOKEN", "write-token")
		t.Setenv("TSUNE_READ_TOKEN", "the-containers-own")
		t.Setenv("TSUNE_FORGE_AGENT_TOKEN", passed)
		request := stepsRequest(runnerv1.Step{Name: "publish", Run: `test "$GH_TOKEN" = write-token && test "${TSUNE_FORGE_AGENT_TOKEN:-}" = "` + passed + `"`})
		if result := RunInside(t.Context(), request, t.TempDir(), t.TempDir(), t.TempDir()); result.State != StateSucceeded {
			t.Errorf("passed %q: result = %+v", passed, result)
		}
	}
}

func TestWriteResultReplacesTheResultWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := os.WriteFile(path, []byte("an earlier result"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := NewResultKey()
	if err := WriteResult(path, key, runnerv1.Completion{State: StateSucceeded, Report: &runnerv1.Report{Summary: "Done"}}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := OpenResult(body, key)
	if err != nil || result.State != StateSucceeded || result.Report.Summary != "Done" {
		t.Fatalf("result = %s, err = %v", body, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("the directory holds %d files, want only the result", len(entries))
	}
}

func TestAResultKeepsAllThatTheRunReported(t *testing.T) {
	want := runnerv1.Completion{
		State:       StateWaiting,
		Report:      &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done"},
		Tokens:      new(int64(7)),
		Cost:        new(0.25),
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
			{Name: "spec", Kind: "step", State: StateSucceeded, Tokens: new(int64(7)), Cost: new(0.25)},
			{Name: "approve-spec", Kind: "gate", State: runnerv1.StageWaiting},
		},
	}
	key := NewResultKey()
	body, err := key.Seal(want)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenResult(body, key); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, err = %v\nwant %+v", got, err, want)
	}
}

func TestARunnerAndAnImageOfDifferentVersionsRunNoStep(t *testing.T) {
	if result := RunInside(t.Context(), runnerv1.RunRequest{RunID: testRunID}, t.TempDir(), t.TempDir(), t.TempDir()); result.State != StateFailed || !strings.Contains(result.Error, "different versions of Tsune") {
		t.Errorf("an image with the request of an older runner = %+v", result)
	}
	var old struct {
		Steps []runnerv1.Step `json:"steps"`
	}
	request := stepsRequest(runnerv1.Step{Name: "never", Run: "exit 99"})
	if body, err := json.Marshal(request); err != nil || json.Unmarshal(body, &old) != nil || len(old.Steps) != 0 {
		t.Fatalf("an older image finds the steps %+v in %s", old.Steps, body)
	}
	if result := FromImage(request, runnerv1.Completion{State: StateFailed, Error: "the pipeline has no steps"}); !strings.Contains(result.Error, "different versions of Tsune") {
		t.Errorf("the answer of an older image = %+v", result)
	}
	if result := FromImage(request, runnerv1.Completion{State: StateFailed, Error: "step never: x"}); result.Error != "step never: x" {
		t.Errorf("the answer of an image = %+v", result)
	}
}
