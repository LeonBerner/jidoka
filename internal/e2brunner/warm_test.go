package e2brunner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const runToken = "token-of-this-run"

// warmFixture is a fixture whose runner keeps warm workspaces and whose
// owner/repo ignores node_modules, and the tip of its main.
func warmFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	source := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = source
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "--quiet", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(source, ".gitignore"), []byte("node_modules/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "--quiet", "-m", "first")
	f.remote = source
	f.openWarm(t)
	return f, git("rev-parse", "HEAD")
}

// openWarm opens the runner's warm workspaces, as its start does.
func (f *fixture) openWarm(t *testing.T) {
	t.Helper()
	warm, err := OpenWarmSnapshots(f.data, f.connector.Config.Template)
	if err != nil {
		t.Fatal(err)
	}
	f.connector.Warm = warm
}

func warmRequest(key, commit, setup string, steps ...runnerv1.Step) runnerv1.RunRequest {
	request := fixtureRequest(steps...)
	request.ForgeToken = runToken
	request.Warm = &runnerv1.Warm{Key: strings.Repeat(key, 64), Commit: commit, Run: setup}
	return request
}

// expect runs request and checks that it succeeded and started as want says.
func (f *fixture) expect(t *testing.T, request runnerv1.RunRequest, want runnerv1.WarmOutcome) {
	t.Helper()
	if result := f.execute(t.Context(), request); result.State != runner.StateSucceeded || result.Warm != want {
		t.Fatalf("result = %+v, want succeeded and %q", result, want)
	}
}

// snapshots splits the fake's snapshots into those E2B keeps and the rest.
func (f *fixture) snapshots() (kept, deleted []string) {
	for _, each := range f.server.Snapshots() {
		if each.Deleted {
			deleted = append(deleted, each.ID)
		} else {
			kept = append(kept, each.ID)
		}
	}
	return kept, deleted
}

func step(script string) runnerv1.Step { return runnerv1.Step{Name: "use", Run: script} }

const installs = `mkdir node_modules; echo x > node_modules/x; echo 1 >> "$HOME/count"`

// The setup runs in a sandbox of its own, and each run in a new one created
// from the snapshot of it. What a run changes never reaches the next.
func TestARunStartsFromASnapshotOfItsProjectsSetup(t *testing.T) {
	f, commit := warmFixture(t)
	sees := `test "$(cat node_modules/x)" = x && test "$(cat "$HOME/count")" = 1 && test "$(git rev-parse HEAD)" = ` + commit
	f.expect(t, warmRequest("a", commit, installs, step(sees+` && rm -r node_modules && echo 2 >> "$HOME/count"`)), runnerv1.WarmBuilt)
	f.expect(t, warmRequest("a", commit, installs, step(sees)), runnerv1.WarmHit)

	boxes, kept := f.server.Sandboxes(), f.server.Snapshots()
	if len(boxes) != 3 || len(kept) != 1 || kept[0].Sandbox != boxes[0].ID || kept[0].Deleted {
		t.Fatalf("sandboxes = %+v, snapshots = %+v", boxes, kept)
	}
	for index, want := range []string{"jidoka-runner", kept[0].ID, kept[0].ID} {
		if !boxes[index].Killed || boxes[index].Template != want || boxes[index].Metadata["jidoka.runner-id"] != f.connector.RunnerID {
			t.Errorf("sandbox %d = %+v, want one from %s that was killed", index, boxes[index], want)
		}
	}
	// The spool holds both runs, since they share an ID.
	for _, want := range []string{"Warm workspace aaaaaaa from main@" + commit[:7] + " (built in ", "Warm workspace aaaaaaa from main@" + commit[:7] + " (kept from an earlier run)"} {
		if !strings.Contains(spooledText(t, f.spool()), want) {
			t.Errorf("no run says %q", want)
		}
	}
}

