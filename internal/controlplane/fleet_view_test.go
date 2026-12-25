package controlplane_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func theFleet(t *testing.T, p *planetest.Plane) *jidokav1.ListRunnersResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Runners.ListRunners, &jidokav1.ListRunnersRequest{})
}

func isOnline(t *testing.T, runner *planetest.Runner, hello runnerv1.Hello) {
	t.Helper()
	runner.Hello = hello
	if _, err := runner.Exchange(t); err != nil {
		t.Fatal(err)
	}
}

func laptop(harnesses ...string) runnerv1.Hello {
	return runnerv1.Hello{Harnesses: append([]string{runnerv1.StepsHarness}, harnesses...), Probed: true, Kind: "local", Slots: 1}
}

func waitsFor(t *testing.T, p *planetest.Plane, id string) *jidokav1.RunnerLacks {
	t.Helper()
	for _, reason := range p.Job(t, id).GetWait().GetReasons() {
		if lacks := reason.GetRunnerLacks(); lacks != nil {
			return lacks
		}
	}
	return nil
}

func queuedOn(t *testing.T, p *planetest.Plane, key, pipeline, harness string) string {
	t.Helper()
	request := planetest.NewJob(key)
	request.Pipeline, request.Options = pipeline, &jidokav1.AgentOptions{Harness: &harness}
	id := p.StartJob(t, request).Id
	p.Queued(t, id)
	return id
}

func startsWith(pipeline string) func(*config.Config) {
	return func(settings *config.Config) { settings.Server.DefaultPipeline = pipeline }
}

func TestRunnersListShowsSlotsJobsAndQueue(t *testing.T) {
	loaded := planetest.Pipelines(
		factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}},
		factory.Pipeline{Name: "review", Steps: []runnerv1.Step{{Name: "review", Run: "jidoka agent review"}}},
	)
	loaded.Agents = map[string]contract.Agent{"review": {Name: "review", AgentOptions: contract.AgentOptions{Harness: "codex"}}}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	runner := p.NewRunner(t, "runner-1")
	p.StartJob(t, planetest.NewJob("taken"))
	run := runner.Next(t)
	queuedOn(t, p, "waiting", "review", "")
	runner.Hello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Probed: true, Kind: "kubernetes", Slots: 4}
	if again := runner.Look(t); again != nil {
		t.Fatalf("a second run = %+v", again)
	}
	fleet := theFleet(t, p)
	if len(fleet.Runners) != 1 {
		t.Fatalf("runners = %v", fleet.Runners)
	}
	got := fleet.Runners[0]
	if got.Kind != "kubernetes" || got.Slots != 4 || got.LastContact == nil {
		t.Fatalf("runner = %v", got)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].RunId != run.RunID || got.Jobs[0].JobId != run.JobID || got.Jobs[0].StartedAt == nil {
		t.Fatalf("jobs = %v", got.Jobs)
	}
	if fleet.Queue.Waiting != 1 || fleet.Queue.OldestQueuedAt == nil {
		t.Fatalf("queue = %v", fleet.Queue)
	}
}

func TestTheFleetComesWithTheHarnessesThatJidokaKnows(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	served := map[string]*jidokav1.Harness{}
	for _, known := range theFleet(t, p).Harnesses {
		served[known.Name] = known
	}
	if names := slices.Sorted(maps.Keys(served)); !slices.Equal(names, contract.HarnessNames()) {
		t.Fatalf("harnesses = %v, want %v", names, contract.HarnessNames())
	}
	claude := served["claude"]
	if claude.Title != "Claude Code" || !claude.Advisor || len(claude.ModelExamples) == 0 {
		t.Errorf("claude = %v", claude)
	}
	for name, served := range served {
		for _, effort := range served.Efforts {
			if err := contract.ValidateAgentOptions(contract.AgentOptions{Harness: name, Effort: effort}); err != nil {
				t.Errorf("the API offers an effort that a job cannot ask for: %v", err)
			}
		}
	}
}

func TestARunnerIsOnlineUntilItMakesNoContactForTheWindow(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	p := planetest.Start(t, planetest.Options{Clock: clock})
	isOnline(t, p.NewRunner(t, "old-laptop"), laptop())
	clock.Advance(fleet.OnlineWindow - time.Second)
	if runner := theFleet(t, p).Runners[0]; !runner.Online {
		t.Errorf("a second before the window ends, the runner is offline: %v", runner)
	}
	clock.Advance(time.Second)
	if runner := theFleet(t, p).Runners[0]; runner.Online {
		t.Errorf("when the window ends, the runner is online: %v", runner)
	}
}

