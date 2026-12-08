package e2e

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jidokaexamples "github.com/LeonBerner/jidoka/examples"
	"github.com/LeonBerner/jidoka/internal/agentrunner"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runner"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// latencyIdle is the longest pause before each job is created. A pause drawn
// at random from it puts each job at a random point of whatever cycle the
// runner waits on, as jobs arriving on their own would be. It spans the
// runner's default poll interval, two seconds, once.
const latencyIdle = 2 * time.Second

// executed is when the runner handed a run to its executor.
type executed struct {
	run runnerv1.RunRequest
	at  time.Time
}

// recordingExecutor records when each run reaches it and ends the run at once
// with no change, so no step runs and only the assignment is timed.
type recordingExecutor chan executed

func (e recordingExecutor) Execute(_ context.Context, request runnerv1.RunRequest) runner.RunResult {
	e <- executed{run: request, at: time.Now()}
	return runner.RunResult{State: runner.StateSucceeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Nothing to do."}}
}

// BenchmarkAssignLatency measures how long a queued run waits before a runner
// starts it: from the run's queued_at, as the control plane stamps it, to the
// moment the runner calls Executor.Execute. It also measures from the return
// of the CreateJob call, which includes the orchestrator queueing the run.
// Jobs go one at a time, each after the last has ended, so the number is
// latency, not throughput. The control plane and the runner run with their
// production defaults; only the executor is fake.
func BenchmarkAssignLatency(b *testing.B) {
	executor := make(recordingExecutor, 16)
	address, token, pool := startLatencySystem(b, executor)
	client := jidokav1connect.NewJobServiceClient(http.DefaultClient, "http://"+address+"/api")

	var claim, create, queue []time.Duration
	b.ResetTimer()
	for i := range b.N {
		b.StopTimer()
		time.Sleep(rand.N(latencyIdle))
		b.StartTimer()

		response, err := client.CreateJob(b.Context(), withToken(connect.NewRequest(&jidokav1.CreateJobRequest{
			Key: fmt.Sprintf("latency:%d", i), Repository: "owner/repo", Pipeline: "default",
			Work: &jidokav1.CreateJobRequest_Prompt{Prompt: "Add a thing"},
		}), token))
		if err != nil || !response.Msg.Created {
			b.Fatalf("CreateJob = %v, err = %v", response, err)
		}
		created := time.Now()
		job := response.Msg.Job.Id

		var got executed
		select {
		case got = <-executor:
		case <-time.After(time.Minute):
			b.Fatalf("job %s was not executed within a minute", job)
		}
		if got.run.JobID != job {
			b.Fatalf("executed run %s of job %s, want job %s", got.run.RunID, got.run.JobID, job)
		}
		queued := runQueuedAt(b, pool, got.run.RunID)
		claim = append(claim, got.at.Sub(queued))
		create = append(create, got.at.Sub(created))
		queue = append(queue, queued.Sub(created))
		waitForJobDone(b, client, token, job)
	}
	b.StopTimer()

	claimSummary, createSummary := summarize(claim), summarize(create)
	b.Logf("queued_at -> Execute: %s", claimSummary)
	b.Logf("CreateJob returned -> Execute: %s", createSummary)
	b.Logf("CreateJob returned -> queued_at: %s", summarize(queue))
	b.Logf("queued_at -> Execute, sorted (ms): %v", milliseconds(claim))
	b.ReportMetric(claimSummary.p50.Seconds()*1000, "claim-p50-ms")
	b.ReportMetric(claimSummary.p90.Seconds()*1000, "claim-p90-ms")
	b.ReportMetric(createSummary.p50.Seconds()*1000, "create-p50-ms")
	b.ReportMetric(createSummary.p90.Seconds()*1000, "create-p90-ms")
}

// runQueuedAt reads when the control plane queued a run.
func runQueuedAt(b *testing.B, pool *sql.DB, runID string) time.Time {
	b.Helper()
	var stamp string
	if err := pool.QueryRowContext(b.Context(), "SELECT queued_at FROM runs WHERE id = ?", runID).Scan(&stamp); err != nil {
		b.Fatalf("queued_at of %s: %v", runID, err)
	}
	queued, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		b.Fatal(err)
	}
	return queued
}

