package engine_test

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/orchestrator"
	"github.com/LeonBerner/tsune/internal/runs"
)

type watchedStore struct {
	engine.Store
	queues     func(jobID string) error
	afterWrite func()
}

func (s *watchedStore) QueueRun(ctx context.Context, jobID, harness string, snapshot record.Snapshot, timeout time.Duration) (record.Run, error) {
	if s.queues != nil {
		if err := s.queues(jobID); err != nil {
			return record.Run{}, err
		}
	}
	return s.Store.QueueRun(ctx, jobID, harness, snapshot, timeout)
}

func (s *watchedStore) CreateJob(ctx context.Context, request record.NewJob) (record.Job, bool, error) {
	job, created, err := s.Store.CreateJob(ctx, request)
	s.wrote()
	return job, created, err
}

func (s *watchedStore) ApproveGate(ctx context.Context, jobID string, event jobs.GateApproved) (record.Job, error) {
	job, err := s.Store.ApproveGate(ctx, jobID, event)
	s.wrote()
	return job, err
}

func (s *watchedStore) wrote() {
	if s.afterWrite != nil {
		s.afterWrite()
	}
}

type engineLog struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *engineLog) Write(line []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(line)
}

func (l *engineLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func (d durableDatabase) loggedEngine(t *testing.T) (*engine.Engine, *engineLog) {
	t.Helper()
	e, log := d.engine(t), &engineLog{}
	e.Log = log
	return e, log
}

func watch(e *engine.Engine) *watchedStore {
	watched := &watchedStore{Store: e.Store}
	e.Store = watched
	return watched
}

func queuedRunOf(t *testing.T, e *engine.Engine, jobID string) (record.Run, bool) {
	t.Helper()
	run, queued, err := e.Store.QueuedRunOf(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	return run, queued
}

func hasRuns(t *testing.T, e *engine.Engine, jobID string, want ...runs.State) {
	t.Helper()
	history, err := storeOf(e).RunsOf(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]runs.State, len(history))
	for i, run := range history {
		got[i] = run.Status
	}
	if !slices.Equal(got, want) {
		t.Fatalf("runs of job %s = %v, want %v", jobID, got, want)
	}
}

func isQuiet(t *testing.T, log *engineLog) {
	t.Helper()
	for line := range strings.Lines(log.String()) {
		if !strings.Contains(line, "nothing kept a snapshot of its factory") {
			t.Fatalf("the engine logged a failure: %s", line)
		}
	}
}

func gatedJob(t *testing.T, e *engine.Engine) record.Job {
	t.Helper()
	job := newJob(t, e, record.NewJob{Agent: "gated"})
	pauseAtTheGate(t, e, assignRun(t, e))
	return job
}

func failedJob(t *testing.T, e *engine.Engine) record.Job {
	t.Helper()
	job := newJob(t, e, record.NewJob{})
	failRun(t, e, assignRun(t, e))
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("state = %s, want failed", got)
	}
	return job
}

func jobInReview(t *testing.T, e *engine.Engine) record.Job {
	t.Helper()
	withPR(e)
	job := newJob(t, e, record.NewJob{})
	prReady(t, e, job)
	return job
}

func TestAStartQueuesTheFirstRunBeforeItReturns(t *testing.T) {
	db := newDurableDatabase(t)
	e, log := db.loggedEngine(t)
	job := startDurableJob(t, db.durable(t, e), "default")
	if _, queued := queuedRunOf(t, e, job.ID); !queued {
		t.Fatal("the job has no queued run, so it waits for a workflow")
	}
	hasRuns(t, e, job.ID, runs.Queued)
	isQuiet(t, log)
}

