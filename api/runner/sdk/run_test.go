package sdk

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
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

type executorFunc func(context.Context, runnerv1.RunRequest) runnerv1.Completion

func (e executorFunc) Execute(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
	return e(ctx, request)
}

func succeed(context.Context, runnerv1.RunRequest) runnerv1.Completion {
	return runnerv1.Completion{State: "succeeded"}
}

// testDaemon is a daemon with short intervals for a control plane at url.
func testDaemon(t *testing.T, url string, slots int, executor Executor) *daemon {
	t.Helper()
	d := newDaemon(Config{
		ControlPlane:      url,
		Token:             "runner-token",
		Hello:             runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "local", Slots: slots},
		DataDirectory:     t.TempDir(),
		HeartbeatInterval: 5 * time.Millisecond,
		EventInterval:     5 * time.Millisecond,
	}, executor)
	d.pollInterval = 5 * time.Millisecond
	d.retryInterval = 5 * time.Millisecond
	d.reconnect.first, d.reconnect.limit = 5*time.Millisecond, time.Second
	return d
}

// run runs a daemon until the test ends, and returns what stops it early.
func run(t *testing.T, daemon *daemon) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan struct{})
	go func() { daemon.run(ctx); close(finished) }()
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
func startDaemon(t *testing.T, plane *fakeControlPlane, serve func(http.Handler) *httptest.Server, slots int, executor Executor) (*daemon, context.CancelFunc) {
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

// A reported run's spool is removed, and its completion names the run.
func TestDaemonRemovesARunsFilesOnceItIsReported(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := h2cServer(plane.Handler())
	t.Cleanup(server.Close)
	var d *daemon
	d = testDaemon(t, server.URL, 1, executorFunc(func(_ context.Context, request runnerv1.RunRequest) runnerv1.Completion {
		events, err := OpenEventLog(d.dataDirectory, request.RunID)
		if err != nil {
			return runnerv1.Completion{State: "failed", Error: err.Error()}
		}
		defer events.Close()
		if err := events.Append(runnerv1.RunEvent{Type: "step.started"}); err != nil {
			return runnerv1.Completion{State: "failed", Error: err.Error()}
		}
		return runnerv1.Completion{State: "succeeded"}
	}))
	run(t, d)
	waitDone(t, plane)
	if got := plane.completion(fixtureRun); got.RunID != fixtureRun || got.State != "succeeded" {
		t.Fatalf("completion = %+v", got)
	}
	waitFor(t, func() bool {
		_, err := os.Stat(runDirectory(d.dataDirectory, fixtureRun))
		return os.IsNotExist(err)
	})
}

// The control plane is out of reach for the run's first three heartbeats, and
// back for its completion. On the stream, each failed heartbeat ends the
// stream, so one failing later could end the completion's stream as well.
func TestDaemonKeepsWorkingWhenHeartbeatsFail(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		plane.heartbeat = func(runID string) (bool, error) {
			if plane.heartbeatsOf(runID) <= 3 {
				return false, connect.NewError(connect.CodeUnavailable, errors.New("down"))
			}
			return false, nil
		}
		stopped := atomic.Bool{}
		startDaemon(t, plane, serve, 1, executorFunc(func(ctx context.Context, _ runnerv1.RunRequest) runnerv1.Completion {
			for plane.heartbeatsOf(fixtureRun) < 3 {
				if ctx.Err() != nil {
					stopped.Store(true)
					return runnerv1.Completion{State: "cancelled"}
				}
				time.Sleep(time.Millisecond)
			}
			return runnerv1.Completion{State: "succeeded"}
		}))
		waitDone(t, plane)
		if stopped.Load() || plane.completion(fixtureRun).State != "succeeded" {
			t.Fatalf("stopped = %v, state = %s", stopped.Load(), plane.completion(fixtureRun).State)
		}
	})
}

func TestDaemonRunsUpToItsSlots(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun, "run_0123456789abcdef01234568")
		release := make(chan struct{})
		running := atomic.Int64{}
		startDaemon(t, plane, serve, 2, executorFunc(func(context.Context, runnerv1.RunRequest) runnerv1.Completion {
			running.Add(1)
			<-release
			return runnerv1.Completion{State: "succeeded"}
		}))
		waitFor(t, func() bool { return running.Load() == 2 })
		close(release)
		waitDone(t, plane)
		waitDone(t, plane)
	})
}

