package agentrunner

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const fixtureRun = "run_0123456789abcdef01234567"

// transports serve a control plane for each way a daemon reaches one. A
// behavior that holds for both is tested over each.
var transports = map[string]func(http.Handler) *httptest.Server{
	"stream": h2cServer,
	// An HTTP/1.1 server holds no stream, so the daemon falls back to it.
	"long poll": httptest.NewServer,
}

// h2cServer serves handler over HTTP/1.1 and over HTTP/2 in the clear, as the
// control plane does.
func h2cServer(handler http.Handler) *httptest.Server {
	server := httptest.NewUnstartedServer(handler)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetHTTP1(true)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	return server
}

func eachTransport(t *testing.T, test func(t *testing.T, serve func(http.Handler) *httptest.Server)) {
	for name, serve := range transports {
		t.Run(name, func(t *testing.T) { test(t, serve) })
	}
}

type executorFunc func(context.Context, runnerv1.RunRequest) runner.RunResult

func (e executorFunc) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return e(ctx, request)
}

func succeed(context.Context, runnerv1.RunRequest) runner.RunResult {
	return runner.RunResult{State: runner.StateSucceeded}
}

// testDaemon is a daemon with short intervals for a control plane at url.
func testDaemon(t *testing.T, url string, slots int, executor Executor) *Daemon {
	t.Helper()
	return &Daemon{
		config:            config.Runner{DataDirectory: t.TempDir(), Slots: slots},
		client:            NewClient(url, "runner-token"),
		executor:          executor,
		log:               io.Discard,
		pollInterval:      5 * time.Millisecond,
		heartbeatInterval: 5 * time.Millisecond,
		eventInterval:     5 * time.Millisecond,
		retryInterval:     5 * time.Millisecond,
		maxBackoff:        time.Second,
	}
}

// run runs a daemon until the test ends, and returns what stops it early.
func run(t *testing.T, daemon *Daemon) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan struct{})
	go func() { _ = daemon.Run(ctx); close(finished) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Error("daemon did not stop")
		}
	})
	return cancel
}

// startDaemon runs a daemon against plane, served by serve.
func startDaemon(t *testing.T, plane *fakeControlPlane, serve func(http.Handler) *httptest.Server, slots int, executor Executor) (*Daemon, context.CancelFunc) {
	t.Helper()
	server := serve(plane.Handler())
	t.Cleanup(server.Close)
	daemon := testDaemon(t, server.URL, slots, executor)
	return daemon, run(t, daemon)
}

func waitDone(t *testing.T, plane *fakeControlPlane) string {
	t.Helper()
	select {
	case id := <-plane.done:
		return id
	case <-time.After(10 * time.Second):
		t.Fatal("run did not complete")
		return ""
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

// untilCancelled runs until it is stopped, or gives up after ten seconds.
func untilCancelled(ctx context.Context, _ runnerv1.RunRequest) runner.RunResult {
	select {
	case <-ctx.Done():
		return runner.RunResult{State: runner.StateCancelled}
	case <-time.After(10 * time.Second):
		return runner.RunResult{State: runner.StateSucceeded}
	}
}

func TestDaemonRunsAndReportsResult(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		daemon, _ := startDaemon(t, plane, serve, 1, executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
			return runner.RunResult{State: runner.StateSucceeded, Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
		}))
		waitDone(t, plane)
		completion := plane.completion(fixtureRun)
		if completion.RunID != fixtureRun || completion.State != "succeeded" || completion.Report.Summary != "Done" {
			t.Fatalf("completion = %+v", completion)
		}
		hello, token, _ := plane.seen()
		if token != "Bearer runner-token" || strings.Join(hello.Harnesses, ",") != runnerv1.StepsHarness || hello.Kind != "local" || hello.Slots != 1 {
			t.Fatalf("token = %q, hello = %+v", token, hello)
		}
		waitFor(t, func() bool {
			_, err := os.Stat(daemon.runDirectory(fixtureRun))
			return os.IsNotExist(err)
		})
	})
}

