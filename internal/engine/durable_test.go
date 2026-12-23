package engine

import (
	"context"
	"crypto/rand"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

type durableDatabase struct {
	path, schema string
}

func newDurableDatabase(t *testing.T) durableDatabase {
	t.Helper()
	pgURL := os.Getenv(databasetest.Env)
	if pgURL == "" {
		path := databasetest.SQLitePath(t)
		durableTemplate.Copy(t, path)
		return durableDatabase{path: path}
	}
	found := durableDatabase{path: databasetest.PostgresDSN(t, pgURL), schema: "dbos_" + strings.ToLower(rand.Text()[:12])}
	db, err := database.Open(found.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = db.Pool().ExecContext(ctx, "DROP SCHEMA IF EXISTS "+found.schema+" CASCADE")
		_ = db.Close()
	})
	return found
}

var durableTemplate = databasetest.NewTemplate(func(path string) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	durable, err := NewDurable(New(Options{}), path)
	if err != nil {
		return err
	}
	return durable.Close()
})

func (d durableDatabase) engine(t *testing.T) *Engine {
	t.Helper()
	db, err := database.Open(d.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	return New(Options{
		Store:     store,
		Runs:      runStore,
		Snapshots: factory.NewStore(db, store),
		Fleet:     fleet.New(db, runStore),
		Factory: &factory.Factory{Pipelines: map[string]factory.Pipeline{
			"default":        testPipeline(),
			"queued-briefly": waitsForAGPU(5 * time.Second),
			"merging":        mergingPipeline(),
			"gated":          gatedPipeline("gated", 0),
			"gated-briefly":  gatedPipeline("gated-briefly", 5*time.Second),
			"retrying": retryingPipeline("retrying", factory.Retry{
				RunnerLost: every(2, 100*time.Millisecond),
				RunFailed:  every(1, time.Second),
			}),
		}},
		RunTimeout: time.Hour,
		Handle:     "jidoka-bot",
		PRInterval: 50 * time.Millisecond,
	})
}

func (d durableDatabase) durable(t *testing.T, e *Engine) *Durable {
	t.Helper()
	durable, err := newDurable(e, d.path, d.schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = durable.Close() })
	return durable
}

func gatedPipeline(name string, timeout time.Duration) factory.Pipeline {
	return factory.Pipeline{Name: name, Steps: []runnerv1.Step{
		{Name: "checkout", Run: "gh repo clone"},
		{Name: "approve", Gate: &runnerv1.Gate{Message: "Go on?", TimeoutMillis: timeout.Milliseconds()}},
		{Name: "work", Run: "claude -p"},
	}}
}

func lead(t *testing.T, d *Durable) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	stop = sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return stop
}

func startDurableJob(t *testing.T, d *Durable, pipeline string) jobstore.Job {
	t.Helper()
	job, created, err := d.Start(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: pipeline, CreatedBy: "alice", SourceKey: "api:" + rand.Text()})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

func within(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func claim(t *testing.T, e *Engine) *runnerv1.RunRequest {
	t.Helper()
	var request *runnerv1.RunRequest
	within(t, "a queued run", func() bool {
		request = assign(t, e)
		return request != nil
	})
	return request
}

func handsOver(t *testing.T, e *Engine, completion runnerv1.Completion) {
	t.Helper()
	complete(t, e, claim(t, e).RunID, succeed(runnerv1.OutcomeNoChange, "Opened a pull request."))
	gate := claim(t, e)
	if gate.HeadSHA == "" {
		t.Fatalf("run %s is not a merge gate run", gate.RunID)
	}
	complete(t, e, gate.RunID, completion)
}

func pauseAtTheGate(t *testing.T, e *Engine, run *runnerv1.RunRequest) {
	t.Helper()
	checkpoint := &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "abc123", BaseRef: "origin/main"}
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Waiting), GateStep: "approve", Checkpoint: checkpoint})
	if got := state(t, e, run.JobID); got != jobs.Waiting {
		t.Fatalf("state = %s, want waiting", got)
	}
}

