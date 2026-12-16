package agentrunner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const otherRun = "run_0123456789abcdef01234568"

// marker is the owner marker of a step, numbered n.
func marker(n int) string { return fmt.Sprintf("owner_%032x", n) }

// linger starts command as a step would, in a process group of its own, with
// environment, and waits until the test binary it runs as a harness says it
// lingers. It returns a channel that closes when command has exited. ps on
// macOS hides the environment of system programs, so a system's sleep would
// not do.
func linger(t *testing.T, command *exec.Cmd, environment ...string) <-chan struct{} {
	t.Helper()
	command.Env = append(os.Environ(), environment...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil {
		t.Fatalf("the process said %q: %v", line, err)
	}
	exited := make(chan struct{})
	go func() { _ = command.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		<-exited
	})
	return exited
}

func lingerCommand() *exec.Cmd {
	return exec.Command("/bin/sh", "-c", `JIDOKA_TEST_ROLE=linger exec "$0"`, os.Args[0])
}

func awaitExit(t *testing.T, exited <-chan struct{}) {
	t.Helper()
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Error("the process is still running")
	}
}

func stillRuns(t *testing.T, exited <-chan struct{}) {
	t.Helper()
	select {
	case <-exited:
		t.Fatal("the process was stopped")
	case <-time.After(200 * time.Millisecond):
	}
}

// loseRun leaves runID in data as a runner that was killed does, with owners
// as its record of process owners.
func loseRun(t *testing.T, data, runID, owners string) {
	t.Helper()
	for _, directory := range []string{filepath.Join(data, "runs", runID), filepath.Join(data, "work", runID, "workspace")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if owners == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(data, "runs", runID, "process-owners"), []byte(owners), 0o600); err != nil {
		t.Fatal(err)
	}
}

// left are the runs that still have files in data, as runs/<id> and work/<id>.
func left(t *testing.T, data string) []string {
	t.Helper()
	var found []string
	for _, parent := range []string{"runs", "work"} {
		entries, err := os.ReadDir(filepath.Join(data, parent))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, entry := range entries {
			found = append(found, parent+"/"+entry.Name())
		}
	}
	return found
}

// reports records the completions a recovery reports, and answers each with
// answer.
type reports struct {
	mu     sync.Mutex
	got    []runnerv1.Completion
	answer error
}

func (r *reports) report(_ context.Context, completion runnerv1.Completion) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, completion)
	return r.answer
}

func TestARestartedRunnerStopsReportsAndRemovesALostRun(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	loseRun(t, data, localRun, marker(1)+"\n"+marker(2)+"\n")
	exited := linger(t, lingerCommand(), "JIDOKA_PROCESS_OWNER="+marker(2))
	reported, log := &reports{}, &strings.Builder{}
	local.RecoverLost(t.Context(), func(ctx context.Context, completion runnerv1.Completion) error {
		awaitExit(t, exited)
		return reported.report(ctx, completion)
	}, log)
	want := runnerv1.Completion{RunID: localRun, State: "cancelled", Error: "the runner restarted and lost this run"}
	if len(reported.got) != 1 || reported.got[0].RunID != want.RunID || reported.got[0].State != want.State || reported.got[0].Error != want.Error {
		t.Fatalf("reported %+v, want %+v", reported.got, want)
	}
	if found := left(t, data); len(found) != 0 {
		t.Fatalf("recovery left %v", found)
	}
	if strings.Count(log.String(), "\n") != 1 || !strings.Contains(log.String(), localRun) {
		t.Fatalf("log = %q, want one line on the run", log)
	}
}

// The shell of a step would go on to the rest of its script once the harness
// is killed, and ps on macOS does not show that it belongs to the step.
func TestRecoveryStopsTheShellAroundALostHarness(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	loseRun(t, data, localRun, marker(1)+"\n")
	next := filepath.Join(t.TempDir(), "next")
	exited := linger(t, exec.Command("/bin/sh", "-c", `JIDOKA_TEST_ROLE=linger "$0" || : > "$1"`, os.Args[0], next), "JIDOKA_PROCESS_OWNER="+marker(1))
	local.RecoverLost(t.Context(), (&reports{}).report, io.Discard)
	awaitExit(t, exited)
	if _, err := os.Stat(next); !os.IsNotExist(err) {
		t.Fatalf("the step's script went on after recovery: %v", err)
	}
}

// A run ID is no proof of ownership, since an unrelated process can carry it.
func TestRecoveryLeavesProcessesTheRunDoesNotOwn(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	loseRun(t, data, localRun, marker(1)+"\n")
	other := linger(t, lingerCommand(), "JIDOKA_PROCESS_OWNER="+marker(3), "JIDOKA_RUN_ID="+localRun)
	unmarked := linger(t, lingerCommand(), "JIDOKA_RUN_ID="+localRun)
	reported := &reports{}
	local.RecoverLost(t.Context(), reported.report, io.Discard)
	if len(reported.got) != 1 {
		t.Fatalf("reported %+v, want the lost run", reported.got)
	}
	stillRuns(t, other)
	stillRuns(t, unmarked)
}

