package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// holdoutWorkspace makes a remote whose pull request 3 added sub/calc_test.go
// to the commit the repository started from, and an eval job's clone of it
// at that commit. It returns the clone and the commit.
func holdoutWorkspace(t *testing.T) (string, string) {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	runGitCLI(t, filepath.Dir(origin), "init", "--quiet", "--bare", "--initial-branch=main", origin)
	seed := t.TempDir()
	runGitCLI(t, seed, "init", "--quiet", "--initial-branch=main")
	if err := os.MkdirAll(filepath.Join(seed, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "sub", "token.txt"), []byte("fixture-forge-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, seed, "add", "--all")
	runGitCLI(t, seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Start")
	base := runGitCLI(t, seed, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(seed, "sub", "calc_test.go"), []byte("package sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, seed, "add", "--all")
	runGitCLI(t, seed, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Add a test")
	runGitCLI(t, seed, "push", "--quiet", origin, "main:refs/heads/main", "HEAD:refs/pull/3/head")
	runGitCLI(t, seed, "reset", "--quiet", "--hard", base)
	runGitCLI(t, seed, "push", "--quiet", "--force", origin, "main")

	clone := t.TempDir()
	runGitCLI(t, clone, "clone", "--quiet", origin, ".")
	return clone, base
}

// The held-out tests run the eval job's own code, so jidoka holdout runs them
// from the repository's root without the step's forge token, names the files
// in JIDOKA_HOLDOUT_FILES, and records a failure without failing the step.
func TestHoldoutRunsTheTestsFromTheRootWithoutTheTokenAndNeverFailsTheStep(t *testing.T) {
	clone, base := holdoutWorkspace(t)
	control := t.TempDir()
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_BASE_SHA", base)
	t.Setenv("JIDOKA_REPLAY_PR", "3")
	t.Setenv("JIDOKA_FORGE_TOKEN", "fixture-forge-token")
	t.Chdir(filepath.Join(clone, "sub"))
	var stdout, stderr bytes.Buffer
	command := `printf '%s|%s|%s' "$(pwd -P)" "${JIDOKA_FORGE_TOKEN:-none}" "$JIDOKA_HOLDOUT_FILES" > "$JIDOKA_DIR/seen"; cat sub/token.txt; exit 3`
	if code := Execute(t.Context(), []string{"holdout", "--", "sh", "-c", command}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("holdout exited %d: %s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Wrote holdout.json: the held-out tests failed with exit code 3") {
		t.Fatalf("output = %q", stdout.String())
	}
	root, err := filepath.EvalSymlinks(clone)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(filepath.Join(control, "seen"))
	if err != nil || string(seen) != root+"|none|sub/calc_test.go" {
		t.Fatalf("the tests saw %q, err = %v; want them run from %s without a token, with the held-out file", seen, err, root)
	}
	holdout, err := ship.ReadHoldout(control)
	if err != nil || holdout.Passed || holdout.ExitCode != 3 || !slices.Equal(holdout.Files, []string{"sub/calc_test.go"}) || !slices.Equal(holdout.Command, []string{"sh", "-c", command}) {
		t.Fatalf("holdout.json = %+v, err = %v", holdout, err)
	}
	if strings.Contains(holdout.Output, "fixture-forge-token") || !strings.Contains(holdout.Output, runnerv1.SecretMask) {
		t.Fatalf("the output kept = %q, want the token masked", holdout.Output)
	}
}

// Tests that run too long stop and count as failed, so a step's idle timeout
// never fails the run.
func TestHeldOutTestsThatRunTooLongFail(t *testing.T) {
	clone, base := holdoutWorkspace(t)
	control := t.TempDir()
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_BASE_SHA", base)
	t.Setenv("JIDOKA_REPLAY_PR", "3")
	t.Chdir(clone)
	var stdout, stderr bytes.Buffer
	started := time.Now()
	if code := Execute(t.Context(), []string{"holdout", "--timeout", "100ms", "--", "sleep", "30"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("holdout exited %d: %s%s", code, stdout.String(), stderr.String())
	}
	holdout, err := ship.ReadHoldout(control)
	if err != nil || holdout.Passed || holdout.ExitCode != -1 || !strings.Contains(holdout.Output, "stopped the command after 100ms") || time.Since(started) > 20*time.Second {
		t.Fatalf("holdout.json = %+v, err = %v, after %s", holdout, err, time.Since(started))
	}
}

// Outside an eval job there is nothing to hold out, and jidoka holdout writes
// nothing, so a pipeline can keep the step for every job.
func TestHoldoutDoesNothingOutsideAnEvalJob(t *testing.T) {
	control := t.TempDir()
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_BASE_SHA", "")
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"holdout", "--", "false"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("holdout exited %d: %s%s", code, stdout.String(), stderr.String())
	}
	if _, err := ship.ReadHoldout(control); err != ship.ErrNoHoldout {
		t.Fatalf("read = %v, want no holdout.json", err)
	}
}