func reaches(t *testing.T, e *Engine, jobID string, want jobs.State) jobstore.Job {
	t.Helper()
	var job jobstore.Job
	within(t, "job "+string(want), func() bool {
		job = jobOf(t, e, jobID)
		return job.State == want
	})
	return job
}

func waitsAtTheGate(t *testing.T, d *Durable, jobID string) {
	t.Helper()
	within(t, "the job's workflow to wait at the gate", func() bool {
		workflows := workflowsOf(t, d, jobID)
		if len(workflows) != 1 {
			return false
		}
		recorded, err := dbos.GetWorkflowSteps(d.client, workflows[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		advanced := 0
		for _, step := range recorded {
			if step.StepName == "advance" {
				advanced++
			}
		}
		return advanced >= 2 && recorded[len(recorded)-1].StepName == "DBOS.sleep"
	})
}

func workflowsOf(t *testing.T, d *Durable, jobID string) []dbos.WorkflowStatus {
	t.Helper()
	listed, err := dbos.ListWorkflows(d.client, dbos.WithFilterWorkflowIDPrefix(jobID+"-"))
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

func ends(t *testing.T, d *Durable, jobID string) {
	t.Helper()
	within(t, "the job's workflow to end", func() bool {
		for _, workflow := range workflowsOf(t, d, jobID) {
			if workflow.Status != dbos.WorkflowStatusSuccess {
				return false
			}
		}
		return true
	})
}

func oneWorkflowDidTheWork(t *testing.T, d *Durable, jobID string) {
	t.Helper()
	workflows := workflowsOf(t, d, jobID)
	if len(workflows) == 0 {
		t.Fatal("the job had no workflow")
	}
	for i, late := range workflows[1:] {
		steps, err := dbos.GetWorkflowSteps(d.client, late.ID)
		if err != nil {
			t.Fatal(err)
		}
		before := workflows[i]
		overlaps := !late.StartedAt.IsZero() && (before.CompletedAt.IsZero() || late.StartedAt.Before(before.CompletedAt))
		if overlaps || len(steps) > 1 {
			t.Fatalf("workflow %s took %d steps from %s, and the one before it ended at %s; want one workflow at a time, and only a look at the ended job", late.ID, len(steps), late.StartedAt, before.CompletedAt)
		}
	}
}

func eventsOf(t *testing.T, e *Engine, jobID string) map[eventsv1.Type]int {
	t.Helper()
	records, err := e.Store.Events(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	counted := map[eventsv1.Type]int{}
	for _, record := range records {
		counted[record.Type]++
	}
	return counted
}

func TestADurableJobWaitsAtAGateUntilAPersonApproves(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "gated")
	pauseAtTheGate(t, e, claim(t, e))

	if _, err := d.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice", NextStep: "work"}); err != nil {
		t.Fatal(err)
	}
	resumed := claim(t, e)
	if resumed.JobID != job.ID || resumed.ResumeFromStep != "work" {
		t.Fatalf("resumed run = %+v", resumed)
	}
	complete(t, e, resumed.RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
	reaches(t, e, job.ID, jobs.Done)
	ends(t, d, job.ID)
	oneWorkflowDidTheWork(t, d, job.ID)
}

func TestADurableJobIsCancelledWhenAPersonDeniesItsGate(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "gated")
	pauseAtTheGate(t, e, claim(t, e))

	if _, err := d.Signal(t.Context(), job.ID, orchestrator.DenyGate{By: "alice", Reason: "Not now."}); err != nil {
		t.Fatal(err)
	}
	if got := reaches(t, e, job.ID, jobs.Cancelled); got.Gate == nil || got.Gate.Decision != jobs.Denied {
		t.Fatalf("job = %+v", got)
	}
	ends(t, d, job.ID)
	if run, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}); err != nil || run != nil {
		t.Fatalf("a denied job got a run: %+v, %v", run, err)
	}
}