func TestStoppingDaemonStillReportsTheRun(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane(fixtureRun)
		started := make(chan struct{})
		_, cancel := startDaemon(t, plane, serve, 1, executorFunc(func(ctx context.Context, _ runnerv1.RunRequest) runnerv1.Completion {
			close(started)
			<-ctx.Done()
			return runnerv1.Completion{State: "cancelled"}
		}))
		<-started
		cancel()
		waitDone(t, plane)
		if got := plane.completion(fixtureRun).State; got != "cancelled" {
			t.Fatalf("state = %s", got)
		}
	})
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

// How often a runner asks with a rejected token is in the conformance suite.
func TestDaemonExplainsARejectedTokenOnce(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane()
		plane.reject(true)
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		log := &lockedBuffer{}
		daemon := testDaemon(t, server.URL, 2, nil)
		daemon.log = log
		cancel := run(t, daemon)
		time.Sleep(100 * time.Millisecond)
		cancel()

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
		daemon.reconnect.limit = 20 * time.Millisecond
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

// While the control plane is down, a runner with eight slots tries to reach
// it once per step, not once per slot. Each wait is a random time in the
// upper half of a step that starts at 2 seconds and doubles up to a minute.
// The first answer ends the wait, and the next failure starts from 2 seconds.
func TestDaemonTriesOncePerStepWhileTheControlPlaneIsDown(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		const slots = 8
		plane := newFakeControlPlane()
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		daemon := testDaemon(t, server.URL, slots, executorFunc(succeed))
		daemon.reconnect.first, daemon.reconnect.limit = 2*time.Second, time.Minute
		// The test ends each wait itself, so no wait takes its time.
		waits, ends := make(chan time.Duration), make(chan struct{})
		daemon.reconnect.sleep = func(ctx context.Context, wait time.Duration) {
			if wait == 0 {
				return
			}
			select {
			case waits <- wait:
			case <-ctx.Done():
				return
			}
			select {
			case <-ends:
			case <-ctx.Done():
			}
		}
		nextWait := func() time.Duration {
			t.Helper()
			select {
			case wait := <-waits:
				return wait
			case <-time.After(10 * time.Second):
				t.Fatal("the daemon did not wait to reach the control plane")
				return 0
			}
		}
		run(t, daemon)
		waitFor(t, func() bool { return plane.readyCount() == slots })

		plane.goDown()
		before := plane.callCount()
		step := 2 * time.Second
		var atLimit []time.Duration
		for try := 0; ; try++ {
			wait := nextWait()
			if wait < step/2 || wait > step {
				t.Fatalf("wait %d is %v, want between %v and %v", try+1, wait, step/2, step)
			}
			if calls := plane.callCount() - before; calls != try {
				t.Fatalf("%d slots made %d calls in %d steps, want one per step", slots, calls, try)
			}
			if step == time.Minute {
				if atLimit = append(atLimit, wait); len(atLimit) == 3 {
					break
				}
			}
			step = min(2*step, time.Minute)
			ends <- struct{}{}
		}
		if atLimit[0] == atLimit[1] && atLimit[1] == atLimit[2] {
			t.Fatalf("every wait at the limit is %v, want them to differ", atLimit[0])
		}

		plane.comeBack()
		ends <- struct{}{}
		waitFor(t, func() bool { return plane.readyCount() == 2*slots })
		plane.goDown()
		if wait := nextWait(); wait < time.Second || wait > 2*time.Second {
			t.Fatalf("the first wait after the control plane answered is %v, want between 1s and 2s", wait)
		}
	})
}

func TestDaemonDefaultsSeparateCompletionTimeoutFromCallTimeout(t *testing.T) {
	daemon := newDaemon(Config{ControlPlane: "http://127.0.0.1:1"}, nil)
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

// waitLeaseStops fails unless the run's heartbeat count holds still for a
// window several heartbeat intervals long. A heartbeat the daemon sent just
// before it stopped the lease can reach the control plane a moment later, so
// the count may still grow once or twice; a lease that is still renewed never
// holds still.
func waitLeaseStops(t *testing.T, plane *fakeControlPlane, runID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	before := plane.heartbeatsOf(runID)
	for {
		time.Sleep(40 * time.Millisecond)
		after := plane.heartbeatsOf(runID)
		if after == before {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lease kept renewing after giving up: %d then %d heartbeats", before, after)
		}
		before = after
	}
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
		waitLeaseStops(t, plane, fixtureRun)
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
		if _, err := os.Stat(runDirectory(daemon.dataDirectory, fixtureRun)); !os.IsNotExist(err) {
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
		waitLeaseStops(t, plane, fixtureRun)
		if got := attempts.Load(); got < 2 {
			t.Fatalf("attempts = %d, want at least 2 timed-out attempts before giving up", got)
		}
	})
}

