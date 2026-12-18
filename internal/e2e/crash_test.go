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
	exited  chan struct{}
}

// startProcess also starts a runner, in this process.
func startProcess(t *testing.T, chosen options) *crashable {
	t.Helper()
	found := prepare(t, chosen)
	c := found.startPlaneProcess(t, chosen)
	ctx, cancel := context.WithCancel(context.Background())
	data, runnerLog, runnerDone := found.runRunner(t, ctx, c.address, c.token)
	c.data, c.runnerLog = data, runnerLog
	t.Cleanup(func() {
		cancel()
		if err := <-runnerDone; err != nil {
			t.Error(err)
		}
	})
	return c
}

func (found outside) startPlaneProcess(t *testing.T, chosen options) *crashable {
	t.Helper()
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
	c.system = &system{db: db, store: jobstore.New(db, runStore), runs: runStore, remote: found.remote, output: found.output, github: found.github, log: &lockedBuffer{}, runnerLog: &lockedBuffer{}, address: address, token: token}
	c.start(t)
	t.Cleanup(func() {
		c.stop()
		_ = db.Close()
		if t.Failed() {
			t.Logf("control plane log:\n%s", c.log)
			t.Logf("runner log:\n%s", c.runnerLog)
		}
	})
	return c
}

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

func (c *crashable) kill(t *testing.T) {
	t.Helper()
	if err := c.process.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-c.exited
}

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

func (c *crashable) restart(t *testing.T) {
	t.Helper()
	c.kill(t)
	c.expireLeases(t)
	c.start(t)
}

// expireLeases ends the killed process's leader lease, as its 45 s running out would, so the
// restarted process becomes leader at its first try and the test does not wait the 45 s. A
// lease that has run out is the only way a new process takes over from one it cannot reach.
func (c *crashable) expireLeases(t *testing.T) {
	t.Helper()
	if _, err := c.db.Pool().ExecContext(t.Context(), "UPDATE leader_leases SET lease_expires_at = ?", database.Stamp(time.Now().Add(-time.Second))); err != nil {
		t.Fatal(err)
	}
}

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

// A control plane killed while one job waits at a gate and another waits for
// its pull request's checks starts again with both still waiting. An approval
// then runs the rest of the gated pipeline once, and the other job merges its
// pull request once, when its next look finds the checks passed: DBOS kept the
// wait its workflow planned before the kill. One kill serves both jobs, since
// the wait for checks lasts the default PR interval, a minute.
func TestKillingTheControlPlaneLeavesItsWaitingJobsUnchanged(t *testing.T) {
	output := t.TempDir()
	c := startProcess(t, options{claude: claudeScript, factory: gatedFactory(output, "")})
	c.output = output
	c.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pending", "link": "https://ci.example.test/1"}})
	gated := c.startJob(t, "api:gated", "gated")
	c.waitForState(t, gated.ID, jobs.Waiting)
	// Long enough for the job's workflow to look at the gate and wait there:
	// DBOS on SQLite hears of a wake within a second.
	time.Sleep(2 * time.Second)
	checked := c.startJob(t, "api:ci", "default")
	c.waitForState(t, checked.ID, jobs.PRReady)
	eventually(t, "the control plane to look at the checks", func() bool {
		return slices.ContainsFunc(c.github.Calls(), func(call string) bool { return strings.HasPrefix(call, "pr checks ") })
	})
	c.restart(t)

	t.Run("a job waiting at a gate", func(t *testing.T) {
		if got := c.waitForState(t, gated.ID, jobs.Waiting); got.Gate == nil || got.Gate.Decision != "" {
			t.Fatalf("gate after the restart = %+v", got.Gate)
		}
		if _, err := c.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&jidokav1.ApproveGateRequest{JobId: gated.ID}), c.token)); err != nil {
			t.Fatal(err)
		}
		c.waitForState(t, gated.ID, jobs.Done)
		if steps := c.read(t, "steps"); steps != "before\nafter\n" {
			t.Fatalf("steps = %q", steps)
		}
		history, err := c.runs.ForJob(t.Context(), gated.ID)
		if err != nil || len(history) != 2 || history[0].Status != runs.Waiting || history[1].Status != runs.Succeeded {
			t.Fatalf("runs = %+v, err = %v", history, err)
		}
		if events := c.events(t, gated.ID); events[eventsv1.GateApproved] != 1 || events[eventsv1.RunStarted] != 2 {
			t.Fatalf("events = %v", events)
		}
	})

	t.Run("a job waiting for its checks", func(t *testing.T) {
		c.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pass", "link": "https://ci.example.test/1"}})
		c.waitForState(t, checked.ID, jobs.Done)
		if merged := c.github.Merged(); len(merged) != 1 || merged[0] != "7" {
			t.Fatalf("merged = %v", merged)
		}
		entries, err := c.store.Entries(t.Context(), checked.ID)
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
		if history, err := c.runs.ForJob(t.Context(), checked.ID); err != nil || len(history) != 2 || history[1].Head == "" {
			t.Fatalf("runs = %+v, err = %v; want the run that opened the pull request and its merge gate run", history, err)
		}
	})
}
