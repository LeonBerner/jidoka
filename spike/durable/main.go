// Command durable is a throwaway spike for issue #88. It runs one path on DBOS and
// on River, each on SQLite and PostgreSQL: a gate wait with a timeout that a
// control-plane restart (SIGKILL) interrupts, and that an approval or the timeout
// then ends.
//
//	durable <dbos|river> <sqlite|postgres> start   <dir>  starts the gate and blocks
//	durable <dbos|river> <sqlite|postgres> resume  <dir>  recovers and waits for the outcome
//	durable <dbos|river> <sqlite|postgres> approve <dir>  recovers, approves, waits
//
// <dir> holds the SQLite file, the gate's deadline and the outcome, so run.sh can
// measure what happened.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	_ "github.com/dbos-inc/dbos-transact-golang/dbos/driver/sqlite"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/riverdriver/riversqlite"
	"github.com/riverqueue/river/rivermigrate"
	_ "modernc.org/sqlite"
)

const (
	jobID       = "job-1"
	gateTimeout = 6 * time.Second
)

var build = "a" // set with -ldflags "-X main.build=b" to make a different binary

var (
	dir     string
	t0      = time.Now()
	pgURL   = envOr("SPIKE_PG", "postgres://postgres:spike@localhost:55432/postgres?sslmode=disable")
	quietLg = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
)

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: durable <dbos|river> <sqlite|postgres> <start|resume|approve> <dir>")
		os.Exit(2)
	}
	engine, db, phase := os.Args[1], os.Args[2], os.Args[3]
	dir = os.Args[4]
	ctx := context.Background()
	var err error
	switch engine {
	case "dbos":
		err = runDBOS(ctx, db, phase)
	case "river":
		err = runRiver(ctx, db, phase)
	default:
		err = fmt.Errorf("unknown engine %q", engine)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// ---------- DBOS: the gate is a workflow that waits in Recv with a timeout ----------

type gateInput struct{ JobID string }

func gateWorkflow(ctx dbos.Context, in gateInput) (string, error) {
	// The deadline is checkpointed as a step, so a recovered workflow waits only
	// for what is left of it.
	decision, err := dbos.Recv[string](ctx, "gate", gateTimeout)
	outcome := decision
	if errors.Is(err, context.DeadlineExceeded) {
		outcome = "timed_out"
	} else if err != nil {
		return "", err
	}
	return dbos.RunAsStep(ctx, func(context.Context) (string, error) {
		return outcome, recordOutcome(outcome)
	}, dbos.WithStepName("record"))
}

func runDBOS(ctx context.Context, db, phase string) error {
	// SPIKE_VERSION=binary leaves the version to DBOS, which hashes the binary.
	version := "spike"
	if os.Getenv("SPIKE_VERSION") == "binary" {
		version = ""
	}
	cfg := dbos.Config{AppName: "jidoka-spike", ApplicationVersion: version, Logger: quietLg}
	if db == "sqlite" {
		cfg.DatabaseURL = "sqlite:" + filepath.Join(dir, "dbos.db")
	} else {
		cfg.DatabaseURL = pgURL
	}
	dctx, err := dbos.NewContext(ctx, cfg)
	if err != nil {
		return err
	}
	dbos.RegisterWorkflow(dctx, gateWorkflow)
	if err := dbos.Launch(dctx); err != nil { // Launch recovers pending workflows.
		return err
	}
	mark("ready")
	defer dbos.Shutdown(dctx, 5*time.Second)
	switch phase {
	case "start":
		if _, err := dbos.RunWorkflow(dctx, gateWorkflow, gateInput{JobID: jobID}, dbos.WithWorkflowID(jobID)); err != nil {
			return err
		}
		writeDeadline(time.Now().Add(gateTimeout))
		mark("waiting")
		select {} // run.sh kills the process here.
	case "approve":
		time.Sleep(time.Second)
		mark("approve")
		if err := dbos.Send(dctx, jobID, "approved", "gate"); err != nil {
			return err
		}
	}
	return waitForOutcome()
}

// ---------- River: the gate is a row, and the timeout is a scheduled job ----------

type gateTimeoutArgs struct{ JobID string }

func (gateTimeoutArgs) Kind() string { return "gate_timeout" }

type gateTimeoutWorker struct {
	river.WorkerDefaults[gateTimeoutArgs]
	decide func(ctx context.Context, outcome string) (bool, error)
}

func (w *gateTimeoutWorker) Work(ctx context.Context, job *river.Job[gateTimeoutArgs]) error {
	_, err := w.decide(ctx, "timed_out")
	return err
}

// runRiver models what Jidoka does today with River as the timer: the gate's state
// is a row, an approval and the timeout race to decide it with a conditional update,
// and River only runs the timeout at its time.
func runRiver(ctx context.Context, db, phase string) error {
	var (
		exec   func(ctx context.Context, q string, args ...any) (int64, error)
		start  func(ctx context.Context, w *river.Workers) (stop func(), insert func(context.Context, river.JobArgs, *river.InsertOpts) error, err error)
		schema = `CREATE TABLE IF NOT EXISTS gates (job_id TEXT PRIMARY KEY, outcome TEXT NOT NULL DEFAULT '')`
	)
	cfg := func(w *river.Workers) *river.Config {
		return &river.Config{
			Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}},
			Workers:           w,
			Logger:            quietLg,
			FetchPollInterval: 200 * time.Millisecond,
		}
	}
	if db == "sqlite" {
		sdb, err := sql.Open("sqlite", filepath.Join(dir, "river.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(wal)")
		if err != nil {
			return err
		}
		sdb.SetMaxOpenConns(1)
		defer sdb.Close()
		exec = func(ctx context.Context, q string, args ...any) (int64, error) {
			r, err := sdb.ExecContext(ctx, strings.ReplaceAll(q, "$1", "?1"), args...)
			if err != nil {
				return 0, err
			}
			return r.RowsAffected()
		}
		driver := riversqlite.New(sdb)
		start = func(ctx context.Context, w *river.Workers) (func(), func(context.Context, river.JobArgs, *river.InsertOpts) error, error) {
			if err := migrate(ctx, driver); err != nil {
				return nil, nil, err
			}
			c, err := river.NewClient(driver, cfg(w))
			if err != nil {
				return nil, nil, err
			}
			return startClient(ctx, c)
		}
	} else {
		pool, err := pgxpool.New(ctx, pgURL)
		if err != nil {
			return err
		}
		defer pool.Close()
		exec = func(ctx context.Context, q string, args ...any) (int64, error) {
			t, err := pool.Exec(ctx, q, args...)
			return t.RowsAffected(), err
		}
		driver := riverpgxv5.New(pool)
		start = func(ctx context.Context, w *river.Workers) (func(), func(context.Context, river.JobArgs, *river.InsertOpts) error, error) {
			if err := migrate(ctx, driver); err != nil {
				return nil, nil, err
			}
			c, err := river.NewClient(driver, cfg(w))
			if err != nil {
				return nil, nil, err
			}
			return startClient(ctx, c)
		}
	}
	if _, err := exec(ctx, schema); err != nil {
		return err
	}
	decide := func(ctx context.Context, outcome string) (bool, error) {
		n, err := exec(ctx, `UPDATE gates SET outcome = '`+outcome+`' WHERE job_id = $1 AND outcome = ''`, jobID)
		if err != nil || n == 0 {
			return false, err
		}
		return true, recordOutcome(outcome)
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &gateTimeoutWorker{decide: decide})
	stop, insert, err := start(ctx, workers)
	if err != nil {
		return err
	}
	defer stop()
	mark("ready")
	switch phase {
	case "start":
		if _, err := exec(ctx, `INSERT INTO gates (job_id) VALUES ($1)`, jobID); err != nil {
			return err
		}
		deadline := time.Now().Add(gateTimeout)
		if err := insert(ctx, gateTimeoutArgs{JobID: jobID}, &river.InsertOpts{
			ScheduledAt: deadline,
			UniqueOpts:  river.UniqueOpts{ByArgs: true},
		}); err != nil {
			return err
		}
		writeDeadline(deadline)
		mark("waiting")
		select {}
	case "approve":
		time.Sleep(time.Second)
		mark("approve")
		if _, err := decide(ctx, "approved"); err != nil {
			return err
		}
	}
	return waitForOutcome()
}

