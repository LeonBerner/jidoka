package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// The service level objectives docs/slo.md publishes. TestLoad fails when a
// run of the harness misses one.
const (
	// sloClaim is the most time 95% of runs wait from being queued until a
	// runner with a free slot starts them.
	sloClaim = 2 * time.Second
	// sloDelivery is the most time 95% of a run's events take from the runner
	// writing them to a client that watches the job reading them. The runner
	// sends its events once a second, so this is that second and the rest.
	sloDelivery = 3 * time.Second
	// sloJobsPerDay is the least rate at which the plane takes jobs from
	// created to done.
	sloJobsPerDay = 10_000
)

const (
	loadEnv        = "JIDOKA_LOAD"
	loadRunsEnv    = "JIDOKA_LOAD_RUNS"
	loadRunnersEnv = "JIDOKA_LOAD_RUNNERS"
	loadHoldEnv    = "JIDOKA_LOAD_HOLD"
	loadReportEnv  = "JIDOKA_LOAD_REPORT"
	// loadMarker is the type of the event each run writes for the watchers to
	// time.
	loadMarker = "load.marker"
	// markerDelay is how long a run waits before it writes its marker, so the
	// client that watches its job is listening by then.
	markerDelay = 3 * time.Second
	// watchEvery picks the jobs that a client watches: one in this many.
	watchEvery = 10
	// sessionsPerProcess is the most connections each control plane process
	// may open to PostgreSQL over the whole run: Jidoka's pool of 8, the
	// connection its channel listens on, the durable orchestrator's pool of 20
	// and the few the orchestrator opens once to set up its tables. A pool that
	// closes idle connections after a burst opens new ones at the next, more
	// than two thousand in a run.
	sessionsPerProcess = 32
)

type loadScenario struct {
	// Runs is how many jobs it starts at once, each with one run.
	Runs int `json:"runs"`
	// Runners is how many runners share the slots, one for each run.
	Runners int `json:"runners"`
	// Hold is how long each run lasts, long enough that every run is
	// running at the same time.
	Hold time.Duration `json:"hold_ns"`
	// Replicas is how many API processes serve behind the load balancer.
	Replicas int `json:"replicas"`
}

func scenarioFromEnv(t *testing.T) loadScenario {
	t.Helper()
	number := func(name string, fallback int) int {
		value := os.Getenv(name)
		if value == "" {
			return fallback
		}
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 {
			t.Fatalf("%s = %q, want a number above 0", name, value)
		}
		return parsed
	}
	hold := time.Minute
	if value := os.Getenv(loadHoldEnv); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed <= markerDelay {
			t.Fatalf("%s = %q, want a duration over %s", loadHoldEnv, value, markerDelay)
		}
		hold = parsed
	}
	if os.Getenv(apiReplicasEnv) == "" {
		t.Setenv(apiReplicasEnv, "3")
	}
	return loadScenario{Runs: number(loadRunsEnv, 1000), Runners: number(loadRunnersEnv, 50), Hold: hold, Replicas: apiReplicas(t)}
}

type claimed struct {
	runID string
	at    time.Time
}

// holdingExecutor is a fake runner's work: it notes when it got the run,
// writes one marker event after markerDelay, keeps the run going for hold and
// ends it with no change. No step runs, so the plane is all that is measured.
type holdingExecutor struct {
	data    string
	hold    time.Duration
	claimed chan<- claimed
	running *atomic.Int64
	peak    *atomic.Int64
}