func TestADurableGateTimesOutOnceAcrossARestart(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	stop := lead(t, d)
	job := startDurableJob(t, d, "gated-briefly")
	pauseAtTheGate(t, e, claim(t, e))
	deadline := *jobOf(t, e, job.ID).Gate.TimeoutAt
	waitsAtTheGate(t, d, job.ID)
	stop()

	// A restart that forgot the deadline would wait the gate's whole timeout
	// again, until 3 s after it.
	time.Sleep(time.Until(deadline.Add(-2 * time.Second)))
	lead(t, d)
	timedOut := reaches(t, e, job.ID, jobs.Cancelled)
	if timedOut.Gate == nil || timedOut.Gate.Decision != jobs.TimedOut || timedOut.Gate.DecidedAt.Before(deadline) || timedOut.Gate.DecidedAt.After(deadline.Add(2*time.Second)) {
		t.Fatalf("gate = %+v, deadline %s", timedOut.Gate, deadline)
	}
	ends(t, d, job.ID)
	if events := eventsOf(t, e, job.ID); events[eventsv1.GateTimedOut] != 1 {
		t.Fatalf("events = %v", events)
	}
	oneWorkflowDidTheWork(t, d, job.ID)
}

func TestADurableQueueTimesOutOnceAcrossARestart(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	stop := lead(t, d)
	job := startDurableJob(t, d, "queued-briefly")
	var run runstore.Run
	within(t, "the job's run to be queued", func() bool {
		found, queued, err := e.Runs.QueuedFor(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		run = found
		return queued
	})
	deadline := *run.QueueTimeoutAt
	waitsForARunner(t, d, job.ID)
	stop()

	// A restart that forgot the deadline would wait the run's whole queue
	// timeout again, until 3 s after it.
	time.Sleep(time.Until(deadline.Add(-2 * time.Second)))
	lead(t, d)
	reaches(t, e, job.ID, jobs.Failed)
	ended, err := e.Runs.Get(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Status != runs.Cancelled || ended.EndedAt.Before(deadline) || ended.EndedAt.After(deadline.Add(2*time.Second)) {
		t.Fatalf("run = %+v, deadline %s", ended, deadline)
	}
	if message := lastMessage(t, e, job.ID); message != "No runner took the run within its 5s queue timeout, because no runner was online." {
		t.Fatalf("message = %q", message)
	}
	ends(t, d, job.ID)
	if events := eventsOf(t, e, job.ID); events[eventsv1.QueueTimedOut] != 1 {
		t.Fatalf("events = %v", events)
	}
	oneWorkflowDidTheWork(t, d, job.ID)
}

func waitsForARunner(t *testing.T, d *Durable, jobID string) {
	t.Helper()
	within(t, "the job's workflow to wait for a runner", func() bool {
		workflows := workflowsOf(t, d, jobID)
		if len(workflows) != 1 {
			return false
		}
		recorded, err := dbos.GetWorkflowSteps(d.client, workflows[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(recorded) > 0 && recorded[len(recorded)-1].StepName == "DBOS.sleep"
	})
}

func TestADurableJobWaitsForItsChecksAndMerges(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	e.AutoMerges = autoMerging(true)
	withPR(e)
	pending := forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}
	fakeForge(e).SetPull("owner/repo", &forgetest.Pull{PR: pending, Checks: []forge.Check{{Name: "test", State: forge.CheckPending}}})
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "merging")
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
	completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
	handsOver(t, e, completion)
	reaches(t, e, job.ID, jobs.PRReady)
	time.Sleep(10 * e.PRInterval)
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.Shipping == "" {
		t.Fatalf("job while a check runs = %+v", got)
	}

	fakeForge(e).SetPull("owner/repo", &forgetest.Pull{PR: pending, Checks: []forge.Check{{Name: "test", State: forge.CheckPass}}})
	merged := reaches(t, e, job.ID, jobs.Done)
	if merged.PRState != jobs.PRMerged || merged.MergedAt == nil {
		t.Fatalf("job = %+v", merged)
	}
	ends(t, d, job.ID)
}

func TestCancellingADurableJobStopsItsRunAndEndsItsWorkflow(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	run := claim(t, e)
	if _, err := d.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if stop, err := e.Heartbeat(t.Context(), run.RunID); err != nil || !stop {
		t.Fatalf("heartbeat = %v, err = %v; the runner was not told to stop", stop, err)
	}
	reaches(t, e, job.ID, jobs.Cancelled)
	ends(t, d, job.ID)
}

func TestAWakeAfterADurableJobEndedChangesNothing(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	claim(t, e)
	if _, err := d.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	ends(t, d, job.ID)
	before := eventsOf(t, e, job.ID)

	d.wake(job.ID)
	ends(t, d, job.ID)
	if workflows := workflowsOf(t, d, job.ID); len(workflows) < 2 {
		t.Fatalf("the late wake started no workflow: %+v", workflows)
	}
	oneWorkflowDidTheWork(t, d, job.ID)
	if after := eventsOf(t, e, job.ID); !maps.Equal(before, after) {
		t.Fatalf("events before the wake = %v, after = %v", before, after)
	}
}

func TestADurableJobMovesWhenItsWakeIsLost(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	e.recheck = 300 * time.Millisecond
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "gated")
	pauseAtTheGate(t, e, claim(t, e))

	if _, err := e.Store.ApproveGate(t.Context(), job.ID, "alice", "", "work", ""); err != nil {
		t.Fatal(err)
	}
	if resumed := claim(t, e); resumed.JobID != job.ID || resumed.ResumeFromStep != "work" {
		t.Fatalf("resumed run = %+v", resumed)
	}
}

func TestADurableJobMovesWhenItsWakeCameAsItsWorkflowEnded(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	e.PRInterval = time.Hour
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	complete(t, e, claim(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	ends(t, d, job.ID)

	if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice"}); err != nil {
		t.Fatal(err)
	}
	d.ending <- ending{jobID: job.ID, workflowID: workflowsOf(t, d, job.ID)[0].ID}
	if again := claim(t, e); again.JobID != job.ID {
		t.Fatalf("run = %+v, want the rerun of %s", again, job.ID)
	}
}

func TestAnEndedWorkflowThatStaysPendingDoesNotHoldTheOtherJobs(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	e.PRInterval = time.Hour
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	complete(t, e, claim(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	ends(t, d, job.ID)
	stuck := startDurableJob(t, d, "default")
	claim(t, e)
	if status := workflowsOf(t, d, stuck.ID)[0].Status; status != dbos.WorkflowStatusPending {
		t.Fatalf("workflow = %s, want it pending", status)
	}

	if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice"}); err != nil {
		t.Fatal(err)
	}
	d.ending <- ending{jobID: stuck.ID, workflowID: workflowsOf(t, d, stuck.ID)[0].ID}
	d.ending <- ending{jobID: job.ID, workflowID: workflowsOf(t, d, job.ID)[0].ID}
	if again := claim(t, e); again.JobID != job.ID {
		t.Fatalf("run = %+v, want the rerun of %s", again, job.ID)
	}
}

func TestADurableLeaderAdoptsAJobMadeWhileItWasDown(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	job := newJob(t, e, jobstore.NewJob{})
	lead(t, d)
	if run := claim(t, e); run.JobID != job.ID {
		t.Fatalf("run = %+v", run)
	}
	if workflows := workflowsOf(t, d, job.ID); len(workflows) != 1 {
		t.Fatalf("the job had %d workflows, want 1", len(workflows))
	}
}

func TestANewLeaderRecoversTheWorkflowsOfTheLast(t *testing.T) {
	db := newDurableDatabase(t)
	first := db.engine(t)
	firstLeader := db.durable(t, first)
	stop := lead(t, firstLeader)
	job := startDurableJob(t, firstLeader, "gated")
	pauseAtTheGate(t, first, claim(t, first))
	waitsAtTheGate(t, firstLeader, job.ID)
	before := workflowsOf(t, firstLeader, job.ID)[0].ID
	stop()

	second := db.engine(t)
	secondLeader := db.durable(t, second)
	lead(t, secondLeader)
	if _, err := secondLeader.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice", NextStep: "work"}); err != nil {
		t.Fatal(err)
	}
	if resumed := claim(t, second); resumed.JobID != job.ID || resumed.ResumeFromStep != "work" {
		t.Fatalf("resumed run = %+v", resumed)
	}
	if after := workflowsOf(t, secondLeader, job.ID); len(after) != 1 || after[0].ID != before || after[0].ExecutorID != durableExecutor {
		t.Fatalf("workflow before = %s, after = %+v; want the same one", before, after)
	}
}

func TestADurableJobRetriesAFailedRunAfterItsBackoff(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "retrying")
	failRun(t, e, claim(t, e))
	waiting := jobOf(t, e, job.ID)
	if waiting.State != jobs.Working || waiting.Retried[jobs.RunFailed] != 1 || waiting.RetryAt == nil {
		t.Fatalf("job after the failed run = %+v, want working and waiting to retry", waiting)
	}
	retry := claim(t, e)
	if handedOut := time.Now(); handedOut.Before(*waiting.RetryAt) {
		t.Fatalf("the retry was handed out at %s, before its backoff ended at %s", handedOut, waiting.RetryAt)
	}
	failRun(t, e, retry)
	reaches(t, e, job.ID, jobs.Failed)
	ends(t, d, job.ID)
	if history, err := e.Runs.ForJob(t.Context(), job.ID); err != nil || len(history) != 2 {
		t.Fatalf("runs = %+v, err = %v; want the run and its one retry", history, err)
	}
}

func TestADurableJobStopsWhenItsRunnerIsLostOnceTooOften(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "retrying")
	for range 3 {
		loseRunner(t, e, claim(t, e))
	}
	reaches(t, e, job.ID, jobs.Failed)
	if message := lastMessage(t, e, job.ID); message != "Stopped after 3 attempts, because the runner was lost each time." {
		t.Fatalf("message = %q", message)
	}
	ends(t, d, job.ID)
}