func TestADecisionOfAPersonQueuesTheNextRunBeforeItReturns(t *testing.T) {
	for _, test := range []struct {
		name     string
		job      func(*testing.T, *engine.Engine) record.Job
		signal   orchestrator.Signal
		fromStep string
	}{
		{"an approval", gatedJob, orchestrator.ApproveGate{By: "alice"}, "work"},
		{"a job sent back from its gate", gatedJob, orchestrator.SendBackGate{By: "alice", Message: "Shorter."}, "checkout"},
		{"a rerun", failedJob, orchestrator.Rerun{By: "alice"}, ""},
		{"a reply to a job in review", jobInReview, orchestrator.Reply{By: "alice", Comments: []jobs.Comment{{Body: "Add a test."}}}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			e, log := db.loggedEngine(t)
			gated := factoryOf(e).Pipelines["gated"]
			gated.SendBackTo = map[string]string{"approve": "checkout"}
			factoryOf(e).Pipelines["gated"] = gated
			d := db.durable(t, e)
			job := test.job(t, e)

			if _, err := d.Signal(t.Context(), job.ID, test.signal); err != nil {
				t.Fatal(err)
			}
			run, queued := queuedRunOf(t, e, job.ID)
			if !queued {
				t.Fatal("the job has no queued run, so it waits for a workflow")
			}
			if run.ResumeFromStep != test.fromStep {
				t.Fatalf("the run goes on from %q, want %q", run.ResumeFromStep, test.fromStep)
			}
			isQuiet(t, log)
		})
	}
}

func TestAServerThatDoesNotLeadQueuesTheNextRunItself(t *testing.T) {
	db := newDurableDatabase(t)
	replica, log := db.loggedEngine(t)
	answers := db.durable(t, replica)
	job := startDurableJob(t, answers, "gated")
	if _, queued := queuedRunOf(t, replica, job.ID); !queued {
		t.Fatal("the server that does not lead left the first run to the leader")
	}

	leader, leaderLog := db.loggedEngine(t)
	lead(t, db.durable(t, leader))
	pauseAtTheGate(t, leader, claim(t, leader))
	if _, err := answers.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice"}); err != nil {
		t.Fatal(err)
	}
	resumed := claim(t, replica)
	if resumed.JobID != job.ID || resumed.ResumeFromStep != "work" {
		t.Fatalf("resumed run = %+v", resumed)
	}
	complete(t, leader, resumed.RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
	reaches(t, leader, job.ID, jobs.Done)
	hasRuns(t, leader, job.ID, runs.Waiting, runs.Succeeded)
	isQuiet(t, log)
	isQuiet(t, leaderLog)
}

func TestALookThatComesLateQueuesNothing(t *testing.T) {
	queue := func(t *testing.T, e *engine.Engine, job record.Job) { advance(t, e, job.ID) }
	for _, test := range []struct {
		name      string
		meanwhile func(*testing.T, *engine.Engine, record.Job)
		want      runs.State
	}{
		{"the run is queued", queue, runs.Queued},
		{"a runner has the run", func(t *testing.T, e *engine.Engine, job record.Job) {
			queue(t, e, job)
			claim(t, e)
		}, runs.Running},
		{"the run failed and the job waits to retry", func(t *testing.T, e *engine.Engine, job record.Job) {
			queue(t, e, job)
			failRun(t, e, claim(t, e))
			if waiting := jobOf(t, e, job.ID); waiting.State != jobs.Working || waiting.RetryAt == nil {
				t.Errorf("job = %+v, want it to wait to retry", waiting.Job)
			}
		}, runs.Failed},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			other := db.engine(t)
			factoryOf(other).Pipelines["default"] = retryingPipeline("default", factory.Retry{RunFailed: every(1, time.Hour)})
			job := newJob(t, other, record.NewJob{})
			late := db.engine(t)
			looked := 0
			watch(late).queues = func(string) error {
				if looked++; looked == 1 {
					test.meanwhile(t, other, job)
				}
				return nil
			}

			next, err := late.Advance(t.Context(), job.ID)
			if err != nil {
				t.Fatalf("the late look failed: %v", err)
			}
			if looked == 0 {
				t.Fatal("the other look did not come between")
			}
			if next.Failed || next.Ended || next.Wait <= 0 {
				t.Fatalf("next = %+v, want the workflow to wait for the job", next)
			}
			if got := state(t, other, job.ID); got != jobs.Working {
				t.Fatalf("state = %s, want working", got)
			}
			hasRuns(t, other, job.ID, test.want)
		})
	}
}