// Only the process that clones gets the run's token, and it ends before the
// setup starts. Nothing of env enters the sandbox, and neither does either
// half leave a file that a later run would start with.
func TestTheSetupsSandboxGetsTheTokenOnlyToClone(t *testing.T) {
	f, commit := warmFixture(t)
	f.expect(t, warmRequest("a", commit, `mkdir node_modules; env > node_modules/env`, step("true")), runnerv1.WarmBuilt)
	if !slices.Equal(f.commands, []string{cloneProcess, setupProcess, runProcess}) {
		t.Fatalf("commands = %q", f.commands)
	}
	if clone := f.started[0]; clone["GH_TOKEN"] != runToken || clone["ANTHROPIC_API_KEY"] != "" {
		t.Errorf("the clone got %v", clone)
	}
	if setup := f.started[1]; setup["GH_TOKEN"] != "" || setup["ANTHROPIC_API_KEY"] != "" {
		t.Errorf("the setup got %v", setup)
	}
	disk := filepath.Join(f.server.Root, f.server.Snapshots()[0].ID)
	if output, err := exec.Command("grep", "-rlE", runToken+"|fixture-anthropic|"+apiKey, disk).Output(); err == nil {
		t.Errorf("the snapshot holds a secret in %s", output)
	}
	var left []string
	for _, pattern := range []string{"*", "work/*"} {
		found, _ := filepath.Glob(filepath.Join(disk, Directory, pattern))
		for _, each := range found {
			name, _ := filepath.Rel(filepath.Join(disk, Directory), each)
			left = append(left, name)
		}
	}
	if want := []string{"home", "request.json", "result.json", "warm.json", "work", "work/workspace"}; !slices.Equal(left, want) {
		t.Errorf("the snapshot holds %q, want %q", left, want)
	}
}

// A run whose warm workspace cannot be built starts from the template, with
// an empty workspace, and says why. Nothing is kept.
func TestABuildThatFailsLeavesTheRunCold(t *testing.T) {
	empty := step(`test -z "$(ls -A)"`)
	for name, test := range map[string]struct {
		setup string
		// prepare changes the fixture or the request before the run.
		prepare func(*fixture, *runnerv1.RunRequest)
		want    string
	}{
		"the setup fails":               {"echo npm broke >&2; exit 3", nil, "the setup command exited with status 3: npm broke"},
		"the setup leaves a stray file": {"touch stray", nil, "the setup left changes git does not ignore, such as stray"},
		"the commit cannot be cloned":   {"true", func(_ *fixture, request *runnerv1.RunRequest) { request.Warm.Commit = strings.Repeat("0", 40) }, "clone owner/repo at 0000"},
		"E2B takes no snapshot":         {"true", func(f *fixture, _ *runnerv1.RunRequest) { f.server.RefuseSnapshots(400) }, "take a snapshot of the E2B sandbox: HTTP 400"},
		"the runner keeps none":         {"true", func(f *fixture, _ *runnerv1.RunRequest) { f.connector.Warm = nil }, "this runner keeps no warm workspaces"},
		"the key is not one":            {"true", func(_ *fixture, request *runnerv1.RunRequest) { request.Warm.Key = "../escape" }, "its key is not a SHA-256"},
	} {
		t.Run(name, func(t *testing.T) {
			f, commit := warmFixture(t)
			request := warmRequest("a", commit, test.setup, empty)
			if test.prepare != nil {
				test.prepare(f, &request)
			}
			f.expect(t, request, runnerv1.WarmCold)
			if text := spooledText(t, f.spool()); !strings.Contains(text, test.want) {
				t.Errorf("the run says %q, want %q", text, test.want)
			}
			if snapshots := f.server.Snapshots(); len(snapshots) != 0 {
				t.Errorf("snapshots = %+v, want none", snapshots)
			}
			for _, box := range f.server.Sandboxes() {
				if !box.Killed || box.Template != "jidoka-runner" {
					t.Errorf("sandbox = %+v", box)
				}
			}
		})
	}
}

// A snapshot that someone deleted leaves one run cold. The next builds again.
func TestARunWhoseSnapshotIsGoneStartsCold(t *testing.T) {
	f, commit := warmFixture(t)
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmBuilt)
	f.server.DeleteSnapshot(f.server.Snapshots()[0].ID)
	f.expect(t, warmRequest("a", commit, installs, step(`test -z "$(ls -A)"`)), runnerv1.WarmCold)
	f.expect(t, warmRequest("a", commit, installs, step("test -f node_modules/x")), runnerv1.WarmBuilt)
}