// A run whose processes cannot be named may still be running, so it is left
// to its lease. The other lost runs are dealt with all the same.
func TestRecoveryKeepsARunWithAMalformedOwnerRecord(t *testing.T) {
	for name, owners := range map[string]string{
		"not a marker": "owner_1\n",
		"torn line":    marker(1) + "\n" + marker(2)[:20],
		"empty line":   "\n",
	} {
		t.Run(name, func(t *testing.T) {
			local, data := newLocal(t, config.Runner{})
			loseRun(t, data, localRun, owners)
			loseRun(t, data, otherRun, "")
			reported, log := &reports{}, &strings.Builder{}
			local.RecoverLost(t.Context(), reported.report, log)
			if len(reported.got) != 1 || reported.got[0].RunID != otherRun {
				t.Fatalf("reported %+v, want only %s", reported.got, otherRun)
			}
			if found := left(t, data); !slices.Equal(found, []string{"runs/" + localRun, "work/" + localRun}) {
				t.Fatalf("recovery left %v, want the malformed run's files", found)
			}
			if !strings.Contains(log.String(), "kept lost run "+localRun) {
				t.Fatalf("log = %q", log)
			}
		})
	}
}

func TestARunThatCouldNotBeReportedIsReportedOnTheNextStart(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	loseRun(t, data, localRun, marker(1)+"\n")
	reported, log := &reports{answer: errors.New("the control plane is down")}, &strings.Builder{}
	local.RecoverLost(t.Context(), reported.report, log)
	if found := left(t, data); !slices.Equal(found, []string{"runs/" + localRun, "work/" + localRun}) {
		t.Fatalf("a failed report left %v, want the run's files", found)
	}
	if !strings.Contains(log.String(), "the control plane is down") {
		t.Fatalf("log = %q", log)
	}
	reported.answer = nil
	local.RecoverLost(t.Context(), reported.report, io.Discard)
	if len(reported.got) != 2 {
		t.Fatalf("reported %d times, want once on each start", len(reported.got))
	}
	if found := left(t, data); len(found) != 0 {
		t.Fatalf("the second start left %v", found)
	}
}

func TestRecoveryRemovesAWorkspaceWithoutARun(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	loseRun(t, data, localRun, "")
	if err := os.RemoveAll(filepath.Join(data, "runs", localRun)); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(data, "work", "notes")
	if err := os.Mkdir(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	reported := &reports{}
	local.RecoverLost(t.Context(), reported.report, io.Discard)
	if len(reported.got) != 0 {
		t.Fatalf("reported %+v for a workspace without a run", reported.got)
	}
	if found := left(t, data); !slices.Equal(found, []string{"work/notes"}) {
		t.Fatalf("recovery left %v, want only what is not a run's", found)
	}
}

// Each runner would take the other's runs for lost ones.
func TestASecondRunnerOnADataDirectoryRefusesToStart(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	lock, err := local.Lock()
	if err != nil {
		t.Fatal(err)
	}
	runnerConfig := config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile(t), DataDirectory: data, Slots: 1}
	second, err := NewLocal(runnerConfig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	daemon, err := NewDaemon(runnerConfig, second, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Run(t.Context()); err == nil || !strings.Contains(err.Error(), data) || !strings.Contains(err.Error(), "another local runner") {
		t.Fatalf("error = %v, want one that names %s and the other runner", err, data)
	}
	_ = lock.Close()
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := daemon.Run(stopped); err != nil {
		t.Fatalf("the runner did not start once the first had stopped: %v", err)
	}
}

// Every process a run starts is named on disk first, its warm workspace's
// setup included.
func TestAStepsOwnerIsOnDiskBeforeTheStepStarts(t *testing.T) {
	data := t.TempDir()
	executor, _ := buildLocal(t, data)
	record := filepath.Join(data, "runs", localRun, "process-owners")
	recorded := fmt.Sprintf(`grep -qx "$JIDOKA_PROCESS_OWNER" %s`, quote(record))
	request := localRequest(runnerv1.Step{Name: "first", Run: recorded}, runnerv1.Step{Name: "second", Run: recorded})
	request.Repository, request.Vars = "", nil
	request.Warm = &runnerv1.Warm{Key: strings.Repeat("1", 64), Run: recorded}
	if result := executor.Execute(t.Context(), request); result.State != runner.StateSucceeded || result.Warm != runnerv1.WarmBuilt {
		t.Fatalf("result = %+v", result)
	}
	body, err := os.ReadFile(record)
	if err != nil || strings.Count(string(body), "\n") != 3 {
		t.Fatalf("process-owners = %q, err = %v; want the setup's and each step's", body, err)
	}
}

func TestAStepWhoseOwnerCannotBeRecordedNeverStarts(t *testing.T) {
	local, data := newLocal(t, config.Runner{})
	if err := os.MkdirAll(filepath.Join(data, "runs", localRun, "process-owners"), 0o700); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(t.TempDir(), "started")
	result := local.Execute(t.Context(), localRequest(runnerv1.Step{Name: "start", Run: ": > " + quote(started)}))
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "record process owner") {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(started); !os.IsNotExist(err) {
		t.Fatalf("the step started: %v", err)
	}
}