func TestACallThatLosesTheRaceToTheWorkflowSucceeds(t *testing.T) {
	for _, test := range []struct {
		name string
		call func(*testing.T, *engine.Durable, *engine.Engine, func()) record.Job
		want []runs.State
	}{
		{"start", func(t *testing.T, d *engine.Durable, _ *engine.Engine, race func()) record.Job {
			race()
			return startDurableJob(t, d, "default")
		}, []runs.State{runs.Queued}},
		{"approve", func(t *testing.T, d *engine.Durable, workflow *engine.Engine, race func()) record.Job {
			job := gatedJob(t, workflow)
			race()
			approved, err := d.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice"})
			if err != nil {
				t.Fatalf("the approval failed: %v", err)
			}
			return approved
		}, []runs.State{runs.Waiting, runs.Queued}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			workflow := db.engine(t)
			request, log := db.loggedEngine(t)
			watched := watch(request)
			raced := false
			job := test.call(t, db.durable(t, request), workflow, func() {
				watched.queues = func(jobID string) error {
					raced = true
					advance(t, workflow, jobID)
					return nil
				}
			})

			if !raced {
				t.Fatal("the call did not look at the job")
			}
			if job.State != jobs.Working {
				t.Fatalf("the call returned a job in state %s, want working", job.State)
			}
			if got := state(t, workflow, job.ID); got != jobs.Working {
				t.Fatalf("state = %s, want working", got)
			}
			hasRuns(t, workflow, job.ID, test.want...)
			isQuiet(t, log)
		})
	}
}

func TestLooksAtTheSameMomentQueueOneRun(t *testing.T) {
	db := newDurableDatabase(t)
	engines := []*engine.Engine{db.engine(t), db.engine(t), db.engine(t), db.engine(t)}
	for range 50 {
		job := newJob(t, engines[0], record.NewJob{SourceKey: "api:" + rand.Text()})
		ready := make(chan struct{})
		var looks sync.WaitGroup
		for _, e := range engines {
			looks.Go(func() {
				<-ready
				if _, err := e.Advance(t.Context(), job.ID); err != nil {
					t.Errorf("a look at job %s: %v", job.ID, err)
				}
			})
		}
		close(ready)
		looks.Wait()
		hasRuns(t, engines[0], job.ID, runs.Queued)
	}
}

func TestStartsUnderALeaderQueueOneRunEach(t *testing.T) {
	db := newDurableDatabase(t)
	leader, leaderLog := db.loggedEngine(t)
	d := db.durable(t, leader)
	lead(t, d)
	replica, log := db.loggedEngine(t)
	answers := db.durable(t, replica)

	var starts sync.WaitGroup
	started := make(chan string, 40)
	for i := range cap(started) {
		server := []*engine.Durable{d, answers}[i%2]
		starts.Go(func() {
			job, created, err := server.Start(t.Context(), record.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: "api:" + rand.Text()})
			if err != nil || !created {
				t.Errorf("created = %v, err = %v", created, err)
				return
			}
			if _, queued, err := replica.Store.QueuedRunOf(t.Context(), job.ID); err != nil || !queued {
				t.Errorf("job %s: queued = %v, err = %v; want its run queued once Start returns", job.ID, queued, err)
			}
			started <- job.ID
		})
	}
	starts.Wait()
	close(started)
	for jobID := range started {
		waitsForARunner(t, d, jobID)
		hasRuns(t, leader, jobID, runs.Queued)
	}
	isQuiet(t, log)
	isQuiet(t, leaderLog)
}