func migrate[TTx any](ctx context.Context, driver riverdriver.Driver[TTx]) error {
	m, err := rivermigrate.New(driver, &rivermigrate.Config{Logger: quietLg})
	if err != nil {
		return err
	}
	_, err = m.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}

func startClient[TTx any](ctx context.Context, c *river.Client[TTx]) (func(), func(context.Context, river.JobArgs, *river.InsertOpts) error, error) {
	if err := c.Start(ctx); err != nil {
		return nil, nil, err
	}
	stop := func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.Stop(sctx)
	}
	insert := func(ctx context.Context, a river.JobArgs, o *river.InsertOpts) error {
		_, err := c.Insert(ctx, a, o)
		return err
	}
	return stop, insert, nil
}

// ---------- measurement ----------

func mark(event string) {
	fmt.Printf("%s %d %.3fs\n", event, time.Now().UnixMilli(), time.Since(t0).Seconds())
}

func writeDeadline(d time.Time) {
	_ = os.WriteFile(filepath.Join(dir, "deadline"), []byte(strconv.FormatInt(d.UnixMilli(), 10)), 0o644)
}

func recordOutcome(outcome string) error {
	f, err := os.OpenFile(filepath.Join(dir, "outcome"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s %d\n", outcome, time.Now().UnixMilli())
	return err
}

func waitForOutcome() error {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(dir, "outcome")); err == nil && len(b) > 0 {
			mark("outcome")
			fmt.Print(string(b))
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("no outcome after 30s")
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