// A run ID names directories on the runner, so the daemon takes no run whose
// ID is not one, whatever the control plane sent.
func TestDaemonTakesNoRunWithAnInvalidID(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane("../../escape", fixtureRun)
		var ran []string
		var mu sync.Mutex
		daemon, _ := startDaemon(t, plane, serve, 1, executorFunc(func(_ context.Context, request runnerv1.RunRequest) runner.RunResult {
			mu.Lock()
			ran = append(ran, request.RunID)
			mu.Unlock()
			return runner.RunResult{State: runner.StateSucceeded}
		}))
		outside := filepath.Join(daemon.config.DataDirectory, "escape")
		if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		if id := waitDone(t, plane); id != fixtureRun {
			t.Fatalf("completed %q", id)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(ran) != 1 || ran[0] != fixtureRun {
			t.Fatalf("ran %q", ran)
		}
		if _, err := os.Stat(outside); err != nil {
			t.Fatalf("a file outside runs/ is gone: %v", err)
		}
	})
}

func TestDaemonStopsTheRunWhenAHeartbeatIsAnsweredWithACancel(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		plane.heartbeat = func(string) (bool, error) { return true, nil }
		startDaemon(t, plane, serve, 1, executorFunc(untilCancelled))
		waitDone(t, plane)
		if got := plane.completion(fixtureRun).State; got != "cancelled" {
			t.Fatalf("state = %s", got)
		}
	})
}

func TestDaemonKeepsWorkingWhenHeartbeatsFail(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		plane.heartbeat = func(string) (bool, error) {
			return false, connect.NewError(connect.CodeUnavailable, errors.New("down"))
		}
		stopped := atomic.Bool{}
		startDaemon(t, plane, serve, 1, executorFunc(func(ctx context.Context, _ runnerv1.RunRequest) runner.RunResult {
			for plane.heartbeatsOf(fixtureRun) < 3 {
				if ctx.Err() != nil {
					stopped.Store(true)
					return runner.RunResult{State: runner.StateCancelled}
				}
				time.Sleep(time.Millisecond)
			}
			return runner.RunResult{State: runner.StateSucceeded}
		}))
		waitDone(t, plane)
		if stopped.Load() || plane.completion(fixtureRun).State != "succeeded" {
			t.Fatalf("stopped = %v, state = %s", stopped.Load(), plane.completion(fixtureRun).State)
		}
	})
}

func TestDaemonRetriesACompletionTheControlPlaneSaysToRetry(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		refusals := atomic.Int64{}
		plane.complete = func(_ context.Context, completion runnerv1.Completion) runnerv1.Ack {
			if refusals.Add(1) <= 3 {
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "database is locked", Retry: true}
			}
			return plane.record(completion)
		}
		startDaemon(t, plane, serve, 1, executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
			return runner.RunResult{State: runner.StateFailed, Error: "exit 1"}
		}))
		waitDone(t, plane)
		if got := plane.completion(fixtureRun); got.State != "failed" || got.Error != "exit 1" {
			t.Fatalf("completion = %+v", got)
		}
	})
}

// A completion the control plane refuses for good is not sent again: the run
// is reported once and the slot moves on.
func TestDaemonDoesNotRetryACompletionRefusedForGood(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		second := "run_0123456789abcdef01234568"
		plane := newFakeControlPlane(fixtureRun, second)
		attempts := atomic.Int64{}
		plane.complete = func(_ context.Context, completion runnerv1.Completion) runnerv1.Ack {
			if completion.RunID == fixtureRun {
				attempts.Add(1)
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "run is not active"}
			}
			return plane.record(completion)
		}
		startDaemon(t, plane, serve, 1, executorFunc(succeed))
		if id := waitDone(t, plane); id != second {
			t.Fatalf("completed %q", id)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("sent the refused completion %d times, want once", got)
		}
	})
}