func TestAFailedLookLeavesTheDecisionAsItIs(t *testing.T) {
	gone := errors.New("the database is gone")
	for _, test := range []struct {
		name string
		call func(*testing.T, *engine.Durable, *engine.Engine) (record.Job, error)
		from string
	}{
		{"start", func(t *testing.T, d *engine.Durable, _ *engine.Engine) (record.Job, error) {
			return startDurableJob(t, d, "gated"), nil
		}, ""},
		{"approve", func(t *testing.T, d *engine.Durable, plain *engine.Engine) (record.Job, error) {
			return d.Signal(t.Context(), gatedJob(t, plain).ID, orchestrator.ApproveGate{By: "alice"})
		}, "work"},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			plain := db.engine(t)
			request, log := db.loggedEngine(t)
			looked := 0
			watched := watch(request)
			watched.queues = func(string) error { looked++; return gone }
			d := db.durable(t, request)

			job, err := test.call(t, d, plain)
			if err != nil {
				t.Fatalf("the call failed with its look: %v", err)
			}
			if looked != 1 {
				t.Fatalf("the call tried to queue the run %d times, want once", looked)
			}
			if job.State != jobs.Working || state(t, plain, job.ID) != jobs.Working {
				t.Fatalf("the call returned a job in state %s, and it is %s now; want working", job.State, state(t, plain, job.ID))
			}
			if text := log.String(); !strings.Contains(text, job.ID) || !strings.Contains(text, gone.Error()) {
				t.Fatalf("the log does not say what failed for job %s: %q", job.ID, text)
			}

			watched.queues = nil
			lead(t, d)
			if run := claim(t, plain); run.JobID != job.ID || run.ResumeFromStep != test.from {
				t.Fatalf("run = %+v", run)
			}
		})
	}
}

func TestTheWorkflowQueuesTheRunThatTheCallCouldNot(t *testing.T) {
	for _, test := range []struct {
		name string
		logs bool
		stop func(watched *watchedStore, leave context.CancelFunc) (goOn func())
	}{
		{"its look failed", true, func(watched *watchedStore, _ context.CancelFunc) func() {
			var works atomic.Bool
			watched.queues = func(string) error {
				if works.Load() {
					return nil
				}
				return errors.New("the database is gone")
			}
			return func() { works.Store(true) }
		}},
		{"the client went away after the decision", false, func(watched *watchedStore, leave context.CancelFunc) func() {
			watched.afterWrite = leave
			return func() {}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			leader := db.engine(t)
			// The supervisor adopts no job within the hour, so only a wake can move one.
			leader.PRInterval = time.Hour
			adopted := newJob(t, leader, record.NewJob{})
			lead(t, db.durable(t, leader))
			if run := claim(t, leader); run.JobID != adopted.ID {
				t.Fatalf("run = %+v, want that of the job made before the leader", run)
			}

			request, log := db.loggedEngine(t)
			watched := watch(request)
			d := db.durable(t, request)
			var job record.Job
			call := func(decide func(context.Context) error) {
				t.Helper()
				ctx, leave := context.WithCancel(t.Context())
				defer leave()
				goOn := test.stop(watched, leave)
				if err := decide(ctx); err != nil {
					t.Fatalf("the decision failed: %v", err)
				}
				goOn()
			}

			call(func(ctx context.Context) error {
				started, created, err := d.Start(ctx, record.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: "gated", CreatedBy: "alice", SourceKey: "api:" + rand.Text()})
				if err == nil && !created {
					t.Error("the job was there already")
				}
				job = started
				return err
			})
			first := claim(t, leader)
			if first.JobID != job.ID {
				t.Fatalf("run = %+v, want one of job %s", first, job.ID)
			}
			pauseAtTheGate(t, leader, first)

			call(func(ctx context.Context) error {
				_, err := d.Signal(ctx, job.ID, orchestrator.ApproveGate{By: "alice"})
				return err
			})
			if resumed := claim(t, leader); resumed.JobID != job.ID || resumed.ResumeFromStep != "work" {
				t.Fatalf("resumed run = %+v", resumed)
			}
			hasRuns(t, leader, job.ID, runs.Waiting, runs.Running)
			if logged := strings.Contains(log.String(), "left its next run to its workflow"); logged != test.logs {
				t.Fatalf("logged a look that did not queue = %v, want %v: %q", logged, test.logs, log.String())
			}
		})
	}
}

