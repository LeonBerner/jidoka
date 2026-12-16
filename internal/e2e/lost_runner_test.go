package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// lingeringFactory adds the pipeline lingering: its first run notes its
// process in pid and never ends by itself, and a later run ends at once.
func lingeringFactory(output string) func(t *testing.T, directory string) {
	return func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "lingering.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
retry:
  runner_lost: { retries: 1, backoff: 1s }
steps:
  - name: linger
    run: |
      [ -e %[1]s/pid ] && exit 0
      echo $$ > %[1]s/pid.new && mv %[1]s/pid.new %[1]s/pid
      JIDOKA_TEST_ROLE=linger exec %[2]s
`, output, os.Args[0]), 0o600)
	}
}

// startRunnerProcess starts `jidoka runner start`, a process of its own that a
// test can kill with SIGKILL, and returns its kill.
func (c *crashable) startRunnerProcess(t *testing.T, runnerPath string) (kill func()) {
	t.Helper()
	command := exec.Command(filepath.Join(jidokaBin, "jidoka"), "--config", runnerPath, "runner", "start")
	command.Dir = filepath.Dir(runnerPath)
	command.Stdout, command.Stderr = c.runnerLog, c.runnerLog
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	kill = func() {
		if !killed {
			killed = true
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}
	t.Cleanup(kill)
	return kill
}

// A runner killed in the middle of a run leaves the step running and the job
// on its lease of ten minutes. Started again, it stops the step, tells the
// control plane it lost the run, so the job retries at once, and removes the
// run's files.
func TestAKilledRunnerRecoversItsRunWhenItStartsAgain(t *testing.T) {
	output := t.TempDir()
	chosen := options{factory: lingeringFactory(output)}
	found := prepare(t, chosen)
	c := found.startPlaneProcess(t, chosen)
	c.output = output
	runnerPath := found.writeRunnerConfig(t, c.address, c.token)
	c.data = filepath.Join(found.root, "runner-data")
	kill := c.startRunnerProcess(t, runnerPath)

	job := c.startJob(t, "api:lost", "lingering")
	var pid int
	eventually(t, "the step to start", func() bool {
		body, _ := os.ReadFile(filepath.Join(output, "pid"))
		_, err := fmt.Sscan(string(body), &pid)
		return err == nil
	})
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	// Long enough for the step's shell to become the test binary, whose
	// marker ps on macOS can see.
	time.Sleep(time.Second)
	kill()
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the step ended with its runner: %v", err)
	}

	restarted := time.Now()
	c.startRunnerProcess(t, runnerPath)
	c.waitForState(t, job.ID, jobs.Done)
	if took := time.Since(restarted); took > 2*time.Minute {
		t.Errorf("the job ended %v after the runner started again, so it waited out the lease", took)
	}
	history, err := c.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 2 || history[0].Status != runs.Interrupted || history[1].Status != runs.Succeeded {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	eventually(t, "the step to stop", func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
	c.waitForCleanup(t, history[0].ID)
	c.waitForCleanup(t, history[1].ID)
	if !strings.Contains(c.runnerLog.String(), "reported run "+history[0].ID) {
		t.Errorf("the runner did not say it recovered %s:\n%s", history[0].ID, c.runnerLog)
	}
}