// A new key's snapshot replaces the project's old one, and another template
// builds again.
func TestANewKeyOrTemplateReplacesTheProjectsSnapshot(t *testing.T) {
	f, commit := warmFixture(t)
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmBuilt)
	f.expect(t, warmRequest("b", commit, installs, step("true")), runnerv1.WarmBuilt)
	f.connector.Config.Template = "jidoka-runner-2"
	f.openWarm(t)
	f.expect(t, warmRequest("b", commit, installs, step("true")), runnerv1.WarmBuilt)
	if kept, deleted := f.snapshots(); len(kept) != 1 || len(deleted) != 2 {
		t.Fatalf("E2B keeps %q and deleted %q", kept, deleted)
	}
}

// A snapshot a new key replaced stays until no run goes from it, since E2B
// does not say what deleting it does to a sandbox.
func TestAReplacedSnapshotStaysWhileARunGoesFromIt(t *testing.T) {
	f, commit := warmFixture(t)
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmBuilt)
	old := f.server.Snapshots()[0].ID
	directory := t.TempDir()
	started, release := filepath.Join(directory, "started"), filepath.Join(directory, "release")
	slow := make(chan runner.RunResult, 1)
	go func() {
		slow <- f.execute(t.Context(), warmRequest("a", commit, installs, step("touch "+started+"; while [ ! -f "+release+" ]; do sleep 0.05; done")))
	}()
	waitForFile(t, started)
	next := warmRequest("b", commit, installs, step("true"))
	next.RunID = "run_ffffffffffffffffffffffff"
	f.expect(t, next, runnerv1.WarmBuilt)
	if _, deleted := f.snapshots(); len(deleted) != 0 {
		t.Fatalf("E2B deleted %q under a run", deleted)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if result := <-slow; result.State != runner.StateSucceeded || result.Warm != runnerv1.WarmHit {
		t.Fatalf("result = %+v", result)
	}
	if _, deleted := f.snapshots(); !slices.Equal(deleted, []string{old}) {
		t.Fatalf("E2B deleted %q, want %q", deleted, old)
	}
}

// A runner that starts again keeps the snapshots its projects use. It deletes
// its others, never another runner's, and deletes all of its own once it
// keeps no warm workspaces.
func TestSweepOrphansDeletesOnlyThisRunnersUnusedSnapshots(t *testing.T) {
	f, commit := warmFixture(t)
	f.server.SetPageSize(2)
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmBuilt)
	used := f.server.Snapshots()[0].ID
	leftover := f.server.AddSnapshot(f.connector.snapshotPrefix() + "0123456789abcdef")
	others := []string{f.server.AddSnapshot("jidoka-warm-another-runner-0123456789abcdef"), f.server.AddSnapshot("a-persons-own")}

	sweep := func() {
		t.Helper()
		if _, err := f.connector.SweepOrphans(t.Context(), &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
	}
	f.openWarm(t)
	sweep()
	if kept, deleted := f.snapshots(); !slices.Equal(deleted, []string{leftover}) || !slices.Equal(kept, append([]string{used}, others...)) {
		t.Fatalf("E2B keeps %q and deleted %q", kept, deleted)
	}
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmHit)

	f.connector.Warm = nil
	sweep()
	if kept, _ := f.snapshots(); !slices.Equal(kept, others) {
		t.Fatalf("E2B keeps %q, want %q", kept, others)
	}
}

// A run whose warm workspace was built for it gets a fresh token, since the
// build took part of the hour a GitHub App token lasts.
func TestARunWhoseWarmWorkspaceWasBuiltGetsAFreshToken(t *testing.T) {
	f, commit := warmFixture(t)
	f.connector.RefreshToken = func(_ context.Context, runID string) (string, error) { return "fresh-token-of-" + runID, nil }
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmBuilt)
	f.expect(t, warmRequest("a", commit, installs, step("true")), runnerv1.WarmHit)
	if built, hit := f.started[2]["GH_TOKEN"], f.started[3]["GH_TOKEN"]; built != "fresh-token-of-"+fixtureRun || hit != runToken {
		t.Fatalf("the built run got %q and the hit %q", built, hit)
	}
}

// spooledText is everything the steps of the spool's runs printed.
func spooledText(t *testing.T, path string) string {
	t.Helper()
	var text strings.Builder
	for line := range strings.Lines(readFile(path)) {
		var event runnerv1.RunEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("spool line %q: %v", line, err)
		}
		if event.Type == "process.output" {
			data, _ := base64.StdEncoding.DecodeString(event.Data)
			text.Write(data)
		}
	}
	return text.String()
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
	}
}