func (e holdingExecutor) Execute(ctx context.Context, run runnerv1.RunRequest) runnerv1.Completion {
	e.claimed <- claimed{runID: run.RunID, at: time.Now()}
	now := e.running.Add(1)
	defer e.running.Add(-1)
	for peak := e.peak.Load(); now > peak && !e.peak.CompareAndSwap(peak, now); peak = e.peak.Load() {
	}
	events, err := sdk.OpenEventLog(e.data, run.RunID)
	if err != nil {
		return runnerv1.Completion{State: "failed", Error: err.Error()}
	}
	defer events.Close()
	started := time.Now()
	if !sleepFor(ctx, markerDelay) {
		return runnerv1.Completion{State: "cancelled"}
	}
	if err := events.Append(runnerv1.RunEvent{Type: loadMarker}); err != nil {
		return runnerv1.Completion{State: "failed", Error: err.Error()}
	}
	if !sleepFor(ctx, e.hold-time.Since(started)) {
		return runnerv1.Completion{State: "cancelled"}
	}
	return runnerv1.Completion{State: "succeeded", Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Nothing to do."}}
}

// sleepFor reports whether ctx was still live after the wait.
func sleepFor(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

type loadReport struct {
	Scenario loadScenario  `json:"scenario"`
	Claim    latencyReport `json:"claim"`
	// Start is from a job's creation until a runner's executor gets its run:
	// the claim and the time the plane took to queue the run before it.
	Start latencyReport `json:"start"`
	// QueuedOverMillis is how long the plane took to queue every run, from
	// the first queued_at to the last.
	QueuedOverMillis int64         `json:"queued_over_ms"`
	Delivery         latencyReport `json:"delivery"`
	PeakRunning      int64         `json:"peak_running"`
	RunnerStreams    int           `json:"runner_streams"`
	Sessions         int64         `json:"sessions"`
	ElapsedMillis    int64         `json:"elapsed_ms"`
	JobsPerDay       float64       `json:"jobs_per_day"`
	// Pools are the database pools of the plane's processes, the scheduler's
	// first, as each stood when the last job was done.
	Pools  []poolReport `json:"pools"`
	Missed []string     `json:"missed"`
}

// poolReport is what one process's database pool waited for. A wait is a
// query that found every connection in use.
type poolReport struct {
	Role          string  `json:"role"`
	MaxOpen       int     `json:"max_open"`
	Waits         int64   `json:"waits"`
	WaitMillis    float64 `json:"wait_ms"`
	MaxIdleClosed int64   `json:"max_idle_closed"`
}

type latencyReport struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50_ms"`
	P95   float64 `json:"p95_ms"`
	P99   float64 `json:"p99_ms"`
	Max   float64 `json:"max_ms"`
}

func reportLatency(summary latencySummary) latencyReport {
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	return latencyReport{Count: summary.count, P50: ms(summary.p50), P95: ms(summary.p95), P99: ms(summary.p99), Max: ms(summary.max)}
}

// TestLoad puts the #67 targets on a scheduler and API replicas on
// PostgreSQL behind a load balancer: a thousand runs at once, on fake runners
// built on the runner SDK, against a fake GitHub. It times how long runs wait
// for a slot, how long their events take to reach a client watching the job
// and how fast jobs go from created to done, and fails when one misses its
// objective. It runs only when JIDOKA_LOAD is set; CI runs it on a schedule.
func TestLoad(t *testing.T) {
	if os.Getenv(loadEnv) == "" {
		t.Skipf("set %s=1, and TEST_POSTGRES_URL, to put the plane under load", loadEnv)
	}
	scenario := scenarioFromEnv(t)
	found := prepare(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "load.yaml"), "description: One step the fake runners never run.\ntimeout: 30m\nsteps:\n  - name: hold\n    run: 'true'\n", 0o600)
	}})
	roles := planeRoles(t)
	jidokaConfig, err := config.LoadConfig(found.writeConfig(t, options{}, "127.0.0.1:0"))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := factory.Load(jidokaConfig.Server.Factory)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	planeLog, runnerLog := &lockedBuffer{}, &lockedBuffer{}
	// The plane checks as often as production does: at the scenarios' 20 ms, the
	// supervisor's scan of every live job takes CPU from the plane being measured.
	processes, address := servePlane(t, ctx, roles, 0, jidokaConfig, loaded, planeLog)
	leader := processes[0]

	claims := make(chan claimed, scenario.Runs)
	var running, peak atomic.Int64
	slots := (scenario.Runs + scenario.Runners - 1) / scenario.Runners
	var runners sync.WaitGroup
	for i := range scenario.Runners {
		token, err := leader.people.CreateToken(t.Context(), fmt.Sprintf("load-runner-%d", i), identity.RoleAll)
		if err != nil {
			t.Fatal(err)
		}
		data := t.TempDir()
		runner := sdk.Config{
			ControlPlane: "http://" + address, Token: token, DataDirectory: data, Log: runnerLog,
			Hello: runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "load", Slots: slots},
		}
		executor := holdingExecutor{data: data, hold: scenario.Hold, claimed: claims, running: &running, peak: &peak}
		runners.Go(func() {
			if err := sdk.Run(ctx, runner, executor); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(func() {
		cancel()
		runners.Wait()
		for _, p := range processes {
			if err := p.halt(); err != nil {
				t.Error(err)
			}
		}
	})

	token, err := leader.people.CreateToken(t.Context(), "load-client", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jidokav1connect.NewJobServiceClient(http.DefaultClient, "http://"+address+"/api")
	runs := jidokav1connect.NewRunServiceClient(http.DefaultClient, "http://"+address+"/api")
	watching, stopWatching := context.WithDeadline(ctx, waitDeadline(t))
	defer stopWatching()

	var deliveries []time.Duration
	var watchMu sync.Mutex
	watchErrors := map[string]int{}
	var watchers, creators sync.WaitGroup
	begin := time.Now()
	next := make(chan int)
	for range 32 {
		creators.Go(func() {
			for i := range next {
				response, err := jobs.CreateJob(t.Context(), withToken(connect.NewRequest(&jidokav1.CreateJobRequest{
					Key: fmt.Sprintf("load:%d", i), Repository: "owner/repo", Pipeline: "load",
					Work: &jidokav1.CreateJobRequest_Prompt{Prompt: "Hold a slot"},
				}), token))
				if err != nil || !response.Msg.Created {
					t.Errorf("CreateJob %d = %v, err = %v", i, response, err)
					continue
				}
				if i%watchEvery != 0 {
					continue
				}
				job := response.Msg.Job.Id
				watchers.Go(func() {
					lag, seen, err := watchRun(watching, jobs, runs, token, job)
					watchMu.Lock()
					defer watchMu.Unlock()
					if seen {
						deliveries = append(deliveries, lag)
					}
					if err != nil {
						watchErrors[err.Error()]++
					}
				})
			}
		})
	}
	for i := range scenario.Runs {
		next <- i
	}
	close(next)
	creators.Wait()
	if t.Failed() {
		t.FailNow()
	}

	var claimTimes []claimed
	for len(claimTimes) < scenario.Runs {
		select {
		case got := <-claims:
			claimTimes = append(claimTimes, got)
		case <-time.After(time.Until(waitDeadline(t))):
			t.Fatalf("only %d of %d runs started", len(claimTimes), scenario.Runs)
		}
	}
	waitForDoneJobs(t, leader, scenario.Runs)
	elapsed := time.Since(begin)
	watchers.Wait()

	var claimLatencies, startLatencies []time.Duration
	var firstQueued, lastQueued time.Time
	for _, got := range claimTimes {
		var createdStamp, queuedStamp string
		if err := leader.db.Pool().QueryRowContext(t.Context(), "SELECT jobs.created_at, runs.queued_at FROM runs JOIN jobs ON jobs.id = runs.job_id WHERE runs.id = $1", got.runID).Scan(&createdStamp, &queuedStamp); err != nil {
			t.Fatalf("created_at and queued_at of %s: %v", got.runID, err)
		}
		created, err := time.Parse(time.RFC3339Nano, createdStamp)
		if err != nil {
			t.Fatal(err)
		}
		queued, err := time.Parse(time.RFC3339Nano, queuedStamp)
		if err != nil {
			t.Fatal(err)
		}
		claimLatencies = append(claimLatencies, got.at.Sub(queued))
		startLatencies = append(startLatencies, got.at.Sub(created))
		if firstQueued.IsZero() || queued.Before(firstQueued) {
			firstQueued = queued
		}
		if queued.After(lastQueued) {
			lastQueued = queued
		}
	}
	claim, start, delivery := summarize(claimLatencies), summarize(startLatencies), summarize(deliveries)
	queuedOver := lastQueued.Sub(firstQueued)
	report := loadReport{
		Scenario: scenario, Claim: reportLatency(claim), Start: reportLatency(start), Delivery: reportLatency(delivery),
		QueuedOverMillis: queuedOver.Milliseconds(),
		PeakRunning:      peak.Load(),
		RunnerStreams:    strings.Count(runnerLog.String(), "connected to the control plane"),
		Pools:            poolReports(processes),
		Sessions:         postgresSessions(t, leader),
		ElapsedMillis:    elapsed.Milliseconds(),
		JobsPerDay:       float64(scenario.Runs) / elapsed.Seconds() * 86400,
		Missed:           []string{},
	}
	miss := func(format string, args ...any) { report.Missed = append(report.Missed, fmt.Sprintf(format, args...)) }
	if report.PeakRunning < int64(scenario.Runs) {
		miss("only %d of %d runs were running at once", report.PeakRunning, scenario.Runs)
	}
	if claim.p95 > sloClaim {
		miss("claim p95 is %s, over the objective of %s", claim.p95, sloClaim)
	}
	if report.RunnerStreams != scenario.Runners {
		miss("%d runners opened %d streams, want one each", scenario.Runners, report.RunnerStreams)
	}
	if want := scenario.Runs / watchEvery; delivery.count < want {
		miss("only %d of %d watched jobs saw their marker", delivery.count, want)
	}
	for message, count := range watchErrors {
		miss("%d of %d watchers: %s", count, scenario.Runs/watchEvery, message)
	}
	if most := int64(sessionsPerProcess * len(processes)); report.Sessions > most {
		miss("%d processes opened %d connections to PostgreSQL, want at most %d", len(processes), report.Sessions, most)
	}
	if delivery.p95 > sloDelivery {
		miss("delivery p95 is %s, over the objective of %s", delivery.p95, sloDelivery)
	}
	if report.JobsPerDay < sloJobsPerDay {
		miss("%.0f jobs a day, under the objective of %d", report.JobsPerDay, sloJobsPerDay)
	}

	t.Logf("%d runs on %d runners of %d slots, %d API replicas, each run held %s", scenario.Runs, scenario.Runners, slots, scenario.Replicas, scenario.Hold)
	t.Logf("claim (queued_at -> Execute): %s", claim)
	t.Logf("start (job created_at -> Execute): %s", start)
	t.Logf("the plane queued all %d runs over %s", len(claimTimes), queuedOver.Round(time.Millisecond))
	t.Logf("delivery (Append -> ListRunEvents on a watching client): %s", delivery)
	t.Logf("peak running %d, %d jobs done in %s, %.0f jobs a day", report.PeakRunning, scenario.Runs, elapsed.Round(time.Millisecond), report.JobsPerDay)
	t.Logf("%d runner streams for %d runners", report.RunnerStreams, scenario.Runners)
	for _, pool := range report.Pools {
		t.Logf("%s pool of %d: %d waits for %.0f ms, %d connections closed for want of an idle slot", pool.Role, pool.MaxOpen, pool.Waits, pool.WaitMillis, pool.MaxIdleClosed)
	}
	t.Logf("%d connections opened to PostgreSQL by %d processes", report.Sessions, len(processes))
	if path := os.Getenv(loadReportEnv); path != "" {
		body, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		for name, contents := range map[string][]byte{path: append(body, '\n'), path + ".plane.log": []byte(planeLog.String()), path + ".runner.log": []byte(runnerLog.String())} {
			if err := os.WriteFile(name, contents, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, missed := range report.Missed {
		t.Error(missed)
	}
}

// watchRun watches a job through the load balancer, as the web app does, until
// its run ends. It reads the output of each run the stream names until it finds
// the run's marker, and returns how long after the runner wrote the marker it
// read it, and whether it did. It fails when the stream ends before the run.
func watchRun(ctx context.Context, jobs jidokav1connect.JobServiceClient, runs jidokav1connect.RunServiceClient, token, job string) (lag time.Duration, seen bool, err error) {
	stream, err := jobs.WatchJob(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobRequest{JobId: job}), token))
	if err != nil {
		return 0, false, err
	}
	defer stream.Close()
	cursors := map[string]int64{}
	for stream.Receive() {
		if stream.Msg().GetEvent().GetType() == string(eventsv1.RunEnded) {
			return lag, seen, nil
		}
		run := stream.Msg().RunId
		if run == "" || seen {
			continue
		}
		for {
			page, err := runs.ListRunEvents(ctx, withToken(connect.NewRequest(&jidokav1.ListRunEventsRequest{RunId: run, AfterCursor: cursors[run]}), token))
			if err != nil {
				return 0, false, err
			}
			for _, event := range page.Msg.Events {
				if event.Type == loadMarker {
					lag, seen = time.Since(event.Time.AsTime()), true
				}
			}
			if seen || page.Msg.NextCursor == cursors[run] {
				break
			}
			cursors[run] = page.Msg.NextCursor
		}
	}
	return lag, seen, fmt.Errorf("the stream ended before the run did: %v", stream.Err())
}

// postgresSessions is how many connections PostgreSQL counts to the system's
// database. The database is new, so they are all the system's.
func postgresSessions(t *testing.T, leader *process) int64 {
	t.Helper()
	var sessions int64
	if err := leader.db.Pool().QueryRowContext(t.Context(), "SELECT sessions FROM pg_stat_database WHERE datname = current_database()").Scan(&sessions); err != nil {
		t.Fatalf("count the connections to PostgreSQL: %v", err)
	}
	return sessions
}

// waitForDoneJobs fails at once when a job ends another way.
func waitForDoneJobs(t *testing.T, leader *process, want int) {
	t.Helper()
	deadline := waitDeadline(t)
	for {
		var done, ended int
		err := leader.db.Pool().QueryRowContext(t.Context(), "SELECT COUNT(*) FILTER (WHERE state = 'done'), COUNT(*) FILTER (WHERE state IN ('failed', 'cancelled')) FROM jobs").Scan(&done, &ended)
		if err != nil {
			t.Fatal(err)
		}
		if ended > 0 {
			t.Fatalf("%d jobs failed or were cancelled", ended)
		}
		if done >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d jobs are done", done, want)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func poolReports(processes []*process) []poolReport {
	reports := make([]poolReport, len(processes))
	for i, p := range processes {
		stats := p.db.Pool().Stats()
		reports[i] = poolReport{
			Role: p.role.String(), MaxOpen: stats.MaxOpenConnections, Waits: stats.WaitCount,
			WaitMillis: float64(stats.WaitDuration.Microseconds()) / 1000, MaxIdleClosed: stats.MaxIdleClosed,
		}
	}
	return reports
}