func TestDaemonRunsUpToItsSlots(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun, "run_0123456789abcdef01234568")
		release := make(chan struct{})
		running := atomic.Int64{}
		startDaemon(t, plane, serve, 2, executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
			running.Add(1)
			<-release
			return runner.RunResult{State: runner.StateSucceeded}
		}))
		waitFor(t, func() bool { return running.Load() == 2 })
		close(release)
		waitDone(t, plane)
		waitDone(t, plane)
	})
}

func TestAFullDaemonAsksForNoRun(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		release := make(chan struct{})
		started := make(chan struct{})
		startDaemon(t, plane, serve, 1, executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
			close(started)
			<-release
			return runner.RunResult{State: runner.StateSucceeded}
		}))
		<-started
		_, _, before := plane.seen()
		time.Sleep(50 * time.Millisecond)
		if _, _, after := plane.seen(); after != before {
			t.Fatalf("asked for a run while full: %d readies, then %d", before, after)
		}
		close(release)
		waitDone(t, plane)
	})
}

func TestStoppingDaemonStillReportsTheRun(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		started := make(chan struct{})
		_, cancel := startDaemon(t, plane, serve, 1, executorFunc(func(ctx context.Context, _ runnerv1.RunRequest) runner.RunResult {
			close(started)
			<-ctx.Done()
			return runner.RunResult{State: runner.StateCancelled}
		}))
		<-started
		cancel()
		waitDone(t, plane)
		if got := plane.completion(fixtureRun).State; got != "cancelled" {
			t.Fatalf("state = %s", got)
		}
	})
}

func TestOnlyALocalRunnerProbesItsHarnesses(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("runner-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	local, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, probed := local.InstalledHarnesses(); !probed {
		t.Fatal("a local runner did not probe")
	}
	kube, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile, Kubernetes: &config.Kubernetes{}}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if harnesses, probed := kube.InstalledHarnesses(); probed || harnesses != nil {
		t.Fatalf("a Kubernetes runner reported (%v, %v) from its own PATH", harnesses, probed)
	}
}

func TestDaemonInstalledHarnessesReflectsPath(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("runner-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	emptyDaemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got, probed := emptyDaemon.InstalledHarnesses()
	if !probed || len(got) != 0 {
		t.Fatalf("empty PATH InstalledHarnesses = (%v, %v), want ([], true)", got, probed)
	}

	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(emptyBin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	populatedDaemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got, probed = populatedDaemon.InstalledHarnesses()
	if !probed || strings.Join(got, ",") != "claude,codex" {
		t.Fatalf("populated PATH InstalledHarnesses = (%v, %v), want ([claude codex], true)", got, probed)
	}
}

// lockedBuffer is a log that slots can write to at once.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// countCalls counts the calls a handler gets to the runner protocol.
func countCalls(calls *atomic.Int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if protocolRequest(r) {
			calls.Add(1)
		}
		next.ServeHTTP(w, r)
	})
}

func TestDaemonExplainsARejectedTokenOnceAndBacksOff(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane()
		plane.reject(true)
		var calls atomic.Int64
		server := serve(countCalls(&calls, plane.Handler()))
		t.Cleanup(server.Close)
		log := &lockedBuffer{}
		daemon := testDaemon(t, server.URL, 2, nil)
		daemon.log = log
		daemon.maxBackoff = time.Hour
		cancel := run(t, daemon)
		time.Sleep(400 * time.Millisecond)
		cancel()

		// Two slots asking every 5ms for 400ms would ask about 160 times.
		// Doubling from 5ms, each asks at most 8 times.
		if got := calls.Load(); got > 20 {
			t.Fatalf("asked %d times with a rejected token, want backoff", got)
		}
		want := "the control plane at " + server.URL + " rejected this runner's token"
		if got := strings.Count(log.String(), want); got != 1 {
			t.Fatalf("logged the rejection %d times, want once; log:\n%s", got, log.String())
		}
		if !strings.Contains(log.String(), "a different Jidoka") || !strings.Contains(log.String(), "revoked") {
			t.Fatalf("log does not explain the likely causes:\n%s", log.String())
		}
		if strings.Contains(log.String(), "asking the control plane for a run:") {
			t.Fatalf("logged each rejected request:\n%s", log.String())
		}
	})
}

