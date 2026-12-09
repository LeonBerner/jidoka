package e2e

import (
	"context"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// crashable is a system whose control plane is `jidoka start` on SQLite, a
// process of its own, so a test can kill it with SIGKILL and start it again.
type crashable struct {
	*system
	configPath string
	// role is the --role the process runs, or "" for the default.
	role    string
	process *exec.Cmd
	// exited closes when the process has exited.
	exited chan struct{}
}

func startProcess(t *testing.T, chosen options) *crashable {
	t.Helper()
	found := prepare(t, chosen)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	c := &crashable{configPath: found.writeConfig(t, chosen, address)}
	// The test reads the jobs from the database the control plane writes.
	db, err := database.Open(filepath.Join(found.root, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	runStore := runstore.New(db)
	token, err := identity.New(db, fleet.New(db, runStore)).CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	c.system = &system{db: db, store: jobstore.New(db, runStore), runs: runStore, remote: found.remote, output: found.output, github: found.github, log: &lockedBuffer{}, address: address, token: token}
	c.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	data, runnerLog, runnerDone := found.runRunner(t, ctx, address, token)
	c.data, c.runnerLog = data, runnerLog
	t.Cleanup(func() {
		cancel()
		if err := <-runnerDone; err != nil {
			t.Error(err)
		}
		c.stop()
		_ = db.Close()
		if t.Failed() {
			t.Logf("control plane log:\n%s", c.log)
			t.Logf("runner log:\n%s", c.runnerLog)
		}
	})
	return c
}

// start starts `jidoka start` and waits until it answers.
func (c *crashable) start(t *testing.T) {
	t.Helper()
	args := []string{"--config", c.configPath, "start"}
	if c.role != "" {
		args = append(args, "--role="+c.role)
	}
	c.process = exec.Command(filepath.Join(jidokaBin, "jidoka"), args...)
	c.process.Dir = filepath.Dir(c.configPath)
	c.process.Stdout, c.process.Stderr = c.log, c.log
	if err := c.process.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	c.exited = exited
	go func() { _ = c.process.Wait(); close(exited) }()
	eventually(t, "the control plane to answer", func() bool {
		select {
		case <-exited:
			t.Fatalf("the control plane exited:\n%s", c.log)
		default:
		}
		response, err := http.Get("http://" + c.address + "/healthz")
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	})
}

// kill kills the control plane with SIGKILL, so it stops wherever it was.
func (c *crashable) kill(t *testing.T) {
	t.Helper()
	if err := c.process.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-c.exited
}

// stop stops the control plane as an operator does, and kills it if it does not.
func (c *crashable) stop() {
	select {
	case <-c.exited:
		return
	default:
	}
	_ = c.process.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.exited:
	case <-time.After(15 * time.Second):
		_ = c.process.Process.Kill()
		<-c.exited
	}
}

// restart kills the control plane and starts it again on the same database.
func (c *crashable) restart(t *testing.T) {
	t.Helper()
	c.kill(t)
	c.start(t)
}

// events counts a job's events of each type.
func (c *crashable) events(t *testing.T, jobID string) map[eventsv1.Type]int {
	t.Helper()
	records, err := c.store.Events(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	counted := map[eventsv1.Type]int{}
	for _, record := range records {
		counted[record.Type]++
	}
	return counted
}

// A control plane killed while a job waits at a gate starts again with the job
// still waiting, and an approval then runs the rest of its pipeline once.
func TestKillingTheControlPlaneDuringAGateWaitLeavesTheOutcomeUnchanged(t *testing.T) {
	output := t.TempDir()
	c := startProcess(t, options{factory: gatedFactory(output, "")})
	c.output = output
	job := c.startJob(t, "api:gated", "gated")
	c.waitForState(t, job.ID, jobs.Waiting)
	// Long enough for the job's workflow to look at the gate and wait there:
	// DBOS on SQLite hears of a wake within a second.
	time.Sleep(2 * time.Second)
	c.restart(t)

	if got := c.waitForState(t, job.ID, jobs.Waiting); got.Gate == nil || got.Gate.Decision != "" {
		t.Fatalf("gate after the restart = %+v", got.Gate)
	}
	if _, err := c.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&jidokav1.ApproveGateRequest{JobId: job.ID}), c.token)); err != nil {
		t.Fatal(err)
	}
	c.waitForState(t, job.ID, jobs.Done)
	if steps := c.read(t, "steps"); steps != "before\nafter\n" {
		t.Fatalf("steps = %q", steps)
	}
	history, err := c.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 2 || history[0].Status != runs.Waiting || history[1].Status != runs.Succeeded {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	if events := c.events(t, job.ID); events[eventsv1.GateApproved] != 1 || events[eventsv1.RunStarted] != 2 {
		t.Fatalf("events = %v", events)
	}
}

// A control plane killed while a job waits for its pull request's checks
// starts again and merges the pull request once, when its next look finds the
// checks passed. The look comes when the job's workflow planned it before the
// kill: DBOS kept the wait.
func TestKillingTheControlPlaneDuringACIWaitLeavesTheOutcomeUnchanged(t *testing.T) {
	c := startProcess(t, options{claude: claudeScript})
	c.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pending", "link": "https://ci.example.test/1"}})
	job := c.startJob(t, "api:ci", "default")
	c.waitForState(t, job.ID, jobs.PRReady)
	eventually(t, "the control plane to look at the checks", func() bool {
		return slices.ContainsFunc(c.github.Calls(), func(call string) bool { return strings.HasPrefix(call, "pr checks ") })
	})
	c.restart(t)

	c.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pass", "link": "https://ci.example.test/1"}})
	c.waitForState(t, job.ID, jobs.Done)
	if merged := c.github.Merged(); len(merged) != 1 || merged[0] != "7" {
		t.Fatalf("merged = %v", merged)
	}
	entries, err := c.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	mergedMessages := 0
	for _, entry := range entries {
		if entry.Body == "Merged: https://github.com/owner/repo/pull/7" {
			mergedMessages++
		}
	}
	if mergedMessages != 1 {
		t.Fatalf("the job says it merged %d times: %+v", mergedMessages, entries)
	}
	if history, err := c.runs.ForJob(t.Context(), job.ID); err != nil || len(history) != 2 || history[1].Head == "" {
		t.Fatalf("runs = %+v, err = %v; want the run that opened the pull request and its merge gate run", history, err)
	}
}
