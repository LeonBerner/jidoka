package runner

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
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
