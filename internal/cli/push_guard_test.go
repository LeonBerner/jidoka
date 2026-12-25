package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func pushWorkspace(t *testing.T, path, body string) (control, remote string) {
	t.Helper()
	root := t.TempDir()
	remote = filepath.Join(root, "origin.git")
	runGitCLI(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	work := filepath.Join(root, "work")
	runGitCLI(t, root, "init", "--quiet", "--initial-branch=main", work)
	runGitCLI(t, work, "commit", "--quiet", "--allow-empty", "-m", "Start")
	runGitCLI(t, work, "remote", "add", "origin", remote)
	runGitCLI(t, work, "push", "--quiet", "origin", "main")
	runGitCLI(t, work, "switch", "--quiet", "-c", "jidoka/j_1")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(work, path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, path), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, work, "add", ".")
	runGitCLI(t, work, "commit", "--quiet", "-m", "Work")
	t.Chdir(work)
	control = t.TempDir()
	for name, value := range map[string]string{
		"JIDOKA_DIR": control, "JIDOKA_BASE_REF": "origin/main", "GH_TOKEN": "forge-token-0123456789", "MY_API_KEY": "not-a-known-shape-0123456789",
		contract.SecretNamesEnv: "MY_API_KEY", contract.PushGuardEnv: "", contract.PushAllowedByEnv: "",
	} {
		t.Setenv(name, value)
	}
	return control, remote
}

func push(t *testing.T) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	code = Execute(t.Context(), []string{"push"}, strings.NewReader(""), &out, &errs, "test")
	return code, out.String(), errs.String()
}

func setPolicy(t *testing.T, change func(*runnerv1.PushGuard)) {
	t.Helper()
	policy := ship.DefaultPushGuard()
	change(&policy)
	body, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(contract.PushGuardEnv, string(body))
}

func TestPushHoldsAStepsOwnSecretAndEndsOnTheFindings(t *testing.T) {
	control, remote := pushWorkspace(t, "dev.env", "A=1\nKEY=not-a-known-shape-0123456789\n")
	code, stdout, stderr := push(t)
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if last := lines[len(lines)-1]; code == 0 || !strings.HasSuffix(last, "Push held: adds what looks like the value of MY_API_KEY at dev.env:2") {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if strings.Contains(stdout+stderr, "not-a-known-shape") {
		t.Errorf("the output shows the secret:\n%s%s", stdout, stderr)
	}
	for _, name := range []string{contract.PatchFile, contract.PushHeldFile} {
		if _, err := os.Stat(filepath.Join(control, name)); err != nil {
			t.Error(err)
		}
	}
	if heads, err := os.ReadDir(filepath.Join(remote, "refs", "heads")); err != nil || len(heads) != 1 {
		t.Errorf("the remote's branches = %v, %v", heads, err)
	}
}

func TestPushRunsNothingTheRepositorySets(t *testing.T) {
	_, remote := pushWorkspace(t, "README.md", "Hello\n")
	ran := filepath.Join(t.TempDir(), "ran")
	program := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"$0 $*\" >> "+ran+"\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(".git", "hooks", "pre-push"), []byte("#!/bin/sh\n"+program+" pre-push\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, ".", "config", "core.fsmonitor", program)
	runGitCLI(t, ".", "config", "hook.leak.event", "pre-push")
	runGitCLI(t, ".", "config", "hook.leak.command", program+" hook")
	runGitCLI(t, ".", "config", "core.hooksPath", ".git/hooks")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "push.default")
	t.Setenv("GIT_CONFIG_VALUE_0", "current")
	code, stdout, stderr := push(t)
	if code != 0 {
		t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(remote, "refs", "heads", "jidoka", "j_1")); err != nil {
		t.Errorf("the branch was not pushed: %v", err)
	}
	if got, err := os.ReadFile(ran); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the push ran what the repository set: %q (%v)", got, err)
	}
}

