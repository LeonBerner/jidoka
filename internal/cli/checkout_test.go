package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/fakegh"
)

// warmClone is what a run that starts from a warm workspace finds: a clone
// of owner/repo at main's first commit, whose origin is the repository's own
// URL, with what the setup made and git ignores. It returns the clone and the
// bare remote, which then has a second commit on main and the job's branch.
// git reaches the remote for that URL through the environment, as a step
// reaches the forge through its credential helper.
func warmClone(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	remote, source, clone := filepath.Join(root, "origin.git"), filepath.Join(root, "source"), filepath.Join(root, "workspace")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+remote+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/owner/repo.git")
	runGitCLI(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	runGitCLI(t, root, "init", "--quiet", "--initial-branch=main", source)
	if err := os.WriteFile(filepath.Join(source, ".gitignore"), []byte("node_modules/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, source, "add", ".")
	runGitCLI(t, source, "commit", "--quiet", "-m", "first")
	runGitCLI(t, source, "push", "--quiet", remote, "main")
	runGitCLI(t, root, "clone", "--quiet", "https://github.com/owner/repo.git", clone)
	if err := os.MkdirAll(filepath.Join(clone, "node_modules"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, "node_modules", "x"), []byte("installed"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, source, "commit", "--quiet", "--allow-empty", "-m", "second")
	runGitCLI(t, source, "push", "--quiet", remote, "main", "main:jidoka/j_1")
	t.Chdir(clone)
	t.Setenv("JIDOKA_REPO", "owner/repo")
	t.Setenv("JIDOKA_FORGE_KIND", "github")
	t.Setenv("JIDOKA_FORGE_TOKEN", "step-token")
	return clone, remote
}

// A run that starts from a warm workspace holds a clone already. jidoka
// checkout fetches into it and moves its branch to origin's, so the step
// switches to the job's branch as it would after a fresh clone, and what the
// setup installed stays.
func TestCheckoutFetchesIntoTheCloneAWarmWorkspaceHolds(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	clone, remote := warmClone(t)
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"checkout"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if head, tip := runGitCLI(t, clone, "rev-parse", "HEAD"), runGitCLI(t, remote, "rev-parse", "main"); head != tip {
		t.Fatalf("HEAD = %s, want origin's main %s", head, tip)
	}
	runGitCLI(t, clone, "switch", "--quiet", "jidoka/j_1")
	if body, err := os.ReadFile(filepath.Join(clone, "node_modules", "x")); err != nil || string(body) != "installed" {
		t.Fatalf("node_modules/x = %q, err = %v", body, err)
	}
	if slices.ContainsFunc(github.Calls(), func(call string) bool { return strings.HasPrefix(call, "repo clone") }) {
		t.Fatalf("checkout cloned again: %q", github.Calls())
	}
}

// laterRemote is a remote where history after base waits for an eval job
// that starts from base: main went on and has a tag, the job it replays left
// its branch, and the base branch, release, went on too. The eval job's own
// branch, jidoka/j_eval, has one commit on base. It returns the remote, base,
// that commit and main's tip.
func laterRemote(t *testing.T) (remote, base, own, later string) {
	t.Helper()
	root := t.TempDir()
	remote, source := filepath.Join(root, "origin.git"), filepath.Join(root, "source")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	runGitCLI(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	runGitCLI(t, root, "init", "--quiet", "--initial-branch=main", source)
	commit := func(file string) string {
		if err := os.WriteFile(filepath.Join(source, file), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		runGitCLI(t, source, "add", file)
		runGitCLI(t, source, "commit", "--quiet", "-m", file)
		return runGitCLI(t, source, "rev-parse", "HEAD")
	}
	commit("first")
	base = commit("base")
	runGitCLI(t, source, "switch", "--quiet", "-c", "jidoka/j_eval")
	own = commit("own")
	runGitCLI(t, source, "switch", "--quiet", "-c", "release", base)
	commit("release-fix")
	runGitCLI(t, source, "switch", "--quiet", "main")
	later = commit("the-fix")
	runGitCLI(t, source, "tag", "-a", "-m", "v1", "v1")
	runGitCLI(t, source, "push", "--quiet", remote, "main", "release", "jidoka/j_eval", "main:jidoka/j_original", "v1")
	return remote, base, own, later
}

func checkoutWith(t *testing.T, remote string, environment ...string) string {
	t.Helper()
	github := fakegh.Install(t, "jidoka-bot")
	github.SetRemote(remote)
	for _, entry := range append([]string{"JIDOKA_REPO=owner/repo", "JIDOKA_FORGE_KIND=github", "JIDOKA_FORGE_TOKEN=step-token", "JIDOKA_BRANCH=jidoka/j_eval"}, environment...) {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	directory := t.TempDir()
	t.Chdir(directory)
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"checkout"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	return directory
}

func sortedLines(text string) []string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	slices.Sort(lines)
	return lines
}

// An eval job's clone holds its base commit and the history before it, and
// nothing later: main and the base branch are at base on origin, and no
// other branch, tag, reflog or object holds a later commit. Its own branch
// stays, so a run goes on from what it pushed.
func TestCheckoutEndsAnEvalJobsCloneAtItsBase(t *testing.T) {
	remote, base, own, later := laterRemote(t)
	clone := checkoutWith(t, remote, "JIDOKA_BASE_SHA="+base, "JIDOKA_BASE_BRANCH=release")

	refs := sortedLines(runGitCLI(t, clone, "for-each-ref", "--format=%(refname) %(objectname)"))
	want := []string{"refs/heads/main " + base, "refs/remotes/origin/HEAD " + base, "refs/remotes/origin/jidoka/j_eval " + own, "refs/remotes/origin/main " + base, "refs/remotes/origin/release " + base}
	if !slices.Equal(refs, want) {
		t.Errorf("refs = %q, want %q", refs, want)
	}
	if head := runGitCLI(t, clone, "symbolic-ref", "refs/remotes/origin/HEAD"); head != "refs/remotes/origin/main" {
		t.Errorf("origin/HEAD = %s, want origin/main", head)
	}
	if err := exec.Command("git", "-C", clone, "cat-file", "-e", later+"^{commit}").Run(); err == nil {
		t.Errorf("the clone has %s, main's tip after base", later)
	}
	if commits, want := sortedLines(runGitCLI(t, clone, "rev-list", "--all", "--reflog")), sortedLines(runGitCLI(t, remote, "rev-list", base, own)); !slices.Equal(commits, want) {
		t.Errorf("commits = %v, want base, the history before it and the job's own commit, %v", commits, want)
	}
	var reachable []string
	for _, line := range sortedLines(runGitCLI(t, clone, "rev-list", "--objects", "--all")) {
		reachable = append(reachable, strings.Fields(line)[0])
	}
	slices.Sort(reachable)
	if objects := sortedLines(runGitCLI(t, clone, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")); !slices.Equal(objects, reachable) {
		t.Errorf("objects = %v, want only those a ref reaches, %v", objects, reachable)
	}
}

func TestCheckoutKeepsTheWholeCloneForAJobWithNoBase(t *testing.T) {
	remote, _, own, later := laterRemote(t)
	clone := checkoutWith(t, remote)
	for ref, want := range map[string]string{"HEAD": later, "origin/HEAD": later, "origin/jidoka/j_original": later, "origin/jidoka/j_eval": own, "v1^{commit}": later} {
		if got := runGitCLI(t, clone, "rev-parse", ref); got != want {
			t.Errorf("%s = %s, want %s", ref, got, want)
		}
	}
}

func TestCheckoutFetchesAnEvalJobsBaseThatNoBranchReaches(t *testing.T) {
	remote, base, _, _ := laterRemote(t)
	runGitCLI(t, remote, "update-ref", "refs/keep/base", base)
	first := runGitCLI(t, remote, "rev-parse", base+"^")
	runGitCLI(t, remote, "update-ref", "refs/heads/main", first)
	for _, ref := range []string{"refs/heads/release", "refs/heads/jidoka/j_eval", "refs/heads/jidoka/j_original", "refs/tags/v1"} {
		runGitCLI(t, remote, "update-ref", "-d", ref)
	}
	runGitCLI(t, remote, "config", "uploadpack.allowAnySHA1InWant", "true")
	clone := checkoutWith(t, remote, "JIDOKA_BASE_SHA="+base)
	if head := runGitCLI(t, clone, "rev-parse", "HEAD"); head != base {
		t.Fatalf("HEAD = %s, want %s", head, base)
	}
}

// A directory that holds a clone of another repository is not the job's: it
// is not empty, so checkout refuses it rather than fetch into it.
func TestCheckoutFetchesOnlyIntoACloneOfTheJobsRepository(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	clone, remote := warmClone(t)
	github.SetRemote(remote)
	runGitCLI(t, clone, "remote", "set-url", "origin", "https://github.com/owner/other.git")
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"checkout"}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), "clone owner/repo") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
}

// A run whose project has a home repository clones it beside the workspace, at
// the one commit the control plane chose and without its history. Checking out
// again, as the checkout script's retries do, finds it there.
func TestCheckoutClonesTheHomeRepositoryAtItsCommit(t *testing.T) {
	remote, _, _, _ := laterRemote(t)
	home, commit, _, tip := laterRemote(t)
	control := t.TempDir()
	directory := runnerv1.ReadDirectory(control, "owner/home")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+home+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/owner/home.git")
	runGitCLI(t, home, "config", "uploadpack.allowAnySHA1InWant", "true")
	environment := []string{"JIDOKA_HOME_REPO=owner/home", "JIDOKA_HOME_REPO_DIR=" + directory, "JIDOKA_HOME_REPO_SHA=" + commit}
	for range 2 {
		checkoutWith(t, remote, environment...)
		if head := runGitCLI(t, directory, "rev-parse", "HEAD"); head != commit {
			t.Fatalf("HEAD = %s, want %s and not the tip %s", head, commit, tip)
		}
		if count := runGitCLI(t, directory, "rev-list", "--count", "--all", "HEAD"); count != "1" {
			t.Fatalf("the clone has %s commits, want 1", count)
		}
		if entries, err := os.ReadDir(filepath.Dir(directory)); err != nil || len(entries) != 1 {
			t.Fatalf("beside the clone: %v, %v", entries, err)
		}
	}
}

func TestCheckoutFailsWithTheNameOfAHomeItCannotRead(t *testing.T) {
	remote, commit, _, _ := laterRemote(t)
	github := fakegh.Install(t, "jidoka-bot")
	github.SetRemote(remote)
	directory := runnerv1.ReadDirectory(t.TempDir(), "owner/home")
	for name, value := range map[string]string{
		"JIDOKA_REPO": "owner/repo", "JIDOKA_FORGE_KIND": "github", "JIDOKA_FORGE_TOKEN": "step-token", "JIDOKA_BRANCH": "jidoka/j_1",
		"JIDOKA_HOME_REPO": "owner/home", "JIDOKA_HOME_REPO_DIR": directory, "JIDOKA_HOME_REPO_SHA": commit,
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "url." + t.TempDir() + "/none.insteadOf", "GIT_CONFIG_VALUE_0": "https://github.com/owner/home.git",
	} {
		t.Setenv(name, value)
	}
	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"checkout"}, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || !strings.Contains(stderr.String(), "clone owner/home, the project's home repository") {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatalf("a failed clone left %s: %v", directory, err)
	}
}