// That a message refused for good is sent once is in the conformance suite.
func TestRetryBoundsAndNonRetryableErrors(t *testing.T) {
	for name, permanent := range map[string]error{
		"a permission error":         connect.NewError(connect.CodePermissionDenied, errors.New("not a runner token")),
		"an error of the runner own": errors.New("corrupt event spool"),
	} {
		t.Run("does not retry "+name, func(t *testing.T) {
			d := &daemon{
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
		d := &daemon{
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

	// A message whose stream ended before its answer goes again on the next
	// stream, even when the end the runner saw was its own close. The
	// conformance suite's broken stream ends with an error of the control
	// plane's, which is retryable on its own.
	t.Run("retries a message whose stream ended", func(t *testing.T) {
		d := &daemon{retryInterval: time.Millisecond, retryMaxBackoff: 4 * time.Millisecond}
		attempts := 0
		err := d.retry(t.Context(), time.Second, time.Second, func(context.Context) error {
			attempts++
			if attempts == 1 {
				return &streamEnded{connect.NewError(connect.CodeCanceled, context.Canceled)}
			}
			return nil
		})
		if err != nil || attempts != 2 {
			t.Fatalf("attempts = %d, err = %v; want the message sent again", attempts, err)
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

// A run an earlier process took is reported as any other is, before the first
// ask for a run: what is left of its spool, then its completion, sent again
// while the control plane says it may succeed.
func TestALostRunIsReportedBeforeTheFirstAskForARun(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		plane := newFakeControlPlane()
		var tries, readies atomic.Int64
		plane.complete = func(_ context.Context, completion runnerv1.Completion) runnerv1.Ack {
			readies.Add(int64(plane.readyCount()))
			if tries.Add(1) == 1 {
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "database is locked", Retry: true}
			}
			return plane.record(completion)
		}
		server := serve(plane.Handler())
		t.Cleanup(server.Close)
		daemon := testDaemon(t, server.URL, 2, executorFunc(succeed))
		events, err := OpenEventLog(daemon.dataDirectory, fixtureRun)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(events.Append(runnerv1.RunEvent{Type: "step.started"}), events.Close()); err != nil {
			t.Fatal(err)
		}
		reported := make(chan error, 1)
		daemon.recover = func(ctx context.Context, report func(context.Context, runnerv1.Completion) error) {
			reported <- report(ctx, runnerv1.Completion{RunID: fixtureRun, State: "cancelled", Error: "lost"})
		}
		run(t, daemon)
		waitDone(t, plane)
		if err := <-reported; err != nil {
			t.Fatal(err)
		}
		if got := plane.completion(fixtureRun); got.State != "cancelled" || got.Error != "lost" || tries.Load() != 2 {
			t.Fatalf("completion = %+v after %d tries", got, tries.Load())
		}
		if readies.Load() != 0 {
			t.Fatal("a slot asked for a run before the lost one was reported")
		}
		if ack, err := os.ReadFile(spoolPath(daemon.dataDirectory, fixtureRun) + ".ack"); err != nil || !strings.Contains(string(ack), `"cursor":1`) {
			t.Fatalf("the spool's cursor = %q, err = %v; want its event sent", ack, err)
		}
		waitFor(t, func() bool { return plane.readyCount() >= 2 })
	})
}

// A control plane that says the run is not active has nothing more to learn
// of it. One that could not be told is told on the next start.
func TestALostRunCountsAsReportedOnlyWhenTheControlPlaneAnswered(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(*fakeControlPlane)
		failed  bool
	}{
		"not active": {func(plane *fakeControlPlane) {
			plane.complete = func(_ context.Context, completion runnerv1.Completion) runnerv1.Ack {
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "run is not active"}
			}
		}, false},
		"out of reach":   {func(plane *fakeControlPlane) { plane.goDown() }, true},
		"token rejected": {func(plane *fakeControlPlane) { plane.reject(true) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			plane := newFakeControlPlane()
			test.prepare(plane)
			server := h2cServer(plane.Handler())
			t.Cleanup(server.Close)
			daemon := testDaemon(t, server.URL, 1, executorFunc(succeed))
			daemon.retryTimeout = 50 * time.Millisecond
			reported := make(chan error, 1)
			daemon.recover = func(ctx context.Context, report func(context.Context, runnerv1.Completion) error) {
				reported <- report(ctx, runnerv1.Completion{RunID: fixtureRun, State: "cancelled"})
			}
			run(t, daemon)
			if err := <-reported; (err != nil) != test.failed {
				t.Fatalf("report returned %v, want an error: %t", err, test.failed)
			}
		})
	}
}
