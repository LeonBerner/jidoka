package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	// DBOS reaches Jidoka's SQLite file through this driver.
	_ "github.com/dbos-inc/dbos-transact-golang/dbos/driver/sqlite"

	"github.com/LeonBerner/jidoka/internal/config"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

// How Jidoka names itself to DBOS (ADR 0013). The application version is a
// constant, never DBOS's hash of the binary, so a new binary recovers the
// workflows an old one left. It changes only together with a fresh database.
// Every leader runs as the one executor, so a new leader recovers the
// workflows of the one before it.
const (
	durableApp      = "jidoka"
	durableVersion  = "1"
	durableExecutor = "leader"
	jobQueue        = "jobs"
	jobWorkflow     = "job"
	wakeTopic       = "wake"
	// maxSteps bounds a workflow's history, so a recovery replays little. A
	// workflow that took this many steps ends, and the supervisor starts the
	// job's next one.
	maxSteps        = 100
	shutdownTimeout = 3 * time.Second
)

// Durable is the Orchestrator that runs each job as a DBOS workflow (ADR 0013).
// A workflow holds no job state: it decides when to look at its job, and the
// jobs store and jobs.Decide decide what a look does to the job. Start, Signal
// and Cancel record the command as the engine does and then wake the job's
// workflow. Only the leader runs workflows (Run); every process wakes them.
type Durable struct {
	engine *Engine
	config dbos.Config
	// client wakes workflows. It is a DBOS context that is never launched.
	client dbos.Context
	// recheck is the longest a workflow waits before it looks at its job again,
	// so a job whose wake was lost still moves.
	recheck time.Duration
}

var _ orchestrator.Orchestrator = (*Durable)(nil)

// NewDurable returns the durable orchestrator of e. database is Jidoka's own
// database as server.database names it, a SQLite file or a PostgreSQL URL, and
// DBOS keeps its tables there: in the same file, or in the dbos schema. It
// creates or migrates those tables. From now on e wakes a job's workflow
// whenever it changes the job outside it. Close releases DBOS's connections.
func NewDurable(e *Engine, database string) (*Durable, error) {
	return newDurable(e, database, "")
}

// newDurable is NewDurable with DBOS's tables in a PostgreSQL schema of its
// own, so tests that share a database do not share workflows.
func newDurable(e *Engine, database, schema string) (*Durable, error) {
	address, err := systemDatabase(database)
	if err != nil {
		return nil, err
	}
	d := &Durable{engine: e, recheck: LeaseDuration, config: dbos.Config{
		AppName:            durableApp,
		ApplicationVersion: durableVersion,
		ExecutorID:         durableExecutor,
		DatabaseURL:        address,
		DatabaseSchema:     schema,
		Logger:             slog.New(slog.NewTextHandler(e.Log, &slog.HandlerOptions{Level: slog.LevelError})),
	}}
	if d.client, err = dbos.NewContext(context.Background(), d.config); err != nil {
		return nil, fmt.Errorf("open the durable orchestrator's tables: %w", err)
	}
	e.jobChanged = d.wake
	return d, nil
}

// systemDatabase is the URL DBOS reaches Jidoka's database by. DBOS opens its
// own connections: Jidoka keeps one connection to a SQLite file, and DBOS reads
// on a second one inside its transactions.
func systemDatabase(database string) (string, error) {
	if config.IsPostgresURL(database) {
		return database, nil
	}
	path, err := filepath.Abs(database)
	if err != nil {
		return "", err
	}
	return (&url.URL{Scheme: "sqlite", Path: path}).String(), nil
}

// changed tells the durable orchestrator, when there is one, that the engine
// changed a job outside the job's workflow.
func (e *Engine) changed(jobID string) {
	if e.jobChanged != nil {
		e.jobChanged(jobID)
	}
}

// Close releases the connections DBOS opened for waking workflows.
func (d *Durable) Close() error {
	return dbos.Shutdown(d.client, shutdownTimeout)
}

// Start records the job, as the engine does, and starts its workflow.
func (d *Durable) Start(ctx context.Context, job jobstore.NewJob) (jobstore.Job, bool, error) {
	started, created, err := d.engine.Start(ctx, job)
	if err == nil && created {
		d.wake(started.ID)
	}
	return started, created, err
}

// Signal records what a person or a tracker decided, as the engine does, and
// wakes the job's workflow.
func (d *Durable) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	job, err := d.engine.Signal(ctx, jobID, signal)
	if err == nil {
		d.wake(jobID)
	}
	return job, err
}

// Cancel records that the job ended, as the engine does, and wakes its
// workflow, which ends unless the job's pull request is still open.
func (d *Durable) Cancel(ctx context.Context, jobID, by string) (jobstore.Job, error) {
	job, err := d.engine.Cancel(ctx, jobID, by)
	if err == nil {
		d.wake(jobID)
	}
	return job, err
}

// wake makes sure the job has a workflow and has it look at the job now. It
// follows a store command that has already committed, so a failure is logged
// rather than returned: the supervisor or the workflow's recheck catches up.
func (d *Durable) wake(jobID string) {
	if err := d.ensure(d.client, jobID, true); err != nil {
		fmt.Fprintf(d.engine.Log, "jidoka: job %s: wake its workflow: %v\n", jobID, err)
	}
}