func TestAServerThatLacksThePipelineLeavesTheJobToTheLeader(t *testing.T) {
	for _, test := range []struct {
		name string
		call func(*testing.T, *engine.Durable, *engine.Engine) record.Job
	}{
		{"start", func(t *testing.T, d *engine.Durable, _ *engine.Engine) record.Job {
			return startDurableJob(t, d, "default")
		}},
		{"rerun", func(t *testing.T, d *engine.Durable, leader *engine.Engine) record.Job {
			job, err := d.Signal(t.Context(), failedJob(t, leader).ID, orchestrator.Rerun{By: "alice"})
			if err != nil {
				t.Fatal(err)
			}
			return job
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			leader, replica := db.engine(t), db.engine(t)
			// Each process loads the factory itself, so one that restarts later can lack a pipeline.
			delete(factoryOf(replica).Pipelines, "default")
			job := test.call(t, db.durable(t, replica), leader)
			if got := state(t, leader, job.ID); got != jobs.Working {
				t.Fatalf("state = %s, want working: the server failed a job that the leader can run", got)
			}
			lead(t, db.durable(t, leader))
			if run := claim(t, leader); run.JobID != job.ID {
				t.Fatalf("run = %+v, want one of job %s", run, job.ID)
			}
		})
	}
}

func TestACallQueuesNoRunForAJobThatAwaitsNone(t *testing.T) {
	reply := orchestrator.Reply{By: "alice", Comments: []jobs.Comment{{Body: "Add a test."}}}
	for _, test := range []struct {
		name   string
		job    func(*testing.T, *engine.Engine) record.Job
		signal orchestrator.Signal
		state  jobs.State
		runs   []runs.State
	}{
		{"a job at its gate", gatedJob, reply, jobs.Waiting, []runs.State{runs.Waiting}},
		{"a job whose gate a person denied", gatedJob, orchestrator.DenyGate{By: "alice"}, jobs.Cancelled, []runs.State{runs.Waiting}},
		{"a job with a run in progress", func(t *testing.T, e *engine.Engine) record.Job {
			job := newJob(t, e, record.NewJob{})
			assignRun(t, e)
			return job
		}, reply, jobs.Working, []runs.State{runs.Running}},
		{"a job that waits to retry", func(t *testing.T, e *engine.Engine) record.Job {
			job := newJob(t, e, record.NewJob{})
			complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{
				State: string(runs.Failed), Error: "exit status 75", FailedStep: "work",
				UsageLimit: &runnerv1.UsageLimit{Harness: "claude", Kind: "five_hour", ResetsAt: e.Store.Now().Add(time.Hour), Source: runnerv1.LimitFromEvent},
			})
			if waiting := jobOf(t, e, job.ID); waiting.State != jobs.Working || waiting.RetryAt == nil {
				t.Fatalf("job = %+v, want it to wait to retry", waiting.Job)
			}
			return job
		}, reply, jobs.Working, []runs.State{runs.Failed}},
		{"a job in review", jobInReview, orchestrator.MergeSent{By: "alice", Number: 42, Head: "sha1"}, jobs.PRReady, []runs.State{runs.Succeeded}},
		{"a job whose pull request a person merged", jobInReview, orchestrator.Merged{By: "alice", Number: 42, Head: "sha1"}, jobs.PRReady, []runs.State{runs.Succeeded}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newDurableDatabase(t)
			e, log := db.loggedEngine(t)
			d := db.durable(t, e)
			job := test.job(t, e)
			fakeForge(e).PRByNumberFunc = func(context.Context, forge.RepoRef, int) (*forge.PR, error) {
				t.Error("the call looked at the pull request, which is for the workflow to do")
				return nil, nil
			}
			if _, err := d.Signal(t.Context(), job.ID, test.signal); err != nil {
				t.Fatal(err)
			}
			if got := state(t, e, job.ID); got != test.state {
				t.Fatalf("state = %s, want %s", got, test.state)
			}
			hasRuns(t, e, job.ID, test.runs...)
			isQuiet(t, log)
		})
	}
}

func TestAStartWithAKnownKeyQueuesNoSecondRun(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	job := newJob(t, e, record.NewJob{SourceKey: "api:once"})
	assignRun(t, e)
	again, created, err := d.Start(t.Context(), record.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: "api:once"})
	if err != nil || created || again.ID != job.ID {
		t.Fatalf("job = %s, created = %v, err = %v; want job %s", again.ID, created, err, job.ID)
	}
	hasRuns(t, e, job.ID, runs.Running)
}
