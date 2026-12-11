package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/lessons"
)

// lessonsControl is a lessons pass's control directory: an input with one
// person's correction on each of jobs jobs, and groups that put them all in
// one lesson.
func lessonsControl(t *testing.T, jobs int) string {
	t.Helper()
	control := t.TempDir()
	input := lessons.Input{Config: lessons.Defaults, MergedJobs: lessons.Defaults.MinMergedJobs}
	group := lessons.Group{Statement: "Wrap errors with context.", Change: lessons.Rule}
	for job := range jobs {
		id := fmt.Sprintf("ev_%d", job)
		input.Evidence = append(input.Evidence, lessons.Evidence{ID: id, JobID: fmt.Sprintf("j_%d", job), Repo: "owner/app", Kind: lessons.Comment, Author: "alice", At: time.Now().Add(-time.Hour), Quote: "Wrap the error."})
		group.Evidence = append(group.Evidence, id)
	}
	for name, value := range map[string]any{runnerv1.LessonsInputFile: input, runnerv1.LessonGroupsFile: []lessons.Group{group}} {
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(control, name), string(body))
	}
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_JOB_ID", "j_pass")
	return control
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func lessonsCommand(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := Execute(t.Context(), append([]string{"lessons"}, args...), strings.NewReader(""), &stdout, &stderr, "test")
	return code, stdout.String() + stderr.String()
}

func TestAPassWithNoQualifyingLessonBriefsNoAgentAndOpensNothing(t *testing.T) {
	control := lessonsControl(t, 2)
	if code, output := lessonsCommand(t, "plan"); code != 0 {
		t.Fatalf("plan exited %d: %s", code, output)
	}
	if _, err := os.Stat(filepath.Join(control, lessonsBrief)); !os.IsNotExist(err) {
		t.Fatalf("a pass with nothing to propose briefed the agent: %v", err)
	}
	if result, _ := os.ReadFile(filepath.Join(control, "result.md")); !strings.Contains(string(result), "No lesson qualified") {
		t.Fatalf("result.md = %q", result)
	}
	if code, output := lessonsCommand(t, "pr"); code != 0 {
		t.Fatalf("pr exited %d with nothing to propose: %s", code, output)
	}
}

func TestAPassThatQualifiesBriefsTheAgentWithTheLessonsFolder(t *testing.T) {
	control := lessonsControl(t, 3)
	if code, output := lessonsCommand(t, "plan"); code != 0 {
		t.Fatalf("plan exited %d: %s", code, output)
	}
	brief, err := os.ReadFile(filepath.Join(control, lessonsBrief))
	if err != nil || !strings.Contains(string(brief), "- Folder: factory/projects/owner/app/") {
		t.Fatalf("brief = %q, %v", brief, err)
	}
}

func TestAPassRefusesABranchThatChangesMoreThanTheFactory(t *testing.T) {
	lessonsControl(t, 3)
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		command.Dir = repo
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	git("init", "--quiet", "--initial-branch=main")
	git("commit", "--quiet", "--allow-empty", "-m", "init")
	git("switch", "--quiet", "-c", "jidoka/j_pass")
	writeTestFile(t, filepath.Join(repo, "factory", "prompts", "rules.md"), "- Wrap errors with context.\n")
	writeTestFile(t, filepath.Join(repo, "config.yaml"), "github:\n  auto_merge: true\n")
	git("add", "-A")
	git("commit", "--quiet", "-m", "Propose lessons")
	t.Chdir(repo)
	t.Setenv("JIDOKA_BASE_REF", "main")
	code, output := lessonsCommand(t, "pr")
	if code == 0 || !strings.Contains(output, "config.yaml, outside factory/") {
		t.Fatalf("pr exited %d: %s", code, output)
	}
}