func TestRemoveRunnerForgetsOnlyAnIdleOfflineRunner(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	p := planetest.Start(t, planetest.Options{Clock: clock})
	remove := func(name string) error {
		_, err := planetest.Call(t, p.Operator.Runners.RemoveRunner, &jidokav1.RemoveRunnerRequest{Name: name})
		return err
	}
	p.StartJob(t, planetest.NewJob("held"))
	run := p.NewRunner(t, "runner-1").Next(t)
	isOnline(t, p.NewRunner(t, "old-laptop"), laptop())
	if err := remove("runner-1"); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "online") {
		t.Fatalf("removing an online runner = %v", err)
	}
	clock.Advance(fleet.OnlineWindow + time.Second)
	if err := remove("runner-1"); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "running jobs") {
		t.Fatalf("removing a runner with run %s = %v", run.RunID, err)
	}
	if err := remove("nobody"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("removing an unknown runner = %v", err)
	}
	if err := remove("old-laptop"); err != nil {
		t.Fatalf("removing an idle offline runner: %v", err)
	}
	if left := theFleet(t, p).Runners; len(left) != 1 || left[0].Name != "runner-1" {
		t.Fatalf("runners after removal = %v", left)
	}
}

func TestQueuedRunsSayWhichHarnessTheyWaitFor(t *testing.T) {
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "jidoka agent implement"}}},
			"review":  {Name: "review", Steps: []runnerv1.Step{{Name: "review", Run: "jidoka agent review\n# jidoka agent agy"}}},
		},
		Agents: map[string]contract.Agent{
			"implement": {Name: "implement", AgentOptions: contract.AgentOptions{Harness: "claude"}},
			"review":    {Name: "review", AgentOptions: contract.AgentOptions{Harness: "codex"}},
			"agy":       {Name: "agy", AgentOptions: contract.AgentOptions{Harness: "agy"}},
		},
	}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	queuedOn(t, p, "first", "review", "")
	review := queuedOn(t, p, "second", "review", "")
	implement := queuedOn(t, p, "third", "default", "")
	blocked := func() []*jidokav1.BlockedRuns {
		t.Helper()
		return theFleet(t, p).Queue.Blocked
	}
	if got := blocked(); len(got) != 0 {
		t.Fatalf("with no runner online the queue waits for any runner, not a harness: %+v", got)
	}
	runner := p.NewRunner(t, "laptop")
	isOnline(t, runner, laptop("claude"))
	if got := blocked(); len(got) != 1 || !slices.Equal(got[0].Harnesses, []string{"codex"}) || got[0].Waiting != 2 {
		t.Fatalf("blocked = %v", got)
	}
	if got := waitsFor(t, p, review).GetHarnesses(); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("waiting_for = %v", got)
	}
	if got := waitsFor(t, p, implement).GetHarnesses(); got != nil {
		t.Fatalf("a job an online runner can take waits for no harness: %v", got)
	}
	isOnline(t, runner, laptop("claude", "codex"))
	if got := blocked(); len(got) != 0 {
		t.Fatalf("blocked = %+v", got)
	}
}

func TestBlockedQueueAccountsForJobHarnessOverrides(t *testing.T) {
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"claude-pipeline": {Name: "claude-pipeline", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent coder"}}},
			"codex-pipeline":  {Name: "codex-pipeline", Steps: []runnerv1.Step{{Name: "review", Run: "jidoka agent reviewer"}}},
		},
		Agents: map[string]contract.Agent{
			"coder":    {Name: "coder", AgentOptions: contract.AgentOptions{Harness: "claude"}},
			"reviewer": {Name: "reviewer", AgentOptions: contract.AgentOptions{Harness: "codex"}},
		},
	}
	p := planetest.Start(t, planetest.Options{Factory: loaded, Config: startsWith("claude-pipeline")})
	queuedOn(t, p, "override-to-codex", "claude-pipeline", "codex")
	queuedOn(t, p, "override-to-claude", "codex-pipeline", "claude")
	isOnline(t, p.NewRunner(t, "claude-only"), laptop("claude"))

	fleet := theFleet(t, p)
	if len(fleet.Queue.Blocked) != 1 || !slices.Equal(fleet.Queue.Blocked[0].Harnesses, []string{"codex"}) || fleet.Queue.Blocked[0].Waiting != 1 {
		t.Fatalf("blocked = %v, want 1 waiting for [codex]", fleet.Queue.Blocked)
	}
}

