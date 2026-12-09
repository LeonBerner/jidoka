package controlplane

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestRunnersListShowsSlotsJobsAndQueue(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if again := f.nextRun(t, f.token, runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "kubernetes", Slots: 4}); again != nil {
		t.Fatalf("a second run = %+v", again)
	}
	waiting, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "Waiting", Body: "Wait", Agent: "default", CreatedBy: "alice", SourceKey: "api:waiting"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.QueueRun(t.Context(), waiting.ID, "codex", nil); err != nil {
		t.Fatal(err)
	}
	fleet := f.listRunners(t, f.token)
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

// An operator can remove a runner that is offline and idle, such as an old
// laptop, but not one that is online or still holds a running job.
func TestRemoveRunnerForgetsOnlyAnIdleOfflineRunner(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	operator := f.newToken(t, "alice", identity.RoleOperator)
	if _, err := f.removeRunner(t, "runner-1", operator); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "online") {
		t.Fatalf("removing an online runner = %v", err)
	}
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	f.fleet.SetClock(func() time.Time { return lastWeek })
	for _, name := range []string{"runner-1", "old-laptop"} {
		if err := f.fleet.RecordRunner(t.Context(), name, runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Probed: true, Kind: "local", Slots: 1}); err != nil {
			t.Fatal(err)
		}
	}
	f.fleet.SetClock(time.Now)
	if _, err := f.removeRunner(t, "runner-1", operator); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "running jobs") {
		t.Fatalf("removing a runner with run %s = %v", run.RunID, err)
	}
	if _, err := f.removeRunner(t, "nobody", operator); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("removing an unknown runner = %v", err)
	}
	if _, err := f.removeRunner(t, "old-laptop", ""); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("removing without a token = %v", err)
	}
	if _, err := f.removeRunner(t, "old-laptop", operator); err != nil {
		t.Fatalf("removing an idle offline runner: %v", err)
	}
	if fleet := f.listRunners(t, operator); len(fleet.Runners) != 1 || fleet.Runners[0].Name != "runner-1" {
		t.Fatalf("runners after removal = %v", fleet.Runners)
	}
}

// A queued job whose agents need a harness no online runner has says which
// one it waits for, on the Runners page and on the job.
func TestQueuedRunsSayWhichHarnessTheyWaitFor(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "jidoka agent implement"}}},
			"review":  {Name: "review", Steps: []runnerv1.Step{{Name: "review", Run: "jidoka agent review\n# jidoka agent agy"}}},
		},
		Agents: map[string]harness.Agent{
			"implement": {Name: "implement", Harness: "claude"},
			"review":    {Name: "review", Harness: "codex"},
			"agy":       {Name: "agy", Harness: "agy"},
		},
	}
	f.server.engine.Factory = f.server.factory
	queue := func(key, pipeline string) jobstore.Job {
		t.Helper()
		job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: key, Body: "Do it", Agent: pipeline, CreatedBy: "alice", SourceKey: key})
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	first := queue("first", "review")
	review := queue("second", "review")
	implement := queue("third", "default")
	advance(t, f.server.engine, first.ID, review.ID, implement.ID)
	blocked := func() []*jidokav1.BlockedRuns {
		t.Helper()
		return f.listRunners(t, f.token).Queue.Blocked
	}
	waitingFor := func(id string) []string {
		t.Helper()
		return f.jobDetail(t, id).WaitingForHarnesses
	}
	if got := blocked(); len(got) != 0 {
		t.Fatalf("with no runner online the queue waits for any runner, not a harness: %+v", got)
	}
	if err := f.fleet.RecordRunner(t.Context(), "laptop", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness, "claude"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if got := blocked(); len(got) != 1 || !slices.Equal(got[0].Harnesses, []string{"codex"}) || got[0].Waiting != 2 {
		t.Fatalf("blocked = %v", got)
	}
	if got := waitingFor(review.ID); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("waiting_for = %v", got)
	}
	if got := waitingFor(implement.ID); got != nil {
		t.Fatalf("a job an online runner can take waits for no harness: %v", got)
	}
	if err := f.fleet.RecordRunner(t.Context(), "laptop", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness, "claude", "codex"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if got := blocked(); len(got) != 0 {
		t.Fatalf("blocked = %+v", got)
	}
}