func TestDaemonRecoversWhenItsTokenIsAcceptedAgain(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane()
		plane.reject(true)
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		log := &lockedBuffer{}
		daemon := testDaemon(t, server.URL, 1, executorFunc(succeed))
		daemon.log = log
		daemon.maxBackoff = 20 * time.Millisecond
		run(t, daemon)

		waitFor(t, func() bool { return strings.Contains(log.String(), "rejected this runner's token") })
		plane.reject(false)
		plane.push(runnerv1.RunRequest{RunID: fixtureRun, Pipeline: "default"})
		if id := waitDone(t, plane); id != fixtureRun {
			t.Fatalf("completed %q", id)
		}
		waitFor(t, func() bool { return strings.Contains(log.String(), "accepted this runner's token") })
	})
}

func TestDaemonSendsConfiguredLabelsInItsHello(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := httptest.NewServer(plane.Handler())
	t.Cleanup(server.Close)
	daemon := testDaemon(t, server.URL, 1, executorFunc(succeed))
	daemon.config.Labels = []string{"gpu", "macos"}
	run(t, daemon)

	waitDone(t, plane)
	if hello, _, _ := plane.seen(); strings.Join(hello.Labels, ",") != "gpu,macos" {
		t.Fatalf("hello labels = %q, want gpu,macos", hello.Labels)
	}
}

func TestDaemonReportsWaitingGateCompletion(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := httptest.NewServer(plane.Handler())
	t.Cleanup(server.Close)
	wantCP := &runnerv1.Checkpoint{
		FailedStep:   "approve-spec",
		HeadSHA:      "1111111111111111111111111111111111111111",
		BaseRef:      "origin/HEAD",
		BaseSHA:      "0000000000000000000000000000000000000000",
		ControlFiles: map[string]string{"spec.md": "# Spec\n"},
	}
	run(t, testDaemon(t, server.URL, 1, executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
		return runner.RunResult{
			State:       runner.StateWaiting,
			GateStep:    "approve-spec",
			GateDetails: "# Spec",
			Checkpoint:  wantCP,
			Stages: []runnerv1.StageResult{
				{Name: "spec", Kind: "step", State: string(runner.StateSucceeded)},
				{Name: "approve-spec", Kind: "gate", State: runnerv1.StageWaiting},
				{Name: "implement", Kind: "step", State: runnerv1.StageSkipped},
			},
		}
	})))

	waitDone(t, plane)
	got := plane.completion(fixtureRun)
	if got.State != string(runner.StateWaiting) || got.GateStep != "approve-spec" || got.GateDetails != "# Spec" {
		t.Fatalf("completion = %+v", got)
	}
	if got.Checkpoint == nil || got.Checkpoint.BaseSHA != wantCP.BaseSHA || got.Checkpoint.ControlFiles["spec.md"] != "# Spec\n" {
		t.Fatalf("completion.Checkpoint = %+v", got.Checkpoint)
	}
}

func TestDaemonReportsTriggerRequestsOnCompletion(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := httptest.NewServer(plane.Handler())
	t.Cleanup(server.Close)
	wantTriggers := []runnerv1.TriggerRequest{
		{Step: "start-tests", Pipeline: "gpu-tests"},
		{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}},
	}
	run(t, testDaemon(t, server.URL, 1, executorFunc(func(context.Context, runnerv1.RunRequest) runner.RunResult {
		return runner.RunResult{State: runner.StateSucceeded, Triggers: wantTriggers}
	})))

	waitDone(t, plane)
	got := plane.completion(fixtureRun)
	if len(got.Triggers) != 2 || got.Triggers[0].Step != "start-tests" || got.Triggers[0].Pipeline != "gpu-tests" || got.Triggers[1].Step != "start-deploy" || got.Triggers[1].Pipeline != "deploy" || got.Triggers[1].Vars["environment"] != "staging" {
		t.Fatalf("completion.Triggers = %+v", got.Triggers)
	}
}

