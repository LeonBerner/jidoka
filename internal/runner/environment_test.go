package runner

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
)

func TestExecuteUsesOnlyTheGivenEnvironment(t *testing.T) {
	t.Setenv("JIDOKA_PARENT_SECRET", "must-not-leak")
	var stdout bytes.Buffer
	_, err := Execute(t.Context(), Options{
		Environment:   []string{"PATH=" + os.Getenv("PATH"), "GH_TOKEN=for-the-agent", "GIT_CONFIG_COUNT=1"},
		Prompt:        testPrompt,
		Command:       Command{Name: "plan", Args: []string{"/bin/sh", "-c", "cat >/dev/null; env"}, Timeout: testTimeout},
		Directory:     newGitRepository(t),
		DataDirectory: t.TempDir(),
		Stdout:        &stdout,
		Stderr:        io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	output := stdout.String()
	if strings.Contains(output, "must-not-leak") {
		t.Fatalf("parent environment leaked: %s", output)
	}
	for _, want := range []string{"GH_TOKEN=for-the-agent", "GIT_CONFIG_COUNT=1", "JIDOKA_RUN_ID="} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %s in: %s", want, output)
		}
	}
}

func TestAnEvalJobsAgentStepRunsWithoutTheForgeToken(t *testing.T) {
	jidoka := filepath.Join(t.TempDir(), "jidoka")
	if err := os.WriteFile(jidoka, []byte("#!/bin/sh\nenv > \"$JIDOKA_DIR/$1-$2.env\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for base, agentGetsToken := range map[string]bool{strings.Repeat("a", 40): false, "": true} {
		request := stepsRequest(
			runnerv1.Step{Name: "implement", Run: "jidoka agent implement"},
			runnerv1.Step{Name: "publish", Run: "jidoka push && jidoka agent publish"},
		)
		request.BaseSHA = base
		root := t.TempDir()
		workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "the-token", Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home"), Jidoka: jidoka})
		if err != nil {
			t.Fatal(err)
		}
		if result := RunSteps(t.Context(), request, workspace, t.TempDir()); result.State != StateSucceeded {
			t.Fatalf("result = %+v", result)
		}
		for file, wantToken := range map[string]bool{"agent-implement.env": agentGetsToken, "push-.env": true, "agent-publish.env": true} {
			environment, err := os.ReadFile(filepath.Join(workspace.Control, file))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range forgeauth.TokenVariables {
				if got := strings.Contains("\n"+string(environment), "\n"+name+"=the-token\n"); got != wantToken {
					t.Errorf("base %q: %s has %s: %v, want %v", base, file, name, got, wantToken)
				}
			}
		}
	}
}

func TestAnAgentStepGetsTheTokenThatOnlyReads(t *testing.T) {
	jidoka := filepath.Join(t.TempDir(), "jidoka")
	if err := os.WriteFile(jidoka, []byte("#!/bin/sh\nenv > \"$JIDOKA_DIR/$1-$2.env\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"", strings.Repeat("a", 40)} {
		request := stepsRequest(
			runnerv1.Step{Name: "implement", Run: "jidoka agent implement"},
			runnerv1.Step{Name: "publish", Run: "jidoka push && jidoka agent publish"},
		)
		request.BaseSHA = base
		root := t.TempDir()
		workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "write-token", AgentToken: "read-token", Environment: []string{"PATH=" + os.Getenv("PATH"), forgeauth.AgentTokenEnv + "=runners-own"}, Home: filepath.Join(root, "home"), Jidoka: jidoka})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(workspace.SecretNames, forgeauth.AgentTokenEnv) {
			t.Errorf("the run's output may show %s", forgeauth.AgentTokenEnv)
		}
		if result := RunSteps(t.Context(), request, workspace, t.TempDir()); result.State != StateSucceeded {
			t.Fatalf("result = %+v", result)
		}
		implement := "read-token"
		if base != "" {
			implement = ""
		}
		for file, want := range map[string]struct{ token, agent string }{
			"agent-implement.env": {implement, ""},
			"push-.env":           {"write-token", "read-token"},
		} {
			environment, err := os.ReadFile(filepath.Join(workspace.Control, file))
			if err != nil {
				t.Fatal(err)
			}
			held := map[string]string{}
			for line := range strings.Lines(string(environment)) {
				name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
				held[name] = value
			}
			for _, name := range forgeauth.TokenVariables {
				if held[name] != want.token {
					t.Errorf("base %q: %s has %s=%q, want %q", base, file, name, held[name], want.token)
				}
			}
			if held[forgeauth.AgentTokenEnv] != want.agent {
				t.Errorf("base %q: %s has %s=%q, want %q", base, file, forgeauth.AgentTokenEnv, held[forgeauth.AgentTokenEnv], want.agent)
			}
		}
	}
}

func TestSanitizedEnvironmentRemovesRepositoryOverrides(t *testing.T) {
	joined := strings.Join(sanitizedEnvironment([]string{"PATH=/bin", "GIT_DIR=/other", "GIT_WORK_TREE=/other", "GIT_CONFIG_KEY_0=x", "GH_TOKEN=kept"}), "\n")
	if joined != "PATH=/bin\nGH_TOKEN=kept" {
		t.Fatalf("environment = %q", joined)
	}
}