// ensure enqueues a workflow for the job unless it has one: the job's ID is the
// workflow's deduplication ID, so a job has one workflow at a time. With wake,
// a workflow the job already had is sent a wake. A new one looks at the job
// first thing, so it needs none.
func (d *Durable) ensure(client dbos.Client, jobID string, wake bool) error {
	id := jobID + "-" + rand.Text()
	handle, err := dbos.Enqueue[string](client, jobQueue, jobWorkflow, jobID,
		dbos.WithEnqueueWorkflowID(id),
		dbos.WithEnqueueDeduplicationID(jobID),
		dbos.WithEnqueueDeduplicationPolicy(dbos.DeduplicationPolicyReturnExisting),
		dbos.WithEnqueueApplicationVersion(durableVersion))
	if err != nil || !wake || handle.GetWorkflowID() == id {
		return err
	}
	return dbos.Send(client, handle.GetWorkflowID(), "", wakeTopic)
}

// Run moves jobs until ctx ends. Only the leader runs it (ADR 0013). It
// launches DBOS, which recovers the workflows the last leader left, runs the
// supervisor, expires leases and delivers the outbox. It stops DBOS before it
// returns, so the next leader can recover the workflows.
func (d *Durable) Run(ctx context.Context) {
	runtime := d.launch(ctx)
	if runtime == nil {
		return
	}
	defer func() {
		if err := dbos.Shutdown(runtime, shutdownTimeout); err != nil {
			fmt.Fprintf(d.engine.Log, "jidoka: stop the durable orchestrator: %v\n", err)
		}
	}()
	supervised := make(chan struct{})
	go func() { d.supervise(ctx, runtime); close(supervised) }()
	defer func() { <-supervised }()
	d.engine.serve(ctx, d.engine.expireLeases)
}

// launch launches DBOS as the leader's executor, trying again until it can or
// ctx ends. It returns nil when ctx ended first.
func (d *Durable) launch(ctx context.Context) dbos.Context {
	wait := time.Second
	for {
		runtime, err := d.start(ctx)
		if err == nil {
			return runtime
		}
		fmt.Fprintf(d.engine.Log, "jidoka: start the durable orchestrator: %v; trying again in %s\n", err, wait)
		if !d.engine.wait(ctx, wait) {
			return nil
		}
		wait = min(wait*2, time.Minute)
	}
}

func (d *Durable) start(ctx context.Context) (dbos.Context, error) {
	runtime, err := dbos.NewContext(context.WithoutCancel(ctx), d.config)
	if err != nil {
		return nil, err
	}
	dbos.RegisterWorkflow(runtime, d.jobWorkflow, dbos.WithWorkflowName(jobWorkflow))
	if _, err := dbos.RegisterQueue(runtime, jobQueue); err != nil {
		return nil, errors.Join(err, dbos.Shutdown(runtime, shutdownTimeout))
	}
	// A failed Launch stops the context itself.
	if err := dbos.Launch(runtime); err != nil {
		return nil, err
	}
	return runtime, nil
}

// supervise gives every live job a workflow, at launch and then as often as
// pull requests are checked. It waits on nothing itself. A live job can be left
// without a workflow by a crash between a store command and its wake, by a wake
// that reached a workflow as it ended, or by a workflow ending after maxSteps.
func (d *Durable) supervise(ctx context.Context, runtime dbos.Context) {
	for {
		if err := d.adopt(ctx, runtime); err != nil && ctx.Err() == nil {
			fmt.Fprintf(d.engine.Log, "jidoka: supervise workflows: %v\n", err)
		}
		if !d.engine.wait(ctx, d.engine.prInterval()) {
			return
		}
	}
}

// adopt enqueues a workflow for each live job that has none. It sends no wake:
// a new workflow looks at its job first thing.
func (d *Durable) adopt(ctx context.Context, runtime dbos.Context) error {
	live, err := d.engine.Store.LiveJobs(ctx)
	if err != nil || len(live) == 0 {
		return err
	}
	running, err := dbos.ListWorkflows(runtime,
		dbos.WithFilterQueueName(jobQueue),
		dbos.WithFilterStatus(dbos.WorkflowStatusEnqueued, dbos.WorkflowStatusPending),
		dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
	if err != nil {
		return err
	}
	held := make(map[string]bool, len(running))
	for _, workflow := range running {
		held[workflow.DeduplicationID] = true
	}
	var failures []error
	for _, jobID := range live {
		if !held[jobID] {
			failures = append(failures, d.ensure(runtime, jobID, false))
		}
	}
	return errors.Join(failures...)
}

// jobWorkflow is the workflow of one job. Each step looks at the job, does what
// the job waits for calls for, and says how long to wait; the workflow then
// waits for a wake or for that time to pass. It ends when the job needs it no
// more, or after maxSteps. Workflow code is deterministic: what it does between
// steps depends only on what the steps returned, so a recovery replays it.
func (d *Durable) jobWorkflow(ctx dbos.Context, jobID string) (string, error) {
	failures := 0
	for range maxSteps {
		next, err := dbos.RunAsStep(ctx, func(ctx context.Context) (next, error) {
			return d.advanceJob(ctx, jobID), nil
		}, dbos.WithStepName("advance"))
		if err != nil {
			return "", err
		}
		if next.Ended {
			return "the job ended", nil
		}
		if next.Failed {
			failures++
		} else {
			failures = 0
		}
		wait := backoff(next.Wait, failures)
		if wait <= 0 {
			continue
		}
		if _, err := dbos.Recv[string](ctx, wakeTopic, wait); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
	}
	return "the history is full", nil
}

// backoff doubles wait for each failed step in a row, up to maxPRBackoff.
func backoff(wait time.Duration, failures int) time.Duration {
	for range failures {
		wait = min(wait*2, maxPRBackoff)
	}
	return wait
}