func TestDaemonDefaultsSeparateCompletionTimeoutFromCallTimeout(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("runner-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	daemon, err := NewDaemon(config.Runner{ControlPlane: "http://127.0.0.1:1", TokenFile: tokenFile}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if daemon.callTimeout != 15*time.Second || daemon.completeTimeout < 90*time.Second {
		t.Fatalf("callTimeout = %v, completeTimeout = %v, want 15s and at least 90s", daemon.callTimeout, daemon.completeTimeout)
	}
	if daemon.retryTimeout <= 0 || daemon.retryMaxBackoff <= daemon.retryInterval {
		t.Fatalf("retry config = (interval=%v maxBackoff=%v timeout=%v)", daemon.retryInterval, daemon.retryMaxBackoff, daemon.retryTimeout)
	}
}

// A completion may take the control plane longer than a heartbeat, so it
// waits for its own, longer timeout.
func TestDaemonSlowCompletionSucceedsPastTheCallTimeout(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
			select {
			case <-time.After(100 * time.Millisecond):
				return plane.record(completion)
			case <-ctx.Done():
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "gone", Retry: true}
			}
		}
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		daemon := testDaemon(t, server.URL, 1, executorFunc(succeed))
		daemon.callTimeout = 25 * time.Millisecond
		daemon.completeTimeout = 500 * time.Millisecond
		daemon.retryTimeout = 2 * time.Second
		run(t, daemon)
		waitDone(t, plane)
		if got := plane.completion(fixtureRun).State; got != "succeeded" {
			t.Fatalf("completion state = %q, want succeeded", got)
		}
	})
}

func TestDaemonGivesUpOnACompletionRefusedUntilItsBudgetEndsAndFreesTheSlot(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		second := "run_0123456789abcdef01234568"
		plane := newFakeControlPlane(fixtureRun, second)
		var mu sync.Mutex
		var attempts []time.Time
		plane.complete = func(_ context.Context, completion runnerv1.Completion) runnerv1.Ack {
			if completion.RunID == fixtureRun {
				mu.Lock()
				attempts = append(attempts, time.Now())
				mu.Unlock()
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "database is down", Retry: true}
			}
			return plane.record(completion)
		}
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		log := &lockedBuffer{}
		daemon := testDaemon(t, server.URL, 1, executorFunc(succeed))
		daemon.log = log
		daemon.retryInterval = 10 * time.Millisecond
		daemon.retryMaxBackoff = 80 * time.Millisecond
		daemon.retryTimeout = 180 * time.Millisecond
		daemon.completeTimeout = 50 * time.Millisecond
		run(t, daemon)

		// The single slot abandons the first run and takes the second.
		if id := waitDone(t, plane); id != second {
			t.Fatalf("completed %q", id)
		}

		// The lease of the abandoned run is no longer renewed.
		before := plane.heartbeatsOf(fixtureRun)
		time.Sleep(40 * time.Millisecond)
		if after := plane.heartbeatsOf(fixtureRun); after != before {
			t.Fatalf("lease kept renewing after giving up: %d then %d heartbeats", before, after)
		}
		// It retried with backoff, not in a tight 10ms loop of 18 or more.
		mu.Lock()
		count := len(attempts)
		mu.Unlock()
		if count < 2 || count > 10 {
			t.Fatalf("attempts = %d, want between 2 and 10 with exponential backoff", count)
		}
		if !strings.Contains(log.String(), "jidoka: report run "+fixtureRun) {
			t.Fatalf("expected failure log for %s, got:\n%s", fixtureRun, log.String())
		}
		if _, err := os.Stat(daemon.runDirectory(fixtureRun)); !os.IsNotExist(err) {
			t.Fatalf("abandoned run directory was not cleaned up: %v", err)
		}
	})
}

