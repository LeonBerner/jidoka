package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"golang.org/x/sys/unix"
)

// The merge step runs git in a workspace that an agent prepared. So nothing
// that it starts may inherit the hand-off and write a pull request of its own.
func TestNothingJidokaMergeStartsGetsTheHandoff(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	// The runner passes the hand-off open across exec, as a dup is and
	// os.Pipe's descriptors are not. The hand-off owns the dup. It is 100 or
	// above. A shell saves stdout on the lowest free descriptor from 10 before
	// it redirects a command, and a write to that one would succeed.
	fd, err := unix.FcntlInt(writer.Fd(), unix.F_DUPFD, 100)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runnerv1.HandoffFDEnv, strconv.Itoa(fd))
	opened, ok := handoff().(*os.File)
	if !ok {
		t.Fatal("no hand-off")
	}
	defer opened.Close()
	child := exec.Command("/bin/sh", "-c", `printf forged >&"$1"`, "sh", strconv.Itoa(fd))
	if err := child.Run(); err == nil {
		t.Fatal("a child of jidoka merge wrote to the hand-off")
	}
}

// A formal check runs the change's own code. So jidoka verify runs it from the
// repository's root, wherever the step stands, and without the forge token.
func TestVerifyRunsEachCheckFromTheRootWithoutTheForgeToken(t *testing.T) {
	repo := t.TempDir()
	commit := func(message string) {
		runGitCLI(t, repo, "add", "--all")
		runGitCLI(t, repo, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", message)
	}
	runGitCLI(t, repo, "init", "--quiet", "--initial-branch=main")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("sub/state.txt", "safe\n")
	commit("Start")
	write(".jidoka/verify/state/SKILL.md", "---\nname: state\ndescription: Use when changing the state.\ntool: sh\n"+
		`command: printf '%s|%s|%s' "$(pwd -P)" "${JIDOKA_FORGE_TOKEN:-none}" "${GH_TOKEN:-none}" > "$JIDOKA_DIR/seen"`+
		"\ncovers:\n  - sub/state.txt\nsync_commit: "+runGitCLI(t, repo, "rev-parse", "HEAD")+"\n---\nProperty: the state is safe.\n")
	commit("Check")
	runGitCLI(t, repo, "switch", "--quiet", "-c", "jidoka/j_1")
	write("sub/state.txt", "unsafe\n")
	commit("Change")

	control := t.TempDir()
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_BASE_REF", "main")
	t.Setenv("JIDOKA_FORGE_TOKEN", "secret")
	t.Setenv("GH_TOKEN", "secret")
	t.Chdir(filepath.Join(repo, "sub"))
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"verify"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("verify exited %d: %s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Wrote verify.json: 0 passed, 0 failed, 1 drifted") {
		t.Fatalf("output = %q", stdout.String())
	}
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(filepath.Join(control, "seen"))
	if err != nil || string(seen) != root+"|none|none" {
		t.Fatalf("the check saw %q, err = %v; want it run from %s without a token", seen, err, root)
	}
}

// The job's result is the last line a failed step writes to stderr, so it has
// to name the checks, whatever they print.
func TestCheckNamesTheFailedChecksAndHidesTheForgeToken(t *testing.T) {
	repo := t.TempDir()
	runGitCLI(t, repo, "init", "--quiet", "--initial-branch=main")
	if err := os.MkdirAll(filepath.Join(repo, ".jidoka"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	declared := `checks:
  - name: env
    command: printf '%s|%s|%s|%s' "$(pwd -P)" "${JIDOKA_FORGE_TOKEN:-none}" "${GH_TOKEN:-none}" "${GITHUB_TOKEN:-none}" > "$JIDOKA_DIR/seen"
  - name: lint
    command: echo "lint says $DEPLOY_KEY" >&2; exit 4
  - name: unit
    command: kill -9 $$
`
	if err := os.WriteFile(filepath.Join(repo, ".jidoka", "checks.yaml"), []byte(declared), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, repo, "add", "--all")
	runGitCLI(t, repo, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Start")

	control := t.TempDir()
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv("JIDOKA_BASE_REF", "main")
	for _, name := range []string{"JIDOKA_FORGE_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"} {
		t.Setenv(name, "secret-token")
	}
	t.Setenv(runnerv1.SecretNamesEnv, "DEPLOY_KEY")
	t.Setenv("DEPLOY_KEY", "open-sesame")
	t.Chdir(filepath.Join(repo, "sub"))
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"check"}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 {
		t.Fatalf("check passed: %s", stdout.String())
	}
	if got := stderr.String(); got != "jidoka: 2 of 3 repository checks failed: lint, unit\n" {
		t.Fatalf("stderr = %q", got)
	}
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(filepath.Join(control, "seen"))
	if err != nil || string(seen) != root+"|none|none|none" {
		t.Fatalf("the check saw %q, err = %v; want it run from %s without a token", seen, err, root)
	}
	written, err := os.ReadFile(filepath.Join(control, "checks.json"))
	if err != nil || !strings.Contains(string(written), `"output": "lint says ***\n"`) || !strings.Contains(string(written), `"exit_code": 4`) {
		t.Fatalf("checks.json = %s, err = %v", written, err)
	}
}

func TestACheckPassesThoughWhatItStartedHoldsItsOutput(t *testing.T) {
	previous := checkWaitDelay
	checkWaitDelay = 50 * time.Millisecond
	t.Cleanup(func() { checkWaitDelay = previous })
	var output bytes.Buffer
	if code, err := repositoryCheck(t.TempDir())(t.Context(), "sleep 5 & echo fine", &output); code != 0 || err != nil || output.String() != "fine\n" {
		t.Fatalf("code = %d, err = %v, output = %q", code, err, output.String())
	}
}