func TestAStepGetsTheIssueItsJobWorksOn(t *testing.T) {
	for issue, want := range map[string]string{"#12": "JIDOKA_ISSUE=#12", "ENG-123": "JIDOKA_ISSUE=ENG-123", "": ""} {
		environment, err := stepEnvironment(WorkspaceOptions{Request: runnerv1.RunRequest{JobID: "j_1", Issue: issue}, Home: t.TempDir()}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, entry := range environment {
			if strings.HasPrefix(entry, "JIDOKA_ISSUE=") {
				got = entry
			}
		}
		if got != want {
			t.Fatalf("issue %q gives %q, want %q", issue, got, want)
		}
	}
}

func TestAStepGetsTheIssueItsWorkIsPartOfAndItsParentJob(t *testing.T) {
	request := runnerv1.RunRequest{JobID: "j_1", PartOf: "acme/home#12", JobURL: "https://jidoka.example.com/#/jobs/j_1", ParentJobURL: "https://jidoka.example.com/#/jobs/j_0"}
	environment, err := stepEnvironment(WorkspaceOptions{Request: request, Home: t.TempDir()}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"JIDOKA_PART_OF=acme/home#12", "JIDOKA_JOB_URL=https://jidoka.example.com/#/jobs/j_1", "JIDOKA_PARENT_JOB_URL=https://jidoka.example.com/#/jobs/j_0"} {
		if !slices.Contains(environment, want) {
			t.Fatalf("environment lacks %q: %q", want, environment)
		}
	}
	environment, err = stepEnvironment(WorkspaceOptions{Request: runnerv1.RunRequest{JobID: "j_1"}, Home: t.TempDir()}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range environment {
		if strings.HasPrefix(entry, "JIDOKA_PART_OF=") || strings.HasPrefix(entry, "JIDOKA_JOB_URL=") || strings.HasPrefix(entry, "JIDOKA_PARENT_JOB_URL=") {
			t.Fatalf("a job with neither got %q", entry)
		}
	}
}

func TestAStepGetsThePullRequestOfItsJobOnlyWhenTheJobRecordedOne(t *testing.T) {
	for number, want := range map[int]string{42: "JIDOKA_PR=42", 0: ""} {
		environment, err := stepEnvironment(WorkspaceOptions{Request: runnerv1.RunRequest{JobID: "j_1", PullRequest: number}, Home: t.TempDir()}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, entry := range environment {
			if strings.HasPrefix(entry, "JIDOKA_PR=") {
				got = entry
			}
		}
		if got != want {
			t.Fatalf("pull request %d gives %q, want %q", number, got, want)
		}
	}
}

func TestAStepGetsThePullRequestItsEvalJobReplaysOnlyWhenItsRunHasOne(t *testing.T) {
	for number, want := range map[int]string{7: "JIDOKA_REPLAY_PR=7", 0: ""} {
		environment, err := stepEnvironment(WorkspaceOptions{Request: runnerv1.RunRequest{JobID: "j_1", ReplayPR: number}, Home: t.TempDir()}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, entry := range environment {
			if strings.HasPrefix(entry, "JIDOKA_REPLAY_PR=") {
				got = entry
			}
		}
		if got != want {
			t.Fatalf("pull request %d gives %q, want %q", number, got, want)
		}
	}
}

func TestAStepGetsWhoStartedItsJobOnlyWhenTheRunSays(t *testing.T) {
	for _, test := range []struct {
		by   *runnerv1.StartedBy
		want []string
	}{
		{nil, nil},
		{&runnerv1.StartedBy{Login: "ana", Email: "5+ana@users.noreply.github.com", From: "from the web app"},
			[]string{"JIDOKA_STARTED_BY=ana", "JIDOKA_STARTED_BY_EMAIL=5+ana@users.noreply.github.com", "JIDOKA_STARTED_FROM=from the web app"}},
	} {
		environment, err := stepEnvironment(WorkspaceOptions{Request: runnerv1.RunRequest{JobID: "j_1", StartedBy: test.by}, Home: t.TempDir()}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		got := slices.DeleteFunc(environment, func(entry string) bool { return !strings.HasPrefix(entry, "JIDOKA_STARTED_") })
		if !slices.Equal(got, test.want) {
			t.Fatalf("environment = %q, want %q", got, test.want)
		}
	}
}

func TestAForkedJobsStepsGetTheCommitToStartFromAndKeepTheirBaseBranch(t *testing.T) {
	start := strings.Repeat("a", 40)
	request := stepsRequest(runnerv1.Step{Name: "show", Run: "env"})
	request.StartSHA = start
	environment, err := stepEnvironment(WorkspaceOptions{Request: request, GitHubToken: "the-token"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(environment, "JIDOKA_START_SHA="+start) || !slices.Contains(environment, "JIDOKA_BASE_REF=origin/HEAD") {
		t.Errorf("environment = %q", environment)
	}
	request.StartSHA = "main"
	if _, err := stepEnvironment(WorkspaceOptions{Request: request, GitHubToken: "the-token"}, t.TempDir()); err == nil {
		t.Error("a start commit that is not a full SHA was accepted")
	}
}
