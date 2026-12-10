//go:build linux

package agentrunner

import (
	"bytes"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// stepUserRunner is a local runner, run as root, that starts every step as
// nobody. Beside its data directory sit a 0600 token and a 0700 directory of
// another user, the way a container keeps the runner's token and the control
// plane's /data.
type stepUserRunner struct {
	local    *Local
	stepUser *syscall.Credential
	data     string
	token    string
	// private belongs to another user, as /data belongs to the control plane.
	private string
	// output is where steps leave what they saw. nobody owns it.
	output string
}

// newStepUserRunner makes the runner, with the sandbox runner.yaml gives it.
func newStepUserRunner(t *testing.T, sandbox config.Sandbox) stepUserRunner {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("starting steps as another user needs root; CI runs these tests with sudo")
	}
	nobody, err := user.Lookup("nobody")
	if err != nil {
		t.Skipf("this host has no nobody user: %v", err)
	}
	uid, _ := strconv.Atoi(nobody.Uid)
	gid, _ := strconv.Atoi(nobody.Gid)
	// The parent of t.TempDir is private to root, so the runner lives where
	// nobody can pass through to its own run.
	base, err := os.MkdirTemp("", "jidoka-step-user-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.Chmod(base, 0o711); err != nil {
		t.Fatal(err)
	}
	s := stepUserRunner{
		stepUser: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)},
		data:     filepath.Join(base, "runner"),
		token:    filepath.Join(base, "runner.token"),
		private:  filepath.Join(base, "control-plane"),
		output:   filepath.Join(base, "output"),
	}
	for _, directory := range []string{s.private, s.output} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{s.token: "runner secret", filepath.Join(s.private, "jobs.db"): "control plane secret"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := runner.Chown(s.private, &syscall.Credential{Uid: 7331, Gid: 7331}); err != nil {
		t.Fatal(err)
	}
	if err := runner.Chown(s.output, s.stepUser); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_TOKEN", "fixture-github")
	if sandbox.Enabled {
		sandbox.Write = append(sandbox.Write, s.output)
	}
	s.local, err = NewLocal(config.Runner{DataDirectory: s.data, TokenFile: s.token, Slots: 1, StepUser: "nobody", Sandbox: sandbox})
	if err != nil && sandbox.Enabled && strings.Contains(err.Error(), "cannot sandbox steps") {
		t.Skipf("bubblewrap cannot sandbox nobody's steps here: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// run runs one step and returns what it wrote to stdout and stderr.
func (s stepUserRunner) run(t *testing.T, script string) (runner.RunResult, string) {
	t.Helper()
	path := filepath.Join(s.output, "out")
	_ = os.Remove(path)
	result := s.local.Execute(t.Context(), sandboxedRequest("exec > "+path+" 2>&1\n"+script))
	body, _ := os.ReadFile(path)
	return result, string(body)
}

func (s stepUserRunner) mustSucceed(t *testing.T, script string) string {
	t.Helper()
	result, output := s.run(t, script)
	if result.State != runner.StateSucceeded {
		t.Fatalf("step %q: result = %+v, output:\n%s", script, result, output)
	}
	return output
}

// A runner whose step user cannot reach its runs refuses to start, rather
// than fail every run.
func TestNewLocalRefusesAStepUserThatCannotReachItsRuns(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("starting steps as another user needs root; CI runs these tests with sudo")
	}
	if _, err := user.Lookup("nobody"); err != nil {
		t.Skipf("this host has no nobody user: %v", err)
	}
	// t.TempDir's parent is private to root.
	data := filepath.Join(t.TempDir(), "runner")
	_, err := NewLocal(config.Runner{DataDirectory: data, Slots: 1, StepUser: "nobody"})
	if want := "step_user: nobody cannot reach " + filepath.Join(data, "work"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestStepsRunAsTheStepUserAndWriteTheirOwnRun(t *testing.T) {
	for name, sandbox := range map[string]config.Sandbox{"unsandboxed": {}, "sandboxed": {Enabled: true}} {
		t.Run(name, func(t *testing.T) {
			s := newStepUserRunner(t, sandbox)
			output := s.mustSucceed(t, `id -u; id -G; echo workspace > f && cat f; echo home > "$HOME/f" && cat "$HOME/f"; echo tmp > "${TMPDIR:-/tmp}/f-$$" && cat "${TMPDIR:-/tmp}/f-$$"`)
			if want := fmt.Sprintf("%d\n%d\nworkspace\nhome\ntmp\n", s.stepUser.Uid, s.stepUser.Gid); output != want {
				t.Fatalf("step saw:\n%s\nwant:\n%s", output, want)
			}
		})
	}
}

func TestAStepAsTheStepUserCannotReadTheRunnersTokenOrData(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{})
	for _, script := range []string{
		"cat " + quote(s.token),
		"ls " + quote(s.private),
		"cat " + quote(filepath.Join(s.private, "jobs.db")),
		// It passes through the data directory to its own run, but cannot
		// list the runs beside it.
		"ls " + quote(s.data),
		"ls " + quote(filepath.Join(s.data, "work")),
	} {
		result, output := s.run(t, script)
		if result.State != runner.StateFailed || !strings.Contains(output, "Permission denied") || strings.Contains(output, "secret") {
			t.Errorf("step %q: result = %+v, output:\n%s", script, result, output)
		}
	}
}

// A root runner without CAP_SYS_PTRACE cannot read the environment of the
// step user's processes, where the mark of a detached one is.
func TestAStepUsersDetachedProcessStopsWhenTheStepEnds(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{})
	pidFile := filepath.Join(s.output, "pid")
	s.mustSucceed(t, fmt.Sprintf("setsid sh -c 'echo $$ > %[1]s; exec sleep 600' </dev/null >/dev/null 2>&1 &\nwhile [ ! -s %[1]s ]; do sleep 0.05; done", pidFile))
	body, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	for deadline := time.Now().Add(5 * time.Second); running(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("detached process %d outlived its step", pid)
		}
	}
}

// running reports whether pid is a process that has not exited. An exited
// process that no one reaps stays a zombie, which counts as stopped.
func running(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	end := bytes.LastIndexByte(stat, ')')
	return end < 0 || !bytes.HasPrefix(stat[end+1:], []byte(" Z"))
}

// The runner's git and the control files it restores belong to the step
// user, so a resumed run picks up its commits, its uncommitted work and its
// control files.
func TestACheckpointSavesAndRestoresAsTheStepUser(t *testing.T) {
	for name, sandbox := range map[string]config.Sandbox{"unsandboxed": {}, "sandboxed": {Enabled: true}} {
		t.Run(name, func(t *testing.T) { checkpointAsTheStepUser(t, newStepUserRunner(t, sandbox)) })
	}
}

func checkpointAsTheStepUser(t *testing.T, s stepUserRunner) {
	remote := filepath.Join(s.output, "origin.git")
	if err := os.Rename(bareRemote(t), remote); err != nil {
		t.Fatal(err)
	}
	if err := runner.Chown(remote, s.stepUser); err != nil {
		t.Fatal(err)
	}
	first := localRequest(
		cloneStep(remote),
		runnerv1.Step{Name: "implement", Run: `echo feature > feature.txt && git add feature.txt && git commit --quiet -m "Add feature"
echo note > notes.txt
echo "Chose a patch." > "$JIDOKA_DIR/assumptions.md"`},
		runnerv1.Step{Name: "review", Run: "exit 1"},
	)
	saved := s.local.Execute(t.Context(), first)
	checkpoint := saved.Checkpoint
	if saved.State != runner.StateFailed || checkpoint == nil || !bytes.Contains(checkpoint.Patch, []byte("Add feature")) ||
		!bytes.Contains(checkpoint.Worktree, []byte("notes.txt")) || checkpoint.ControlFiles["assumptions.md"] != "Chose a patch.\n" {
		t.Fatalf("result = %+v, checkpoint = %+v", saved, checkpoint)
	}
	resumed := localRequest(
		cloneStep(remote),
		runnerv1.Step{Name: "implement", Run: "exit 99"},
		runnerv1.Step{Name: "review", Run: `grep -qx feature feature.txt && grep -qx note notes.txt && test -O "$JIDOKA_DIR/assumptions.md" && grep -qx "Chose a patch." "$JIDOKA_DIR/assumptions.md"`},
	)
	resumed.RunID = "run_0123456789abcdef01234568"
	resumed.ResumeFromStep = "review"
	resumed.Checkpoint = checkpoint
	if result := s.local.Execute(t.Context(), resumed); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
}