func TestQueuedRunsSayWhichIsolationTheyWaitFor(t *testing.T) {
	loaded := &factory.Factory{Pipelines: map[string]factory.Pipeline{
		"untrusted": {Name: "untrusted", Isolation: runnerv1.IsolationGVisor, Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
	}}
	p := planetest.Start(t, planetest.Options{Factory: loaded, Config: startsWith("untrusted")})
	job := queuedOn(t, p, "untrusted", "untrusted", "")
	docker := p.NewRunner(t, "docker-host")
	docker.Hello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Isolation: runnerv1.IsolationContainer, Kind: "docker", Slots: 1}
	if run := docker.Look(t); run != nil {
		t.Fatalf("a container runner got %+v", run)
	}

	listed := theFleet(t, p)
	if len(listed.Runners) != 1 || listed.Runners[0].Isolation != jidokav1.Isolation_ISOLATION_CONTAINER {
		t.Fatalf("runners = %v, want one that gives container isolation", listed.Runners)
	}
	if blocked := listed.Queue.Blocked; len(blocked) != 1 || blocked[0].Isolation != jidokav1.Isolation_ISOLATION_GVISOR || len(blocked[0].Harnesses) != 0 || len(blocked[0].Labels) != 0 || blocked[0].Waiting != 1 {
		t.Fatalf("blocked = %v, want 1 run waiting for gvisor", blocked)
	}
	if got := waitsFor(t, p, job).GetIsolation(); got != jidokav1.Isolation_ISOLATION_GVISOR {
		t.Fatalf("the job waits for %v, want gvisor", got)
	}
	checks := planetest.Must(t, p.Operator.Setup.GetSetup, &jidokav1.GetSetupRequest{}).Setup.Checks
	if agents := checks[slices.IndexFunc(checks, func(check *jidokav1.SetupCheck) bool { return check.Name == "Agents" })]; agents.Ok || !strings.Contains(agents.Detail, "untrusted needs isolation gvisor") || !strings.Contains(agents.Fix, "isolation") || strings.Contains(agents.Fix, "harness") {
		t.Fatalf("agents = %+v", agents)
	}

	gvisor := p.NewRunner(t, "gvisor-host")
	gvisor.Hello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Isolation: runnerv1.IsolationGVisor, Kind: "docker (runsc)", Slots: 1}
	if run := gvisor.Look(t); run == nil || run.JobID != job {
		t.Fatalf("a gVisor runner got %+v, want job %s", run, job)
	}
	listed = theFleet(t, p)
	host := slices.IndexFunc(listed.Runners, func(runner *jidokav1.Runner) bool { return runner.Name == "gvisor-host" })
	if host < 0 || listed.Runners[host].Isolation != jidokav1.Isolation_ISOLATION_GVISOR || len(listed.Queue.Blocked) != 0 {
		t.Fatalf("runners = %v, queue = %v", listed.Runners, listed.Queue)
	}
}

func TestAHelloRecordsLabelsAndTheQueueSaysWhichLabelsARunWaitsFor(t *testing.T) {
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"ios":     {Name: "ios", RunsOn: []string{"arm64", "macos"}, Steps: []runnerv1.Step{{Name: "build", Run: "xcodebuild"}}},
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
		},
	}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	runner := p.NewRunner(t, "runner-1")
	runner.Hello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Labels: []string{"bad label"}}
	if _, err := runner.Exchange(t); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad labels = %v", err)
	}
	mac := laptop()
	mac.Labels = []string{" MacOS ", "macos"}
	isOnline(t, runner, mac)
	job := queuedOn(t, p, "ios-blocked", "ios", "")
	if run := runner.Look(t); run != nil {
		t.Fatalf("run = %+v, want none", run)
	}

	fleet := theFleet(t, p)
	if len(fleet.Runners) != 1 || !slices.Equal(fleet.Runners[0].Labels, []string{"macos"}) {
		t.Fatalf("runners = %v", fleet.Runners)
	}
	if len(fleet.Queue.Blocked) != 1 || !slices.Equal(fleet.Queue.Blocked[0].Labels, []string{"arm64"}) || len(fleet.Queue.Blocked[0].Harnesses) != 0 || fleet.Queue.Blocked[0].Waiting != 1 {
		t.Fatalf("blocked = %v", fleet.Queue.Blocked)
	}

	detail := p.Job(t, job)
	if lacks := waitsFor(t, p, job); !slices.Equal(detail.Job.RunsOn, []string{"arm64", "macos"}) || len(lacks.GetHarnesses()) != 0 || !slices.Equal(lacks.GetLabels(), []string{"arm64"}) {
		t.Fatalf("detail = %v", detail)
	}

	studio := p.NewRunner(t, "mac-studio")
	studio.Hello = laptop()
	studio.Hello.Labels = []string{"macos", "arm64"}
	if run := studio.Look(t); run == nil || run.JobID != job {
		t.Fatalf("run = %+v, want job %s", run, job)
	}
}
