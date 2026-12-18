package cli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func runGitCLI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester",
		"GIT_AUTHOR_EMAIL=tester@example.test",
		"GIT_COMMITTER_NAME=tester",
		"GIT_COMMITTER_EMAIL=tester@example.test",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestPushAndGateUseJidokaBaseRef(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	runGitCLI(t, root, "init", "--bare", "--initial-branch=main", bare)

	// With no push getting through, `jidoka push` saves change.patch.
	hookPath := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hookPath, []byte("#!/bin/sh\nwhile read old new ref; do\n  case \"$ref\" in refs/heads/jidoka/*) echo 'remote: rejected for test' >&2; exit 1;; esac\ndone\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	seed := filepath.Join(root, "seed")
	runGitCLI(t, root, "clone", "--quiet", bare, seed)
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, seed, "add", "README.md")
	runGitCLI(t, seed, "commit", "-m", "Initial main commit")
	runGitCLI(t, seed, "push", "-u", "origin", "main")

	// The workflow file and merge-policy edit already on develop must not count as the job's
	// change.
	runGitCLI(t, seed, "switch", "-c", "develop")
	if err := os.MkdirAll(filepath.Join(seed, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, ".github", "workflows", "ci.yml"), []byte("name: ci\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "develop.txt"), []byte("develop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, seed, "add", ".")
	runGitCLI(t, seed, "commit", "-m", "Develop base commit")
	runGitCLI(t, seed, "push", "-u", "origin", "develop")

	work := filepath.Join(root, "work")
	runGitCLI(t, root, "clone", "--quiet", bare, work)
	runGitCLI(t, work, "switch", "--no-track", "-c", "jidoka/j_base", "origin/develop")
	if err := os.WriteFile(filepath.Join(work, "feature.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, work, "add", "feature.txt")
	runGitCLI(t, work, "commit", "-m", "Feature commit")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}

	control := t.TempDir()
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_BASE_BRANCH", "develop")
	t.Setenv("JIDOKA_BASE_REF", "origin/develop")

	// The saved change.patch holds the change against origin/develop only.
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"push"}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 {
		t.Fatalf("expected push to fail, stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
	patchBytes, err := os.ReadFile(filepath.Join(control, runnerv1.PatchFile))
	if err != nil {
		t.Fatalf("read saved patch: %v", err)
	}
	patch := string(patchBytes)
	if !strings.Contains(patch, "Feature commit") {
		t.Fatalf("patch missing Feature commit:\n%s", patch)
	}
	if strings.Contains(patch, "Develop base commit") {
		t.Fatalf("patch must not include commits already on origin/develop:\n%s", patch)
	}

	// The tripwire defaults to JIDOKA_BASE_REF (origin/develop), so ci.yml, which
	// is already on develop, does not trip it.
	if err := os.WriteFile(filepath.Join(control, "merge-gate.json"), []byte(`{"decision":"approve","risk":"low","reason":"Safe feature."}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := Execute(t.Context(), []string{"gate", "--tripwire"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("gate --tripwire failed: code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "approve (low)") {
		t.Fatalf("gate output = %q, want approve (low)", stdout.String())
	}

	if err := os.WriteFile(filepath.Join(work, ".github", "workflows", "pr.yml"), []byte("name: pr\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, work, "add", ".github/workflows/pr.yml")
	runGitCLI(t, work, "commit", "-m", "Touch workflow")
	stdout.Reset()
	stderr.Reset()
	if code := Execute(t.Context(), []string{"gate", "--tripwire"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("gate --tripwire failed: code=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "human_review (high)") || !strings.Contains(stdout.String(), ".github/workflows/pr.yml") {
		t.Fatalf("gate output = %q, want tripwire human_review for pr.yml", stdout.String())
	}
}

func TestAgentTurnIncludesCustomBaseBranchWhenSet(t *testing.T) {
	control := t.TempDir()
	for path, body := range map[string]string{
		"agents/publish.md": "---\nharness: claude\n---\nOpen a PR.\n",
		"prompt.md":         "Ship it.",
	} {
		full := filepath.Join(control, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JIDOKA_REPO", "owner/repo")
	t.Setenv("JIDOKA_BRANCH", "jidoka/j_9")
	t.Setenv("JIDOKA_BASE_BRANCH", "release/1.2")
	t.Setenv("JIDOKA_BASE_REF", "origin/release/1.2")
	t.Setenv("JIDOKA_HARNESS", "")
	t.Setenv("JIDOKA_MODEL", "")
	t.Setenv("JIDOKA_EFFORT", "")
	t.Setenv("JIDOKA_ADVISOR", "")

	system, _, _, err := agentTurn(control, "publish", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "The target base branch is release/1.2 (base ref: origin/release/1.2).") {
		t.Fatalf("system prompt missing custom base branch context:\n%s", system)
	}
}