func TestBlockedQueueAccountsForJobHarnessOverrides(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"claude-pipeline": {Name: "claude-pipeline", Steps: []runnerv1.Step{{Name: "implement", Run: "jidoka agent coder"}}},
			"codex-pipeline":  {Name: "codex-pipeline", Steps: []runnerv1.Step{{Name: "review", Run: "jidoka agent reviewer"}}},
		},
		Agents: map[string]harness.Agent{
			"coder":    {Name: "coder", Harness: "claude"},
			"reviewer": {Name: "reviewer", Harness: "codex"},
		},
	}
	f.server.engine.Factory = f.server.factory

	// Claude pipeline overridden to codex -> blocked when only claude runner is online.
	toCodex, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "schedule:override-to-codex", Origin: jobstore.OriginSchedule, Repo: "owner/repo",
		Title: "override-to-codex", Body: "Run with codex", Agent: "claude-pipeline", Harness: "codex",
		CreatedBy: "alice", SourceKey: "override-to-codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Codex pipeline overridden to claude -> NOT blocked when claude runner is online.
	toClaude, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "schedule:override-to-claude", Origin: jobstore.OriginSchedule, Repo: "owner/repo",
		Title: "override-to-claude", Body: "Run with claude", Agent: "codex-pipeline", Harness: "claude",
		CreatedBy: "alice", SourceKey: "override-to-claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, toCodex.ID, toClaude.ID)
	if err := f.fleet.RecordRunner(t.Context(), "claude-only", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness, "claude"}, Probed: true, Kind: "local", Slots: 1}); err != nil {
		t.Fatal(err)
	}

	fleet := f.listRunners(t, f.token)
	if len(fleet.Queue.Blocked) != 1 || !slices.Equal(fleet.Queue.Blocked[0].Harnesses, []string{"codex"}) || fleet.Queue.Blocked[0].Waiting != 1 {
		t.Fatalf("blocked = %v, want 1 waiting for [codex]", fleet.Queue.Blocked)
	}
}

// A queued job whose pipeline needs more isolation than any online runner
// gives says so on the Runners page, on the job and in Settings, and each
// runner says what isolation it gives.
func TestQueuedRunsSayWhichIsolationTheyWaitFor(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{Pipelines: map[string]factory.Pipeline{
		"untrusted": {Name: "untrusted", Isolation: runnerv1.IsolationGVisor, Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
	}}
	f.server.engine.Factory = f.server.factory
	job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "Untrusted", Body: "Read the issue", Agent: "untrusted", CreatedBy: "alice", SourceKey: "untrusted"})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, job.ID)
	docker := runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Isolation: runnerv1.IsolationContainer, Kind: "docker", Slots: 1}
	if run := f.nextRun(t, f.token, docker); run != nil {
		t.Fatalf("a container runner got %+v", run)
	}

	listed := f.listRunners(t, f.token)
	if len(listed.Runners) != 1 || listed.Runners[0].Isolation != jidokav1.Isolation_ISOLATION_CONTAINER {
		t.Fatalf("runners = %v, want one that gives container isolation", listed.Runners)
	}
	if blocked := listed.Queue.Blocked; len(blocked) != 1 || blocked[0].Isolation != jidokav1.Isolation_ISOLATION_GVISOR || len(blocked[0].Harnesses) != 0 || len(blocked[0].Labels) != 0 || blocked[0].Waiting != 1 {
		t.Fatalf("blocked = %v, want 1 run waiting for gvisor", blocked)
	}
	if got := f.jobDetail(t, job.ID).WaitingForIsolation; got != jidokav1.Isolation_ISOLATION_GVISOR {
		t.Fatalf("the job waits for %v, want gvisor", got)
	}
	if agents := check(f.getSetup(t, false), "Agents"); agents.Ok || !strings.Contains(agents.Detail, "untrusted needs isolation gvisor") || !strings.Contains(agents.Fix, "isolation") || strings.Contains(agents.Fix, "harness") {
		t.Fatalf("agents = %+v", agents)
	}

	// Another machine, with its own token, gives gVisor.
	gvisor := runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Isolation: runnerv1.IsolationGVisor, Kind: "docker (runsc)", Slots: 1}
	if run := f.nextRun(t, f.newRunnerToken(t, "gvisor-host"), gvisor); run == nil || run.JobID != job.ID {
		t.Fatalf("a gVisor runner got %+v, want job %s", run, job.ID)
	}
	if listed := f.listRunners(t, f.token); listed.Runners[0].Isolation != jidokav1.Isolation_ISOLATION_GVISOR || len(listed.Queue.Blocked) != 0 {
		t.Fatalf("runners = %v, queue = %v", listed.Runners, listed.Queue)
	}
}