// waitForJobDone waits until the job has ended done, so the next job meets an
// idle runner and orchestrator.
func waitForJobDone(b *testing.B, client jidokav1connect.JobServiceClient, token, id string) {
	b.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		response, err := client.GetJob(b.Context(), withToken(connect.NewRequest(&jidokav1.GetJobRequest{JobId: id}), token))
		if err != nil {
			b.Fatal(err)
		}
		switch state := response.Msg.Job.State; state {
		case jidokav1.JobState_JOB_STATE_DONE:
			return
		case jidokav1.JobState_JOB_STATE_FAILED, jidokav1.JobState_JOB_STATE_CANCELLED:
			b.Fatalf("job %s ended %s", id, state)
		}
		if time.Now().After(deadline) {
			b.Fatalf("job %s did not end within a minute", id)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type latencySummary struct {
	count                             int
	min, p50, p90, p95, p99, max, sum time.Duration
}

func summarize(samples []time.Duration) latencySummary {
	sorted := slices.Sorted(slices.Values(samples))
	summary := latencySummary{count: len(sorted)}
	if len(sorted) == 0 {
		return summary
	}
	at := func(q float64) time.Duration { return sorted[int(q*float64(len(sorted)-1)+0.5)] }
	summary.min, summary.p50, summary.p90, summary.p95, summary.p99, summary.max = sorted[0], at(0.5), at(0.9), at(0.95), at(0.99), sorted[len(sorted)-1]
	for _, sample := range sorted {
		summary.sum += sample
	}
	return summary
}

// milliseconds lists samples sorted, in whole milliseconds.
func milliseconds(samples []time.Duration) []int64 {
	sorted := slices.Sorted(slices.Values(samples))
	listed := make([]int64, len(sorted))
	for i, sample := range sorted {
		listed[i] = sample.Milliseconds()
	}
	return listed
}

func (s latencySummary) String() string {
	if s.count == 0 {
		return "no samples"
	}
	ms := func(d time.Duration) string { return fmt.Sprintf("%.1fms", d.Seconds()*1000) }
	return fmt.Sprintf("count=%d min=%s p50=%s p90=%s p95=%s p99=%s max=%s mean=%s", s.count, ms(s.min), ms(s.p50), ms(s.p90), ms(s.p95), ms(s.p99), ms(s.max), ms(s.sum/time.Duration(s.count)))
}

// startLatencySystem runs a real control plane on SQLite and a real runner
// daemon with default settings around executor. It returns the control
// plane's address, a token for both, and the database's pool.
func startLatencySystem(b *testing.B, executor agentrunner.Executor) (string, string, *sql.DB) {
	b.Helper()
	root := b.TempDir()
	fakegh.Install(b, "jidoka-bot")
	// A local runner offers the harnesses it finds on PATH, and the shipped
	// pipeline's agent step needs claude.
	bin := filepath.Join(root, "bin")
	latencyWrite(b, filepath.Join(bin, "claude"), "#!/bin/sh\nexit 0\n", 0o700)
	b.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	b.Setenv("GH_TOKEN", "fixture-github")

	files, err := fs.Sub(jidokaexamples.Files, "factory")
	if err != nil {
		b.Fatal(err)
	}
	err = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, name)
		if err == nil {
			latencyWrite(b, filepath.Join(root, "factory", filepath.FromSlash(name)), string(body), 0o600)
		}
		return err
	})
	if err != nil {
		b.Fatal(err)
	}
	configPath := filepath.Join(root, "config.yaml")
	latencyWrite(b, configPath, "server:\n  listen: 127.0.0.1:0\n  database: jobs.db\n  factory: factory\n\ngithub:\n  handle: jidoka-bot\n  repositories: [owner/repo]\n", 0o600)
	jidokaConfig, err := config.LoadConfig(configPath)
	if err != nil {
		b.Fatal(err)
	}
	loaded, err := factory.Load(jidokaConfig.Server.Factory)
	if err != nil {
		b.Fatal(err)
	}
	db, err := database.Open(jidokaConfig.Server.Database)
	if err != nil {
		b.Fatal(err)
	}
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	runners := fleet.New(db, runStore)
	people := identity.New(db, runners)
	server, err := controlplane.New(jidokaConfig, controlplane.Stores{Workflows: jidokaConfig.Server.Database, Jobs: store, Runs: runStore, Leases: database.NewLeases(db), Identity: people, Fleet: runners, Factory: factory.NewStore(db, store)}, loaded, "bench", io.Discard)
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan net.Addr, 1)
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- server.Serve(ctx, controlplane.RoleAll, func(address net.Addr) { listening <- address })
	}()
	address := (<-listening).String()

	token, err := people.CreateToken(b.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		b.Fatal(err)
	}
	latencyWrite(b, filepath.Join(root, "runner.token"), token+"\n", 0o600)
	runnerPath := filepath.Join(root, "runner.yaml")
	latencyWrite(b, runnerPath, fmt.Sprintf("control_plane: http://%s\ntoken_file: runner.token\ndata_directory: runner-data\n", address), 0o600)
	runnerConfig, err := config.LoadRunner(runnerPath)
	if err != nil {
		b.Fatal(err)
	}
	daemon, err := agentrunner.NewDaemon(runnerConfig, executor, io.Discard)
	if err != nil {
		b.Fatal(err)
	}
	runnerDone := make(chan error, 1)
	go func() { runnerDone <- daemon.Run(ctx) }()
	b.Cleanup(func() {
		cancel()
		if err := <-runnerDone; err != nil {
			b.Error(err)
		}
		if err := <-serverDone; err != nil {
			b.Error(err)
		}
		_ = db.Close()
	})
	return address, token, db.Pool()
}

func latencyWrite(b *testing.B, path, body string, mode os.FileMode) {
	b.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		b.Fatal(err)
	}
}
