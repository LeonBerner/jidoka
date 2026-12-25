package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const rexEnv = "JIDOKA_E2E_REX"

type rexServer struct {
	address string
	process *exec.Cmd
}

func startRexServer(t *testing.T) *rexServer {
	t.Helper()
	// The path of a socket has a short limit, which t.TempDir often passes.
	directory, err := os.MkdirTemp("/tmp", "jidoka-rex-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	writeFile(t, filepath.Join(directory, "init.lua"), "", 0o600)
	server := &rexServer{address: "unix://" + filepath.Join(directory, "s.sock")}
	server.process = exec.Command("rex", "server", "run", "--listen", server.address, "--state-dir", filepath.Join(directory, "state"), "--config", filepath.Join(directory, "init.lua"))
	server.process.Env = []string{"HOME=" + os.Getenv("HOME"), "USER=" + os.Getenv("USER"), "PATH=" + os.Getenv("PATH"), "SHELL=/bin/sh"}
	if err := server.process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.kill)
	eventually(t, "a Rex server to answer", func() bool {
		return exec.Command("rex", "-S", server.address, "api", "call", "server.status").Run() == nil
	})
	return server
}

func (s *rexServer) kill() {
	_ = s.process.Process.Kill()
	_ = s.process.Wait()
}

// startOnRex starts a control plane and a runner with two Rex servers on this machine, a and b.
func startOnRex(t *testing.T, chosen options) (*crashable, map[string]*rexServer) {
	t.Helper()
	if os.Getenv(rexEnv) == "" {
		t.Skipf("set %s=1 to use the rex of this machine", rexEnv)
	}
	found := prepare(t, chosen)
	c := found.startPlaneProcess(t, chosen)
	temporary, err := filepath.EvalSymlinks(filepath.Dir(found.root))
	if err != nil {
		t.Fatal(err)
	}
	fake, err := filepath.Abs("../fakegh")
	if err != nil {
		t.Fatal(err)
	}
	hostConfig := filepath.Join(found.root, "host", "runner.yaml")
	writeFile(t, hostConfig, fmt.Sprintf("control_plane: http://unused.example\nenv: [ANTHROPIC_API_KEY]\nsandbox:\n  enabled: true\n  read: [%q]\n  write: [%q]\n", fake, temporary), 0o600)
	// A login shell sets PATH again, so the tab gets the fakes of the test here.
	program := filepath.Join(found.root, "host", "jidoka")
	writeFile(t, program, fmt.Sprintf("#!/bin/sh\ntty >> '"+c.output+"/terminals'\nexport PATH='%s' ANTHROPIC_API_KEY=fixture-anthropic GIT_CONFIG_GLOBAL=/dev/null\nunset GH_TOKEN\nexec '%s' \"$@\"\n", os.Getenv("PATH"), filepath.Join(jidokaBin, "jidoka")), 0o700)

	servers := map[string]*rexServer{"a": startRexServer(t), "b": startRexServer(t)}
	runnerPath := filepath.Join(found.root, "runner.yaml")
	writeFile(t, filepath.Join(found.root, "runner.token"), c.token+"\n", 0o600)
	body := fmt.Sprintf("control_plane: http://%s\ntoken_file: runner.token\ndata_directory: runner-data\nrex:\n  harnesses: [claude]\n  hosts:\n", c.address)
	for _, name := range []string{"a", "b"} {
		body += fmt.Sprintf("    - {name: %s, server: %q, config: %q, jidoka: %q}\n", name, servers[name].address, hostConfig, program)
	}
	writeFile(t, runnerPath, body, 0o600)
	c.data = filepath.Join(found.root, "runner-data")
	c.startRunnerProcess(t, runnerPath)
	return c, servers
}

var placed = regexp.MustCompile(`run (run_[0-9a-f]+) goes to (\w+)`)

func (c *crashable) hostOf(t *testing.T, runID string) string {
	t.Helper()
	for _, match := range placed.FindAllStringSubmatch(c.runnerLog.String(), -1) {
		if match[1] == runID {
			return match[2]
		}
	}
	t.Fatalf("no host for run %s in:\n%s", runID, c.runnerLog)
	return ""
}