func TestDaemonGivesUpOnACompletionNeverAnsweredAndFreesTheSlot(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		second := "run_0123456789abcdef01234568"
		plane := newFakeControlPlane(fixtureRun, second)
		var attempts atomic.Int64
		plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
			if completion.RunID == fixtureRun {
				attempts.Add(1)
				<-ctx.Done()
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "gone", Retry: true}
			}
			return plane.record(completion)
		}
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		daemon := testDaemon(t, server.URL, 1, executorFunc(succeed))
		daemon.retryInterval = 10 * time.Millisecond
		daemon.retryMaxBackoff = 40 * time.Millisecond
		daemon.retryTimeout = 160 * time.Millisecond
		daemon.completeTimeout = 35 * time.Millisecond
		run(t, daemon)

		if id := waitDone(t, plane); id != second {
			t.Fatalf("completed %q", id)
		}
		before := plane.heartbeatsOf(fixtureRun)
		time.Sleep(40 * time.Millisecond)
		if after := plane.heartbeatsOf(fixtureRun); after != before {
			t.Fatalf("lease kept renewing after the budget ran out: %d then %d heartbeats", before, after)
		}
		if got := attempts.Load(); got < 2 {
			t.Fatalf("attempts = %d, want at least 2 timed-out attempts before giving up", got)
		}
	})
}

func TestRetryBoundsAndNonRetryableErrors(t *testing.T) {
	unavailable := connect.NewError(connect.CodeUnavailable, errors.New("down"))
	t.Run("stops at retryMaxAttempts", func(t *testing.T) {
		d := &Daemon{
			retryInterval:    time.Millisecond,
			retryMaxBackoff:  4 * time.Millisecond,
			retryMaxAttempts: 3,
		}
		attempts := 0
		err := d.retry(t.Context(), time.Second, time.Second, func(context.Context) error {
			attempts++
			return unavailable
		})
		if err == nil || attempts != 3 {
			t.Fatalf("attempts = %d, err = %v; want 3 attempts with error", attempts, err)
		}
	})

	for name, permanent := range map[string]error{
		"a refusal for good":         &refusal{runnerv1.Ack{Error: "run is not active"}},
		"a permission error":         connect.NewError(connect.CodePermissionDenied, errors.New("not a runner token")),
		"an error of the runner own": errors.New("corrupt event spool"),
	} {
		t.Run("does not retry "+name, func(t *testing.T) {
			d := &Daemon{
				retryInterval:   time.Millisecond,
				retryMaxBackoff: 4 * time.Millisecond,
			}
			attempts := 0
			err := d.retry(t.Context(), time.Second, time.Second, func(context.Context) error {
				attempts++
				return permanent
			})
			if err == nil || attempts != 1 {
				t.Fatalf("attempts = %d, err = %v; want 1 attempt with error", attempts, err)
			}
		})
	}

	t.Run("retries context.DeadlineExceeded until success", func(t *testing.T) {
		d := &Daemon{
			retryInterval:   time.Millisecond,
			retryMaxBackoff: 4 * time.Millisecond,
		}
		attempts := 0
		err := d.retry(t.Context(), time.Second, time.Second, func(context.Context) error {
			attempts++
			if attempts < 3 {
				return context.DeadlineExceeded
			}
			return nil
		})
		if err != nil || attempts != 3 {
			t.Fatalf("attempts = %d, err = %v; want 3 attempts with nil error", attempts, err)
		}
	})

	t.Run("jitteredBackoff stays within [backoff/2, backoff]", func(t *testing.T) {
		const base = 100 * time.Millisecond
		for range 100 {
			got := jitteredBackoff(base)
			if got < base/2 || got > base {
				t.Fatalf("jitteredBackoff(%v) = %v, out of [%v, %v]", base, got, base/2, base)
			}
		}
	})
}
