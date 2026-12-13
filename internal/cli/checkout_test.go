package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
