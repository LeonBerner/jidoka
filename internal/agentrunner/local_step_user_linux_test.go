//go:build linux

package agentrunner

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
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

// stepUserRunner is a local runner, run as root, that starts steps as the
// users it is given, one for each slot. Beside its data directory sit a 0600
// token and a 0700 directory of another user, the way a container keeps the
// runner's token and the control plane's /data.
type stepUserRunner struct {
	local *Local
	// users are the step users, in the order runner.yaml names them.
	users []*syscall.Credential
	data  string
	token string
	// private belongs to another user, as /data belongs to the control plane.
	private string
	// output is where steps leave what they saw. Every step user can write
	// to it.
	output string
}

// newStepUserRunner makes the runner, with the sandbox runner.yaml gives it.
// The runner kills every process of its step users, so it skips a user that
// has a process running.
func newStepUserRunner(t *testing.T, sandbox config.Sandbox, names ...string) stepUserRunner {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("starting steps as another user needs root; CI runs these tests with sudo")
	}
	var users []*syscall.Credential
	for _, name := range names {
		account, err := user.Lookup(name)
		if err != nil {
			t.Skipf("this host has no %s user: %v", name, err)
		}
		uid, _ := strconv.Atoi(account.Uid)
		gid, _ := strconv.Atoi(account.Gid)
		running, err := processesOf(uint32(uid))
		if err != nil {
			t.Fatal(err)
		}
		if len(running) > 0 {
			t.Skipf("%s runs processes %v here, which the runner would kill", name, running)
		}
		users = append(users, &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}})
	}
	// The parent of t.TempDir is private to root, so the runner lives where
	// the step users can pass through to their own runs.
	base, err := os.MkdirTemp("", "jidoka-step-user-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.Chmod(base, 0o711); err != nil {
		t.Fatal(err)
	}
	s := stepUserRunner{
		users:   users,
		data:    filepath.Join(base, "runner"),
		token:   filepath.Join(base, "runner.token"),
		private: filepath.Join(base, "control-plane"),
		output:  filepath.Join(base, "output"),
	}
	if err := os.Mkdir(s.private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.output, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.output, 0o1777); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{s.token: "runner secret", filepath.Join(s.private, "jobs.db"): "control plane secret"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := runner.Chown(s.private, &syscall.Credential{Uid: 7331, Gid: 7331}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_TOKEN", "fixture-github")
	if sandbox.Enabled {
		sandbox.Write = append(sandbox.Write, s.output)
	}
	s.local, err = NewLocal(config.Runner{DataDirectory: s.data, TokenFile: s.token, Slots: len(names), StepUsers: names, Sandbox: sandbox}, io.Discard)
	if err != nil && sandbox.Enabled && strings.Contains(err.Error(), "cannot sandbox steps") {
		t.Skipf("bubblewrap cannot sandbox the step users' steps here: %v", err)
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
	_, err := NewLocal(config.Runner{DataDirectory: data, Slots: 1, StepUsers: []string{"nobody"}}, io.Discard)
	if want := "step_users: nobody cannot reach " + filepath.Join(data, "work"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestStepsRunAsTheStepUserAndWriteTheirOwnRun(t *testing.T) {
	for name, sandbox := range map[string]config.Sandbox{"unsandboxed": {}, "sandboxed": {Enabled: true}} {
		t.Run(name, func(t *testing.T) {
			s := newStepUserRunner(t, sandbox, "nobody")
			output := s.mustSucceed(t, `id -u; id -G; echo workspace > f && cat f; echo home > "$HOME/f" && cat "$HOME/f"; echo tmp > "${TMPDIR:-/tmp}/f-$$" && cat "${TMPDIR:-/tmp}/f-$$"`)
			if want := fmt.Sprintf("%d\n%d\nworkspace\nhome\ntmp\n", s.users[0].Uid, s.users[0].Gid); output != want {
				t.Fatalf("step saw:\n%s\nwant:\n%s", output, want)
			}
		})
	}
}

func TestAStepAsTheStepUserCannotReadTheRunnersTokenOrData(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody")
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

// Two runs going at once start their steps as two users. A step of one can
// neither read the other's workspace or its processes' environment, nor
// signal them.
func TestARunCannotReachTheRunOfAnotherStepUser(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody", "daemon")
	workspaceFile, pidFile, done := filepath.Join(s.output, "workspace"), filepath.Join(s.output, "pid"), filepath.Join(s.output, "done")
	first := sandboxedRequest(fmt.Sprintf(`echo "the first run's work" > work.txt
pwd > %[1]s
exec env JIDOKA_TEST_SECRET=the-first-runs-secret sh -c 'echo $$ > %[2]s; while [ ! -e %[3]s ]; do sleep 0.05; done'`, workspaceFile, pidFile, done))
	results := make(chan runner.RunResult, 1)
	go func() { results <- s.local.Execute(t.Context(), first) }()
	defer func() {
		_ = os.WriteFile(done, nil, 0o644)
		if result := <-results; result.State != runner.StateSucceeded {
			t.Errorf("first run: result = %+v", result)
		}
	}()
	pid := waitForPID(t, pidFile)
	body, err := os.ReadFile(workspaceFile)
	if err != nil {
		t.Fatal(err)
	}
	workspace := strings.TrimSpace(string(body))

	_, output := s.run(t, fmt.Sprintf(`ls %[1]s || echo "ls failed"
cat %[1]s/work.txt || echo "cat failed"
cat /proc/%[2]d/environ || echo "environ failed"
kill -0 %[2]d || echo "kill failed"`, quote(workspace), pid))

	// The first run's files and process were there to find.
	if work, err := os.ReadFile(filepath.Join(workspace, "work.txt")); err != nil || string(work) != "the first run's work\n" || !running(pid) {
		t.Fatalf("the first run's work = %q (%v), its step running = %t", work, err, running(pid))
	}
	for _, probe := range []string{"ls", "cat", "environ", "kill"} {
		if !strings.Contains(output, probe+" failed\n") {
			t.Errorf("%s succeeded on the first run; output:\n%s", probe, output)
		}
	}
	if strings.Count(output, "Permission denied") != 3 || !strings.Contains(output, "Operation not permitted") || strings.Contains(output, "first run") || strings.Contains(output, "first-runs") {
		t.Fatalf("a step of the second run reached the first run; output:\n%s", output)
	}
}

// A root runner without CAP_SYS_PTRACE cannot read the environment of the
// step user's processes, where the mark of a detached one is.
func TestAStepUsersDetachedProcessStopsWhenTheStepEnds(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody")
	pidFile := filepath.Join(s.output, "pid")
	request := localRequest(
		runnerv1.Step{Name: "detach", Run: fmt.Sprintf("setsid sh -c 'echo $$ > %[1]s; exec sleep 600' </dev/null >/dev/null 2>&1 &\nwhile [ ! -s %[1]s ]; do sleep 0.05; done", pidFile)},
		runnerv1.Step{Name: "look", Run: fmt.Sprintf("cut -d' ' -f3 /proc/$(cat %s)/stat 2>/dev/null > %s || true", pidFile, filepath.Join(s.output, "state"))},
	)
	if result := s.local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	pid := waitForPID(t, pidFile)
	defer syscall.Kill(pid, syscall.SIGKILL)
	if state, _ := os.ReadFile(filepath.Join(s.output, "state")); len(state) > 0 && string(state) != "Z\n" {
		t.Fatalf("detached process %d was in state %q when the next step ran", pid, state)
	}
}

// A process that drops the mark of its step, so the step's own cleanup cannot
// find it, still ends with its run.
func TestAStepUsersProcessThatHidesFromItsStepEndsWithTheRun(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody")
	pidFile := filepath.Join(s.output, "pid")
	s.mustSucceed(t, fmt.Sprintf("env -u JIDOKA_PROCESS_OWNER setsid sh -c 'echo $$ > %[1]s; exec sleep 600' </dev/null >/dev/null 2>&1 &\nwhile [ ! -s %[1]s ]; do sleep 0.05; done", pidFile))
	pid := waitForPID(t, pidFile)
	defer syscall.Kill(pid, syscall.SIGKILL)
	if running(pid) {
		t.Fatalf("process %d outlived its run", pid)
	}
}

// A process left running as a step user, as a crashed runner leaves its
// steps, is gone before the next run on that user starts its first step.
func TestAStepUsersLeftoverIsGoneBeforeTheNextRunStarts(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody")
	leftover := exec.Command("setsid", "sh", "-c", "sleep 600 </dev/null >/dev/null 2>&1 & echo $!")
	leftover.SysProcAttr = &syscall.SysProcAttr{Credential: s.users[0]}
	out, err := leftover.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	if !running(pid) {
		t.Fatalf("leftover %d is not running", pid)
	}
	if state := s.mustSucceed(t, fmt.Sprintf("cut -d' ' -f3 /proc/%d/stat 2>/dev/null || true", pid)); state != "" && state != "Z\n" {
		t.Fatalf("leftover %d was in state %q when the run's first step started", pid, state)
	}
}

// A runner that starts again finds a lost run's process by its recorded owner
// although it runs as another user, whose environment only that user can read.
func TestARestartedRunnerStopsALostRunOfAStepUser(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody")
	loseRun(t, s.data, localRun, marker(1)+"\n")
	leftover := exec.Command("setsid", "sh", "-c", "sleep 600 </dev/null >/dev/null 2>&1 & echo $!")
	leftover.Env = append(os.Environ(), "JIDOKA_PROCESS_OWNER="+marker(1))
	leftover.SysProcAttr = &syscall.SysProcAttr{Credential: s.users[0]}
	out, err := leftover.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	reported := &reports{}
	s.local.RecoverLost(t.Context(), reported.report, io.Discard)
	if running(pid) || len(reported.got) != 1 {
		t.Fatalf("process %d running = %t, reported %+v", pid, running(pid), reported.got)
	}
	if found := left(t, s.data); len(found) != 0 {
		t.Fatalf("recovery left %v", found)
	}
}

// waitForPID waits for a step to write its PID to path, and returns it.
func waitForPID(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		body, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(body))); err == nil {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("no PID in %s", path)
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
		t.Run(name, func(t *testing.T) { checkpointAsTheStepUser(t, newStepUserRunner(t, sandbox, "nobody")) })
	}
}

func checkpointAsTheStepUser(t *testing.T, s stepUserRunner) {
	remote := filepath.Join(s.output, "origin.git")
	if err := os.Rename(bareRemote(t), remote); err != nil {
		t.Fatal(err)
	}
	if err := runner.Chown(remote, s.users[0]); err != nil {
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

// /tmp is open to every step user, so a step's temporary files go to its own
// run, where another step user cannot read them, and end with it.
func TestAStepUsersTemporaryFilesStayInItsRun(t *testing.T) {
	s := newStepUserRunner(t, config.Sandbox{}, "nobody", "daemon")
	pathFile, done := filepath.Join(s.output, "temporary"), filepath.Join(s.output, "done")
	request := sandboxedRequest(fmt.Sprintf(`umask 022
temporary="${TMPDIR:-/tmp}/jidoka-test-$$"
echo "the run's temporary secret" > "$temporary"
echo "$temporary" > %[1]s
while [ ! -e %[2]s ]; do sleep 0.05; done`, pathFile, done))
	results := make(chan runner.RunResult, 1)
	go func() { results <- s.local.Execute(t.Context(), request) }()
	var path string
	for deadline := time.Now().Add(10 * time.Second); path == ""; time.Sleep(20 * time.Millisecond) {
		body, _ := os.ReadFile(pathFile)
		path = strings.TrimSpace(string(body))
		if path == "" && time.Now().After(deadline) {
			t.Fatalf("no temporary file in %s", pathFile)
		}
	}
	if body, err := os.ReadFile(path); err != nil || !strings.Contains(string(body), "secret") {
		t.Fatalf("the step's temporary file %s: %q, %v", path, body, err)
	}
	other := exec.Command("cat", path)
	other.SysProcAttr = &syscall.SysProcAttr{Credential: s.users[1]}
	output, err := other.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "Permission denied") {
		t.Errorf("another step user read %s: %q, %v", path, output, err)
	}
	_ = os.WriteFile(done, nil, 0o644)
	if result := <-results; result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s outlived its run: %v", path, err)
	}
}
