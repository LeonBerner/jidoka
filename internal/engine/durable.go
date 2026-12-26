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
	// DBOS reaches Tsune's SQLite file through this driver.
	_ "github.com/dbos-inc/dbos-transact-golang/dbos/driver/sqlite"

	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/orchestrator"
)

// The application version is a constant, never DBOS's hash of the binary, so
// a new binary recovers the workflows an old one left (ADR 0013).
const (
	durableApp      = "tsune"
	durableVersion  = "1"
	durableExecutor = "leader"
	jobQueue        = "jobs"
	jobWorkflow     = "job"
	wakeTopic       = "wake"
	maxSteps        = 100
	shutdownTimeout = 3 * time.Second
	endingPoll      = 10 * time.Millisecond
	endingLimit     = time.Second
)

// A Durable workflow holds no job state (ADR 0013). It decides only when to
// look at its job.
type Durable struct {
	engine *Engine
	config dbos.Config
	client dbos.Context
	ending chan ending
}

type ending struct{ jobID, workflowID string }

var _ orchestrator.Orchestrator = (*Durable)(nil)

func NewDurable(e *Engine, database string) (*Durable, error) {
	return newDurable(e, database, "")
}

func newDurable(e *Engine, database, schema string) (*Durable, error) {
	address, err := systemDatabase(database)
	if err != nil {
		return nil, err
	}
	d := &Durable{engine: e, ending: make(chan ending, 64), config: dbos.Config{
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
	e.JobChanged = d.wake
	return d, nil
}

func systemDatabase(database string) (string, error) {
	if dsn.IsPostgres(database) {
		return database, nil
	}
	path, err := filepath.Abs(database)
	if err != nil {
		return "", err
	}
	return (&url.URL{Scheme: "sqlite", Path: path}).String(), nil
}

func (e *Engine) changed(jobID string) {
	if e.JobChanged != nil {
		e.JobChanged(jobID)
	}
}

func (d *Durable) Close() error {
	return dbos.Shutdown(d.client, shutdownTimeout)
}

func (d *Durable) Start(ctx context.Context, job record.NewJob) (record.Job, bool, error) {
	started, created, err := d.engine.Start(ctx, job)
	if err == nil && created {
		d.queueNextRun(ctx, started)
		d.wake(started.ID)
	}
	return started, created, err
}

func (d *Durable) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (record.Job, error) {
	job, err := d.engine.Signal(ctx, jobID, signal)
	if err == nil {
		d.queueNextRun(ctx, job)
		d.wake(jobID)
	}
	return job, err
}

func (d *Durable) Cancel(ctx context.Context, jobID, by string) (record.Job, error) {
	job, err := d.engine.Cancel(ctx, jobID, by)
	if err == nil {
		d.wake(jobID)
		d.engine.wakeAwaiting(ctx, jobID)
	}
	return job, err
}

// queueNextRun saves the job the wait for its workflow, which queues the run
// when this look cannot.
func (d *Durable) queueNextRun(ctx context.Context, job record.Job) {
	if job.State != jobs.Working {
		return
	}
	awaits, err := d.engine.Store.AwaitsRun(ctx, job.ID)
	if err == nil && awaits {
		err = d.engine.queueNextRun(ctx, job)
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(d.engine.Log, "tsune: job %s: left its next run to its workflow: %v\n", job.ID, err)
	}
}

// wake follows a store command that has already committed, so it logs a
// failure: the supervisor or the workflow's recheck catches up.
func (d *Durable) wake(jobID string) {
	if err := d.ensure(d.client, jobID, true); err != nil {
		fmt.Fprintf(d.engine.Log, "tsune: job %s: wake its workflow: %v\n", jobID, err)
	}
}

// ensure uses the job's ID as the workflow's deduplication ID, so a job has one
// workflow at a time.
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

// Only the leader runs Run (ADR 0013). It stops DBOS before it returns, so the
// next leader can recover the workflows.
func (d *Durable) Run(ctx context.Context) {
	runtime := d.launch(ctx)
	if runtime == nil {
		return
	}
	defer func() {
		if err := dbos.Shutdown(runtime, shutdownTimeout); err != nil {
			fmt.Fprintf(d.engine.Log, "tsune: stop the durable orchestrator: %v\n", err)
		}
	}()
	supervised := make(chan struct{})
	go func() { d.supervise(ctx, runtime); close(supervised) }()
	defer func() { <-supervised }()
	d.engine.serve(ctx)
}

func (d *Durable) launch(ctx context.Context) dbos.Context {
	wait := time.Second
	for {
		runtime, err := d.start(ctx)
		if err == nil {
			return runtime
		}
		fmt.Fprintf(d.engine.Log, "tsune: start the durable orchestrator: %v; trying again in %s\n", err, wait)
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

// supervise repairs a live job without a workflow. A crash between a store
// command and its wake leaves one. So do a workflow that ended after maxSteps
// and a wake that came as its workflow ended.
func (d *Durable) supervise(ctx context.Context, runtime dbos.Context) {
	repair := func(err error) {
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(d.engine.Log, "tsune: supervise workflows: %v\n", err)
		}
	}
	repair(d.adopt(ctx, runtime))
	ticker := time.NewTicker(d.engine.prInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ended := <-d.ending:
			repair(d.reopen(ctx, runtime, ended))
		case <-ticker.C:
			repair(d.adopt(ctx, runtime))
		}
	}
}

// reopen starts a workflow for a job that moved after its old workflow last
// looked, and waits only endingLimit because all jobs share this loop.
func (d *Durable) reopen(ctx context.Context, runtime dbos.Context, ended ending) error {
	limited, cancel := dbos.WithTimeout(runtime, endingLimit)
	defer cancel()
	handle, err := dbos.RetrieveWorkflow[string](limited, ended.workflowID)
	if err != nil {
		return err
	}
	for {
		status, err := handle.GetStatus()
		if err != nil {
			return err
		}
		if status.Status != dbos.WorkflowStatusPending {
			break
		}
		if !d.engine.wait(ctx, endingPoll) {
			return nil
		}
		if limited.Err() != nil {
			return fmt.Errorf("workflow %s is still pending %s after its end", ended.workflowID, endingLimit)
		}
	}
	job, err := d.engine.Store.Job(ctx, ended.jobID)
	if errors.Is(err, record.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, live := steps[awaiting(job)]; !live {
		return nil
	}
	return d.ensure(runtime, ended.jobID, false)
}

func (d *Durable) adopt(ctx context.Context, runtime dbos.Context) error {
	running, err := dbos.ListWorkflows(runtime,
		dbos.WithFilterQueueName(jobQueue),
		dbos.WithFilterStatus(dbos.WorkflowStatusEnqueued, dbos.WorkflowStatusPending),
		dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
	if err != nil {
		return err
	}
	// Read the jobs last, so a job that ends in between gets no second workflow.
	live, err := d.engine.Store.LiveJobs(ctx)
	if err != nil || len(live) == 0 {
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

// jobWorkflow must be deterministic: what it does between steps depends only
// on what the steps returned, so a recovery replays it.
func (d *Durable) jobWorkflow(ctx dbos.Context, jobID string) (string, error) {
	failures := 0
	for range maxSteps {
		next, err := dbos.RunAsStep(ctx, func(ctx context.Context) (Next, error) {
			next, err := d.engine.Advance(ctx, jobID)
			if err != nil {
				if ctx.Err() == nil {
					fmt.Fprintf(d.engine.Log, "tsune: job %s: %v\n", jobID, err)
				}
				next.Failed = true
			}
			return next, nil
		}, dbos.WithStepName("advance"))
		if err != nil {
			return "", err
		}
		if next.Ended {
			d.ends(ctx, jobID)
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
	d.ends(ctx, jobID)
	return "the history is full", nil
}

// ends does not wait for a busy supervisor, which looks at every job anyway.
func (d *Durable) ends(ctx dbos.Context, jobID string) {
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return
	}
	select {
	case d.ending <- ending{jobID: jobID, workflowID: workflowID}:
	default:
	}
}

func backoff(wait time.Duration, failures int) time.Duration {
	for range failures {
		wait = min(wait*2, maxPRBackoff)
	}
	return wait
}
