package github

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// Blobs reads a branch's tip or a commit, and File a file at a commit, from
// the repository's own history. A path with no file is left out or is
// ErrNoFile, and a ref that names no commit is not found.
func TestBlobsAndFileReadTheRepositorysCommits(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = dir
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	remote := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	git(root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	git(root, "init", "--quiet", "--initial-branch=main", work)
	commit := func(files map[string]string) string {
		t.Helper()
		for path, content := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(work, path)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, path), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git(work, "add", "--all")
		git(work, "commit", "--quiet", "-m", "change")
		git(work, "push", "--quiet", remote, "main")
		return git(work, "rev-parse", "HEAD")
	}
	const setup, setupBefore = ".jidoka/setup.yaml", "run: npm ci\n"
	setupAfter := "run: |\n  echo \"warm\" \\\n    && npm ci\n"
	old := commit(map[string]string{setup: setupBefore, "go.sum": "v1\n", "tools/x": "x\n"})
	tip := commit(map[string]string{setup: setupAfter, "package-lock.json": "{}"})
	github.SetRemote(remote)
	host := New(nil)

	paths := []string{setup, "go.sum", "package-lock.json", "missing.lock", "tools"}
	for ref, want := range map[string]struct {
		commit string
		files  []string
	}{
		"main": {tip, []string{setup, "go.sum", "package-lock.json"}},
		old:    {old, []string{setup, "go.sum"}},
	} {
		commit, blobs, err := host.Blobs(t.Context(), repo, ref, paths)
		wantBlobs := map[string]string{}
		for _, path := range want.files {
			wantBlobs[path] = git(remote, "rev-parse", want.commit+":"+path)
		}
		if err != nil || commit != want.commit || !maps.Equal(blobs, wantBlobs) {
			t.Errorf("Blobs at %s = %s, %v, %v; want %s, %v", ref, commit, blobs, err, want.commit, wantBlobs)
		}
	}
	if _, _, err := host.Blobs(t.Context(), repo, "no-such-branch", paths); !forge.IsNotFound(err) {
		t.Errorf("Blobs at a branch the repository lacks: err = %v, want not found", err)
	}

	for _, read := range []struct{ commit, path, want string }{
		{old, setup, setupBefore},
		{tip, setup, setupAfter},
		{tip, "package-lock.json", "{}"},
	} {
		if got, err := host.File(t.Context(), repo, read.commit, read.path); err != nil || string(got) != read.want {
			t.Errorf("File(%s at %s) = %q, %v; want %q", read.path, read.commit, got, err, read.want)
		}
	}
	for _, path := range []string{"missing.lock", "tools"} {
		if _, err := host.File(t.Context(), repo, tip, path); !errors.Is(err, forge.ErrNoFile) {
			t.Errorf("File(%s) err = %v, want ErrNoFile", path, err)
		}
	}
}