func TestBackoffDoublesEachFailureUpToTheMost(t *testing.T) {
	for _, test := range []struct {
		wait     time.Duration
		failures int
		want     time.Duration
	}{
		{LeaseDuration, 0, LeaseDuration},
		{time.Second, 1, 2 * time.Second},
		{time.Second, 3, 8 * time.Second},
		{time.Minute, 4, maxPRBackoff},
		{time.Minute, 400, maxPRBackoff},
	} {
		if got := backoff(test.wait, test.failures); got != test.want {
			t.Errorf("backoff(%s, %d) = %s, want %s", test.wait, test.failures, got, test.want)
		}
	}
}

func TestAJobAwaitsWhatItsStateWaitsFor(t *testing.T) {
	for _, test := range []struct {
		state    jobs.State
		pr       int
		prState  jobs.PRState
		awaiting awaited
	}{
		{jobs.Working, 0, "", awaitRun},
		{jobs.Working, 7, jobs.PROpen, awaitRun},
		{jobs.Waiting, 0, "", awaitPerson},
		{jobs.PRReady, 7, jobs.PROpen, awaitPR},
		{jobs.PRReady, 7, "", awaitPR},
		{jobs.Failed, 7, jobs.PROpen, awaitPR},
		{jobs.Cancelled, 7, jobs.PROpen, awaitPR},
		{jobs.Failed, 0, "", awaitNothing},
		{jobs.Cancelled, 7, jobs.PRClosed, awaitNothing},
		{jobs.Done, 7, jobs.PRMerged, awaitNothing},
		{jobs.Done, 0, "", awaitNothing},
	} {
		job := jobstore.Job{Job: jobs.Job{State: test.state, PRNumber: test.pr, PRState: test.prState}}
		if got := awaiting(job); got != test.awaiting {
			t.Errorf("%s with pull request %d %q awaits %d, want %d", test.state, test.pr, test.prState, got, test.awaiting)
		}
	}
}