func TestMissingRequirementsNamesWhatTheClosestRunnerLacks(t *testing.T) {
	probed := func(harnesses ...string) fleet.Runner { return fleet.Runner{Harnesses: harnesses, Probed: true} }
	want := needs{harnesses: []string{"agy", "claude", "codex"}}
	for _, test := range []struct {
		name   string
		online []fleet.Runner
		want   []string
	}{
		{"no runner online", nil, nil},
		{"a runner has them all", []fleet.Runner{probed("claude"), probed("agy", "claude", "codex")}, nil},
		{"a runner that did not look may have them", []fleet.Runner{probed(), {}}, nil},
		{"the closest runner", []fleet.Runner{probed("claude"), probed("agy", "claude"), probed("codex")}, []string{"codex"}},
		{"the first of equals", []fleet.Runner{probed("claude"), probed("codex")}, []string{"agy", "codex"}},
	} {
		if got := missingRequirements(test.online, want).harnesses; !slices.Equal(got, test.want) {
			t.Errorf("%s: missing = %v, want %v", test.name, got, test.want)
		}
	}
	if got := missingRequirements([]fleet.Runner{probed()}, needs{}); got.count() != 0 {
		t.Errorf("a job that needs nothing: missing = %+v", got)
	}

	gvisor := needs{isolation: runnerv1.IsolationGVisor}
	container := fleet.Runner{Isolation: runnerv1.IsolationContainer}
	if got := missingRequirements([]fleet.Runner{container, {}}, gvisor); got.isolation != runnerv1.IsolationGVisor || got.count() != 1 {
		t.Errorf("no runner gives gVisor: missing = %+v, want isolation gvisor", got)
	}
	if got := missingRequirements([]fleet.Runner{container, {Isolation: runnerv1.IsolationMicroVM}}, gvisor); got.count() != 0 {
		t.Errorf("a microVM runner gives more than gVisor: missing = %+v", got)
	}
}

func TestAHelloRecordsLabelsAndTheQueueSaysWhichLabelsARunWaitsFor(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"ios":     {Name: "ios", RunsOn: []string{"arm64", "macos"}, Steps: []runnerv1.Step{{Name: "build", Run: "xcodebuild"}}},
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
		},
	}
	f.server.engine.Factory = f.server.factory

	// A hello with an invalid label is refused.
	if _, err := f.exchange(t, f.token, runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Labels: []string{"bad label"}}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad labels = %v", err)
	}

	// A hello's labels are normalized and recorded.
	if run := f.nextRun(t, f.token, runnerv1.Hello{
		Harnesses: []string{runnerv1.StepsHarness},
		Labels:    []string{" MacOS ", "macos"},
		Kind:      "local",
		Slots:     2,
		Probed:    true,
	}); run != nil {
		t.Fatalf("run = %+v, want none", run)
	}

	iosJob, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "api", Repo: "owner/repo", Title: "iOS build", Body: "Build", Agent: "ios", CreatedBy: "alice", SourceKey: "ios-blocked",
	})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, iosJob.ID)

	// Runner only has [macos], so ios job (needs [arm64, macos]) is waiting for [arm64].
	fleet := f.listRunners(t, f.token)
	if len(fleet.Runners) != 1 || !slices.Equal(fleet.Runners[0].Labels, []string{"macos"}) {
		t.Fatalf("runners = %v", fleet.Runners)
	}
	if len(fleet.Queue.Blocked) != 1 || !slices.Equal(fleet.Queue.Blocked[0].Labels, []string{"arm64"}) || len(fleet.Queue.Blocked[0].Harnesses) != 0 || fleet.Queue.Blocked[0].Waiting != 1 {
		t.Fatalf("blocked = %v", fleet.Queue.Blocked)
	}

	detail := f.jobDetail(t, iosJob.ID)
	if !slices.Equal(detail.Job.RunsOn, []string{"arm64", "macos"}) || len(detail.WaitingForHarnesses) != 0 || !slices.Equal(detail.WaitingForLabels, []string{"arm64"}) {
		t.Fatalf("detail = %v", detail)
	}

	// Another machine, with its own token and both labels, is given the job.
	run := f.nextRun(t, f.newRunnerToken(t, "mac-studio"), runnerv1.Hello{
		Harnesses: []string{runnerv1.StepsHarness},
		Labels:    []string{"macos", "arm64"},
		Kind:      "local",
		Slots:     2,
		Probed:    true,
	})
	if run == nil || run.JobID != iosJob.ID {
		t.Fatalf("run = %+v, want job %s", run, iosJob.ID)
	}
}
