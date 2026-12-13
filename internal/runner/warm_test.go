package runner

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const (
	warmKey   = "3f2a91c0d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f"
	warmToken = "fixture-token-0123456789"
)

// gitIn runs git in directory for a test, and returns what it printed.
func gitIn(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// warmRemote is a bare remote whose main ignores node_modules, and its tip.
func warmRemote(t *testing.T) (string, string) {
	t.Helper()
	source, remote := t.TempDir(), filepath.Join(t.TempDir(), "repo.git")
	gitIn(t, source, "init", "--quiet", "--initial-branch=main")
	for name, body := range map[string]string{".gitignore": "node_modules/\n", "package-lock.json": "{}\n"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, source, "add", ".")
	gitIn(t, source, "commit", "--quiet", "-m", "first")
	gitIn(t, source, "clone", "--quiet", "--bare", ".", remote)
	return remote, gitIn(t, source, "rev-parse", "HEAD")
}

// warmStore is a store whose clones of owner/repo come from remote.
func warmStore(t *testing.T, data, remote string) *WarmStore {
	t.Helper()
	store, err := OpenWarmStore(data, "local", []string{"PATH=" + os.Getenv("PATH")})
	if err != nil {
		t.Fatal(err)
	}
	store.cloneConfig = [][2]string{{"url." + remote + ".insteadOf", "https://github.com/owner/repo.git"}}
	return store
}

func warmRequest(commit, setup string) runnerv1.RunRequest {
	request := stepsRequest(runnerv1.Step{Name: "checkout", Run: "true"})
	request.Warm = &runnerv1.Warm{Key: warmKey, Commit: commit, Run: setup}
	return request
}

// inPlace runs a setup on this machine as a run of its step in root, with
// nothing from the environment but PATH, as an unsandboxed local runner does.
func inPlace(ctx context.Context, root string, setup runnerv1.RunRequest) RunResult {
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: setup, Root: root, Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		return RunResult{State: StateFailed, Error: err.Error()}
	}
	return RunSteps(ctx, setup, workspace, root)
}

func warmBuild(secrets ...string) WarmBuild {
	return WarmBuild{Token: warmToken, Secrets: append([]string{warmToken}, secrets...), Setup: inPlace}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func isEmpty(t *testing.T, directory string) bool {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries) == 0
}

// stepOutput is what a step printed, in a run's event log.
func stepOutput(t *testing.T, events, step string) string {
	t.Helper()
	var output strings.Builder
	current := ""
	for _, event := range readEvents(t, events) {
		if event.Type == "step.started" {
			current = strings.TrimPrefix(event.Message, "name=")
		}
		if event.Type == "process.output" && current == step {
			decoded, err := base64.StdEncoding.DecodeString(event.Data)
			if err != nil {
				t.Fatal(err)
			}
			output.Write(decoded)
		}
	}
	return output.String()
}