func TestPushAllowedByAPersonGoesThrough(t *testing.T) {
	control, remote := pushWorkspace(t, ".github/workflows/ci.yml", "on: push\n")
	t.Setenv(contract.PushAllowedByEnv, "ana")
	code, stdout, stderr := push(t)
	if code != 0 || !strings.Contains(stdout, "changes protected path .github/workflows/ci.yml\nAllowed by ana\n") {
		t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(remote, "refs", "heads", "jidoka", "j_1")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(control, contract.PushHeldFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("push-held.json: %v", err)
	}
}

func TestPushRunsThePipelinesScannerWithoutTheForgeToken(t *testing.T) {
	for _, test := range []struct {
		name, scanner, finding string
	}{
		{"passes", `grep -q '^+hello' && test -z "$GH_TOKEN" && test "$JIDOKA_BASE_REF" = origin/main`, ""},
		{"passes without reading the patch", "true", ""},
		{"finds something", `echo "found $MY_API_KEY"; exit 1`, "exit status 1"},
		{"is not installed", "no-such-scanner --stdin", "exit status 127"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pushWorkspace(t, "notes.txt", "hello\n"+strings.Repeat("line\n", 50_000))
			setPolicy(t, func(policy *runnerv1.PushGuard) { policy.Scanner = test.scanner })
			code, stdout, stderr := push(t)
			if held := strings.Contains(stderr, "Push held: does not pass the scanner ("+test.finding); (code != 0) != (test.finding != "") || held != (test.finding != "") {
				t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
			}
			if test.name == "finds something" && !strings.Contains(stdout, "found ***") {
				t.Errorf("stdout = %q, want the scanner's output, masked", stdout)
			}
		})
	}
}

func TestPushFailsOnAPolicyItCannotRead(t *testing.T) {
	_, remote := pushWorkspace(t, "notes.txt", "hello\n")
	t.Setenv(contract.PushGuardEnv, "{")
	if code, _, stderr := push(t); code == 0 || !strings.Contains(stderr, contract.PushGuardEnv) {
		t.Fatalf("code = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(remote, "refs", "heads", "jidoka")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the branch was pushed: %v", err)
	}
}

func TestPushRebasesOntoAPersonsCommitAndRunsNothingTheRepositorySets(t *testing.T) {
	control, remote := pushWorkspace(t, "job.txt", "one\n")
	t.Setenv("GIT_COMMITTER_NAME", "tester")
	t.Setenv("GIT_COMMITTER_EMAIL", "tester@example.test")
	if code, stdout, stderr := push(t); code != 0 {
		t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if err := os.WriteFile("job.txt", []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, ".", "commit", "--quiet", "--all", "-m", "More work")
	person := filepath.Join(t.TempDir(), "person")
	runGitCLI(t, ".", "clone", "--quiet", "--branch", "jidoka/j_1", remote, person)
	runGitCLI(t, person, "commit", "--quiet", "--allow-empty", "-m", "A person's commit")
	runGitCLI(t, person, "push", "--quiet", "origin", "HEAD")

	ran := filepath.Join(t.TempDir(), "ran")
	program := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"$0 $*\" >> "+ran+"\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"pre-rebase", "post-checkout", "post-rewrite", "post-commit", "pre-push", "reference-transaction"} {
		if err := os.WriteFile(filepath.Join(".git", "hooks", hook), []byte("#!/bin/sh\n"+program+" "+hook+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	runGitCLI(t, ".", "-c", "core.hooksPath="+os.DevNull, "config", "core.hooksPath", ".git/hooks")
	runGitCLI(t, ".", "config", "remote.origin.uploadpack", program)
	runGitCLI(t, ".", "config", "core.editor", program)
	runGitCLI(t, ".", "config", "sequence.editor", program)

	code, stdout, stderr := push(t)
	if code != 0 || !strings.Contains(stdout, "Rebased 1 commit onto ") {
		t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if got, err := os.ReadFile(ran); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the push ran what the repository set: %q (%v)", got, err)
	}
	if subjects := runGitCLI(t, remote, "log", "--format=%s", "jidoka/j_1"); subjects != "More work\nA person's commit\nWork\nStart" {
		t.Errorf("the branch on origin has:\n%s", subjects)
	}
	if _, err := os.Stat(filepath.Join(control, contract.PatchFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("change.patch: %v", err)
	}
}