func (c *crashable) press(t *testing.T, runID, key string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(c.data, "tabs", runID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var tab struct{ Server, Session, Block string }
	if err := json.Unmarshal(body, &tab); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("rex", "-S", tab.Server, "send-key", "-s", tab.Session, "-b", tab.Block, key).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

func awaitPID(t *testing.T, path string) int {
	t.Helper()
	var pid int
	eventually(t, "a step to start", func() bool {
		body, _ := os.ReadFile(path)
		_, err := fmt.Sscan(string(body), &pid)
		return err == nil
	})
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	return pid
}

func rexPipeline(script string) func(*testing.T, string) {
	return func(t *testing.T, directory string) {
		body := "description: Test.\ntimeout: 20m\nretry:\n  runner_lost: { retries: 1, backoff: 1s }\nsteps:\n  - name: one\n    run: |\n"
		for line := range strings.Lines(script) {
			body += "      " + line
		}
		writeFile(t, filepath.Join(directory, "pipelines", "one.yaml"), body+"\n", 0o600)
	}
}

func resolvedDir(t *testing.T) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return directory
}

func TestInputInTheTabOfARexRunChangesNothing(t *testing.T) {
	shared := resolvedDir(t)
	c, _ := startOnRex(t, options{factory: rexPipeline(fmt.Sprintf("echo x >> %[1]s/count\necho $$ > %[1]s/pid\nwhile [ ! -e %[1]s/go ]; do sleep 0.1; done", shared))})
	job := c.startJob(t, "api:1", "one")
	awaitPID(t, filepath.Join(shared, "pid"))
	history, err := c.runs.ForJob(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		c.press(t, history[0].ID, "enter")
	}
	writeFile(t, filepath.Join(shared, "go"), "", 0o600)
	c.waitForState(t, job.ID, jobs.Done)
	if count, _ := os.ReadFile(filepath.Join(shared, "count")); string(count) != "x\n" {
		t.Errorf("the step ran %d times", strings.Count(string(count), "x"))
	}
	checkNoExchange(t, history[0].ID)
}

func TestAStepOfARexRunCannotWriteToItsTab(t *testing.T) {
	shared := resolvedDir(t)
	c, _ := startOnRex(t, options{factory: rexPipeline(fmt.Sprintf(`echo own > /dev/null
echo $$ > %[1]s/pid
while [ ! -e %[1]s/terminal ]; do sleep 0.1; done
for terminal in /dev/tty "$(cat %[1]s/terminal)"; do
  if (echo raw > "$terminal") 2> /dev/null; then echo "$terminal" >> %[1]s/written; fi
done`, shared))})
	job := c.startJob(t, "api:1", "one")
	awaitPID(t, filepath.Join(shared, "pid"))
	terminal, err := os.ReadFile(filepath.Join(c.output, "terminals"))
	if err != nil || !strings.HasPrefix(string(terminal), "/dev/") {
		t.Fatalf("terminal = %q, err = %v", terminal, err)
	}
	writeFile(t, filepath.Join(shared, "terminal.new"), string(terminal), 0o600)
	if err := os.Rename(filepath.Join(shared, "terminal.new"), filepath.Join(shared, "terminal")); err != nil {
		t.Fatal(err)
	}
	c.waitForState(t, job.ID, jobs.Done)
	if written, _ := os.ReadFile(filepath.Join(shared, "written")); len(written) != 0 {
		t.Errorf("the step wrote to %s", written)
	}
}

// This test takes about nine minutes, because it waits as long as a host and its runner do.
func TestAFrozenRexServerNeverHasItsStepBesideTheNextRun(t *testing.T) {
	shared := resolvedDir(t)
	c, servers := startOnRex(t, options{factory: rexPipeline(fmt.Sprintf(`if [ -e %[1]s/pid ]; then
  if [ $(($(date +%%s) - $(cat %[1]s/beat))) -lt 5 ]; then echo beside > %[1]s/beside; fi
  exit 0
fi
echo $$ > %[1]s/pid
while :; do date +%%s > %[1]s/beat.new && mv %[1]s/beat.new %[1]s/beat; sleep 0.2; done`, shared))})
	job := c.startJob(t, "api:1", "one")
	awaitPID(t, filepath.Join(shared, "pid"))
	history, err := c.runs.ForJob(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	frozen := servers[c.hostOf(t, history[0].ID)]
	if err := frozen.process.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	c.waitForState(t, job.ID, jobs.Done)
	t.Logf("the job ended %s after the freeze", time.Since(began).Round(time.Second))
	if _, err := os.Stat(filepath.Join(shared, "beside")); err == nil {
		t.Error("the first step still ran when the second run started")
	}
	frozen.kill()
	home, _ := os.UserHomeDir()
	_ = os.RemoveAll(filepath.Join(home, ".jidoka-rex-"+history[0].ID))
}

func checkNoExchange(t *testing.T, runID string) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	exchange := filepath.Join(home, ".jidoka-rex-"+runID)
	t.Cleanup(func() { _ = os.RemoveAll(exchange) })
	eventually(t, "the host to remove the run", func() bool {
		_, err := os.Stat(exchange)
		return os.IsNotExist(err)
	})
}

func TestTwoRexServersShareTheJobs(t *testing.T) {
	c, _ := startOnRex(t, options{factory: func(t *testing.T, directory string) {
		// Each run waits for the other, so both must run at once.
		writeFile(t, filepath.Join(directory, "pipelines", "meet.yaml"), `description: Test.
timeout: 5m
steps:
  - name: meet
    run: |
      shared=$(dirname "$(command -v gh)")/state
      touch "$shared/here-$JIDOKA_JOB_ID"
      while [ "$(ls "$shared" | grep -c '^here-')" -lt 2 ]; do sleep 0.1; done
      echo "met as $JIDOKA_JOB_ID"
`, 0o600)
	}})
	first, second := c.startJob(t, "api:1", "meet"), c.startJob(t, "api:2", "meet")
	c.waitForState(t, first.ID, jobs.Done)
	c.waitForState(t, second.ID, jobs.Done)
	hosts := map[string]bool{}
	for _, job := range []string{first.ID, second.ID} {
		history, err := c.runs.ForJob(t.Context(), job)
		if err != nil || len(history) != 1 {
			t.Fatalf("runs = %+v, err = %v", history, err)
		}
		hosts[c.hostOf(t, history[0].ID)] = true
		page, err := c.runs.Events(t.Context(), history[0].ID, 0)
		if err != nil || len(page.Events) == 0 {
			t.Errorf("the run has no activity: %v", err)
		}
		checkNoExchange(t, history[0].ID)
	}
	if !hosts["a"] || !hosts["b"] {
		t.Errorf("hosts = %v, want both", hosts)
	}
}

func TestAKilledRexServerMovesItsJobAndOpensOnePullRequest(t *testing.T) {
	c, servers := startOnRex(t, options{claude: func(output string) string {
		return strings.Replace(claudeScript(output), "#!/bin/sh\n", `#!/bin/sh
if [ ! -e `+output+`/pid ]; then
  echo $$ > `+output+`/pid.new && mv `+output+`/pid.new `+output+`/pid
  sleep 600
fi
`, 1)
	}})
	job := c.startJob(t, "api:lost", "default")
	pid := awaitPID(t, filepath.Join(c.output, "pid"))
	history, err := c.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	first := c.hostOf(t, history[0].ID)
	servers[first].kill()
	killed := time.Now()

	c.waitForState(t, job.ID, jobs.Done)
	t.Logf("the job ended %s after the kill", time.Since(killed).Round(time.Second))
	history, err = c.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) < 2 || history[0].Status != runs.Interrupted {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	if second := c.hostOf(t, history[1].ID); second == first {
		t.Errorf("the job ran again on %s, whose server is gone", first)
	}
	if syscall.Kill(pid, 0) != syscall.ESRCH {
		t.Error("the agent of the lost run still runs")
	}
	created := 0
	for _, call := range c.github.Calls() {
		if strings.HasPrefix(call, "pr create") {
			created++
		}
	}
	if created != 1 {
		t.Errorf("%d pull requests were created, want 1", created)
	}
	for _, run := range history[1:] {
		checkNoExchange(t, run.ID)
	}
	home, _ := os.UserHomeDir()
	_ = os.RemoveAll(filepath.Join(home, ".jidoka-rex-"+history[0].ID))
}