// A run starts from a copy of the clone and home its project's setup left at
// the default branch. Only the first run builds it, and what a run changes
// never reaches the next.
func TestAWarmWorkspaceIsBuiltOnceThenCopiedIntoEachRun(t *testing.T) {
	remote, commit := warmRemote(t)
	store := warmStore(t, t.TempDir(), remote)
	request := warmRequest(commit, `echo 1 >> "$HOME/count"; mkdir node_modules; echo x > node_modules/x`)

	first := t.TempDir()
	start := store.Start(t.Context(), request, first, warmBuild())
	if start.Outcome != runnerv1.WarmBuilt || start.Branch != "main" || start.Commit != commit {
		t.Fatalf("start = %+v", start)
	}
	if line := start.Line(); !strings.HasPrefix(line, "Warm workspace 3f2a91c from main@"+commit[:7]+" (built in ") {
		t.Fatalf("line = %q", line)
	}
	workspace := filepath.Join(first, "workspace")
	if head := gitIn(t, workspace, "rev-parse", "HEAD"); head != commit {
		t.Fatalf("HEAD = %s, want %s", head, commit)
	}
	// jidoka checkout knows the clone by its origin, the repository's own URL.
	if origin := gitIn(t, workspace, "config", "--get", "remote.origin.url"); origin != "https://github.com/owner/repo.git" {
		t.Fatalf("origin = %s", origin)
	}
	if got := readFile(t, filepath.Join(workspace, "node_modules", "x")); got != "x\n" {
		t.Fatalf("node_modules/x = %q", got)
	}
	if err := os.RemoveAll(filepath.Join(workspace, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "home", "count"), []byte("changed by the run\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	second := t.TempDir()
	start = store.Start(t.Context(), request, second, warmBuild())
	if start.Outcome != runnerv1.WarmHit || start.Commit != commit {
		t.Fatalf("start = %+v", start)
	}
	if line := start.Line(); line != "Warm workspace 3f2a91c from main@"+commit[:7]+" (kept from an earlier run)" {
		t.Fatalf("line = %q", line)
	}
	if count := readFile(t, filepath.Join(second, "home", "count")); count != "1\n" {
		t.Fatalf("count = %q, want the one line the only build wrote", count)
	}
	if got := readFile(t, filepath.Join(second, "workspace", "node_modules", "x")); got != "x\n" {
		t.Fatalf("node_modules/x = %q", got)
	}
}

// What the setup makes must be ignored by git, so it never lands in a
// commit. A build that leaves anything else is discarded, and the run starts
// empty.
func TestABuildThatLeavesAFileGitDoesNotIgnoreIsDiscarded(t *testing.T) {
	remote, commit := warmRemote(t)
	store := warmStore(t, t.TempDir(), remote)
	root := t.TempDir()
	start := store.Start(t.Context(), warmRequest(commit, "touch stray"), root, warmBuild())
	if start.Outcome != runnerv1.WarmCold || !strings.Contains(start.Reason, "stray") {
		t.Fatalf("start = %+v", start)
	}
	if !isEmpty(t, filepath.Join(root, "workspace")) {
		t.Fatal("a cold run's workspace is not empty")
	}
	if line := start.Line(); !strings.HasPrefix(line, "No warm workspace 3f2a91c: the setup left changes git does not ignore, such as stray") {
		t.Fatalf("line = %q", line)
	}
	if again := store.Start(t.Context(), warmRequest(commit, "true"), t.TempDir(), warmBuild()); again.Outcome != runnerv1.WarmBuilt {
		t.Fatalf("the next run found %+v; the discarded build was kept", again)
	}
}

// No file of a warm workspace may hold the run's token or a variable the
// runner passes to steps. A build that leaves one is discarded, and the run
// does not show the value.
func TestABuildThatLeavesASecretInAFileIsDiscarded(t *testing.T) {
	remote, commit := warmRemote(t)
	for _, setup := range []string{
		`echo "//registry/:_authToken=` + warmToken + `" > "$HOME/.npmrc"`,
		`mkdir node_modules; echo fixture-anthropic-key > node_modules/key`,
	} {
		store := warmStore(t, t.TempDir(), remote)
		root := t.TempDir()
		start := store.Start(t.Context(), warmRequest(commit, setup), root, warmBuild("fixture-anthropic-key"))
		if start.Outcome != runnerv1.WarmCold || !strings.Contains(start.Reason, "left a secret of the run in") {
			t.Fatalf("%s: start = %+v", setup, start)
		}
		if strings.Contains(start.Line(), warmToken) || strings.Contains(start.Line(), "fixture-anthropic-key") {
			t.Fatalf("the line shows a secret: %q", start.Line())
		}
		if !isEmpty(t, filepath.Join(root, "workspace")) || !isEmpty(t, filepath.Join(root, "home")) {
			t.Fatal("a cold run did not start empty")
		}
	}
}

// A setup that fails leaves the run to start empty, and says why.
func TestASetupThatFailsLeavesTheRunCold(t *testing.T) {
	remote, commit := warmRemote(t)
	store := warmStore(t, t.TempDir(), remote)
	root := t.TempDir()
	start := store.Start(t.Context(), warmRequest(commit, "echo npm broke >&2; exit 3"), root, warmBuild())
	if start.Outcome != runnerv1.WarmCold || !strings.Contains(start.Reason, "exited with status 3") || !strings.Contains(start.Reason, "npm broke") {
		t.Fatalf("start = %+v", start)
	}
	if !isEmpty(t, filepath.Join(root, "workspace")) {
		t.Fatal("a cold run's workspace holds the clone")
	}
}

// A project keeps one warm workspace: a new key's replaces the old one.
func TestANewKeyReplacesTheProjectsWarmWorkspace(t *testing.T) {
	remote, commit := warmRemote(t)
	data := t.TempDir()
	store := warmStore(t, data, remote)
	request := warmRequest(commit, "true")
	if start := store.Start(t.Context(), request, t.TempDir(), warmBuild()); start.Outcome != runnerv1.WarmBuilt {
		t.Fatalf("start = %+v", start)
	}
	request.Warm.Key = strings.Repeat("b", 64)
	if start := store.Start(t.Context(), request, t.TempDir(), warmBuild()); start.Outcome != runnerv1.WarmBuilt {
		t.Fatalf("a new key started %+v", start)
	}
	kept, err := filepath.Glob(filepath.Join(store.directory, "*", "*"))
	if err != nil || len(kept) != 1 || filepath.Base(kept[0]) != request.Warm.Key {
		t.Fatalf("the store keeps %v, err = %v", kept, err)
	}
}

// A runner without a store, or a key that is not one, starts the run cold.
func TestARunWithoutAWarmWorkspaceItCanUseStartsCold(t *testing.T) {
	var none *WarmStore
	if start := none.Start(t.Context(), warmRequest("", "true"), t.TempDir(), warmBuild()); start.Outcome != runnerv1.WarmCold || start.Reason != "this runner keeps no warm workspaces" {
		t.Fatalf("start = %+v", start)
	}
	request := warmRequest("", "true")
	request.Warm.Key = "../../escape"
	if start := warmStore(t, t.TempDir(), "").Start(t.Context(), request, t.TempDir(), warmBuild()); start.Outcome != runnerv1.WarmCold {
		t.Fatalf("start = %+v", start)
	}
	if start := none.Start(t.Context(), stepsRequest(), t.TempDir(), warmBuild()); start != (WarmStart{}) || start.Line() != "" {
		t.Fatalf("a run without Warm started %+v", start)
	}
}

// A runner that stopped mid-build, or mid-removal, leaves a directory no run
// can use, and so does an image the runner no longer runs. Opening the store
// removes them and keeps the ready warm workspaces of its own scope.
func TestOpeningTheStoreSweepsWhatNoRunCanUse(t *testing.T) {
	data := t.TempDir()
	store := warmStore(t, data, "")
	request := warmRequest("", "true")
	request.Repository = ""
	if start := store.Start(t.Context(), request, t.TempDir(), warmBuild()); start.Outcome != runnerv1.WarmBuilt {
		t.Fatalf("start = %+v", start)
	}
	project := filepath.Join(store.directory, digest(""))
	other := filepath.Join(data, "warm", digest("an older image"), digest(""), warmKey)
	for _, leftover := range []string{filepath.Join(project, warmBuildPrefix+"1"), filepath.Join(project, warmTrashPrefix+"1"), filepath.Join(other, "workspace")} {
		if err := os.MkdirAll(leftover, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	warmStore(t, data, "")
	kept, err := filepath.Glob(filepath.Join(data, "warm", "*", "*", "*"))
	if err != nil || len(kept) != 1 || kept[0] != filepath.Join(project, warmKey) {
		t.Fatalf("after a sweep the store holds %v, err = %v", kept, err)
	}
}
