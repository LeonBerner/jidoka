package examples

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func runCheckoutScript(t *testing.T, failCount int, leaveGarbage bool, env ...string) (string, int, []byte, error) {
	t.Helper()
	binDir := t.TempDir()
	workDir := t.TempDir()
	stateFile := filepath.Join(binDir, "attempts")
	branchFile := filepath.Join(binDir, "branch")

	// Fake jidoka checkout that fails failCount times before succeeding.
	garbageLine := ""
	if leaveGarbage {
		garbageLine = "mkdir -p .git && echo partial > .git/HEAD\n"
	}
	jidokaScript := "#!/bin/sh\n" +
		"set -e\n" +
		"[ \"$1\" = checkout ] || { echo \"unexpected jidoka $*\" >&2; exit 2; }\n" +
		"n=0\n" +
		"[ -f \"" + stateFile + "\" ] && n=$(cat \"" + stateFile + "\")\n" +
		"n=$((n + 1))\n" +
		"echo \"$n\" > \"" + stateFile + "\"\n" +
		"if [ \"$n\" -le " + string(rune('0'+failCount)) + " ]; then\n" +
		garbageLine +
		"  echo \"transient clone error $n\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"if [ -n \"$(ls -A .)\" ]; then\n" +
		"  echo \"destination path '.' already exists and is not an empty directory\" >&2\n" +
		"  exit 128\n" +
		"fi\n" +
		"mkdir -p .git\n" +
		"echo cloned > README.md\n"
	if err := os.WriteFile(filepath.Join(binDir, "jidoka"), []byte(jidokaScript), 0o700); err != nil {
		t.Fatal(err)
	}

	// Fake git that records git switch calls, with the start point when there
	// is one, and has every commit asked about.
	gitScript := "#!/bin/sh\n" +
		"if [ \"$1\" = switch ] && [ \"$2\" = -c ]; then\n" +
		"  echo \"$3 $4\" > \"" + branchFile + "\"\n" +
		"  exit 0\n" +
		"fi\n" +
		"[ \"$1\" = cat-file ] && exit 0\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(gitScript), 0o700); err != nil {
		t.Fatal(err)
	}

	scriptPath, err := filepath.Abs(filepath.Join("factory", "scripts", "checkout.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", scriptPath)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"JIDOKA_REPO=owner/repo",
		"JIDOKA_BRANCH=jidoka/j_1",
		"JIDOKA_CLONE_RETRY_DELAY=0",
	)
	cmd.Env = append(cmd.Env, env...)
	output, runErr := cmd.CombinedOutput()

	attempts := 0
	if raw, err := os.ReadFile(stateFile); err == nil {
		for _, ch := range strings.TrimSpace(string(raw)) {
			if ch >= '0' && ch <= '9' {
				attempts = attempts*10 + int(ch-'0')
			}
		}
	}
	branchBytes, _ := os.ReadFile(branchFile)
	return strings.TrimSpace(string(branchBytes)), attempts, output, runErr
}

func TestCheckoutRetriesTransientCloneFailures(t *testing.T) {
	branch, attempts, output, err := runCheckoutScript(t, 2, true)
	if err != nil {
		t.Fatalf("checkout.sh failed after 2 transient errors: %v\noutput:\n%s", err, output)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3\noutput:\n%s", attempts, output)
	}
	if branch != "jidoka/j_1" {
		t.Fatalf("branch = %q, want jidoka/j_1", branch)
	}
}

func TestCheckoutGivesUpAfterThreeCloneFailures(t *testing.T) {
	_, attempts, output, err := runCheckoutScript(t, 5, false)
	if err == nil {
		t.Fatalf("expected checkout.sh to fail after 3 attempts, output:\n%s", output)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3\noutput:\n%s", attempts, output)
	}
}

func TestCheckoutSucceedsOnFirstAttempt(t *testing.T) {
	branch, attempts, output, err := runCheckoutScript(t, 0, false)
	if err != nil {
		t.Fatalf("checkout.sh failed: %v\noutput:\n%s", err, output)
	}
	if attempts != 1 || branch != "jidoka/j_1" {
		t.Fatalf("attempts = %d, branch = %q", attempts, branch)
	}
}

func TestCheckoutBranchesFromTheJobsBaseCommit(t *testing.T) {
	sha := strings.Repeat("a", 40)
	branch, _, output, err := runCheckoutScript(t, 0, false, "JIDOKA_BASE_SHA="+sha, "JIDOKA_BASE_REF="+sha)
	if err != nil {
		t.Fatalf("checkout.sh failed: %v\noutput:\n%s", err, output)
	}
	if branch != "jidoka/j_1 "+sha {
		t.Fatalf("switched to %q, want jidoka/j_1 from %s", branch, sha)
	}
}

// jidoka checkout ends an eval job's clone at its base commit, with its base
// branch there, so the script fetches no later tip of that branch. The fake
// git fails every fetch.
func TestAnEvalJobFetchesNoBaseBranch(t *testing.T) {
	sha := strings.Repeat("a", 40)
	branch, _, output, err := runCheckoutScript(t, 0, false, "JIDOKA_BASE_SHA="+sha, "JIDOKA_BASE_BRANCH=release")
	if err != nil {
		t.Fatalf("checkout.sh failed: %v\noutput:\n%s", err, output)
	}
	if branch != "jidoka/j_1 "+sha {
		t.Fatalf("switched to %q, want jidoka/j_1 from %s", branch, sha)
	}
}

func TestAMergeGateRunChecksOutThePullRequestsHead(t *testing.T) {
	head, base := strings.Repeat("b", 40), strings.Repeat("a", 40)
	branch, _, output, err := runCheckoutScript(t, 0, false, "JIDOKA_HEAD_SHA="+head, "JIDOKA_BASE_SHA="+base)
	if err != nil {
		t.Fatalf("checkout.sh failed: %v\noutput:\n%s", err, output)
	}
	if branch != "jidoka/j_1 "+head {
		t.Fatalf("switched to %q, want jidoka/j_1 at the head %s", branch, head)
	}
}

// The shipped factory reaches the forge only through jidoka, so it works on
// any forge. A user's own factory may still call gh on GitHub.
func TestTheShippedFactoryNeverCallsGH(t *testing.T) {
	gh := regexp.MustCompile(`\bgh\b`)
	err := filepath.WalkDir("factory", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for number, line := range strings.Split(string(body), "\n") {
			if gh.MatchString(line) {
				t.Errorf("%s:%d calls gh: %s", path, number+1, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
