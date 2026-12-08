package agentrunner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const secondRun = "run_0123456789abcdef01234568"

// logged runs a daemon with a log against a control plane served by server.
func logged(t *testing.T, server *httptest.Server, slots int, executor Executor) *lockedBuffer {
	t.Helper()
	log := &lockedBuffer{}
	daemon := testDaemon(t, server.URL, slots, executor)
	daemon.log = log
	run(t, daemon)
	return log
}

func TestDaemonConnectsOverAStream(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := h2cServer(plane.Handler())
	t.Cleanup(server.Close)
	log := logged(t, server, 1, executorFunc(succeed))
	waitDone(t, plane)
	if !strings.Contains(log.String(), "jidoka: connected to the control plane at "+server.URL+" over a stream\n") || strings.Contains(log.String(), "long poll") {
		t.Fatalf("log:\n%s", log.String())
	}
	if plane.streamCount() != 1 {
		t.Fatalf("opened %d streams, want one", plane.streamCount())
	}
}

// A control plane that answers, but not over a stream, as one behind a proxy
// that speaks only HTTP/1.1, is reached by long poll, and the daemon says so
// once.
func TestDaemonFallsBackToTheLongPollWhereAStreamCannotReach(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun, secondRun)
	server := httptest.NewServer(plane.Handler())
	t.Cleanup(server.Close)
	log := logged(t, server, 2, executorFunc(succeed))
	waitDone(t, plane)
	waitDone(t, plane)
	if got := strings.Count(log.String(), "asking it for runs by long poll instead"); got != 1 {
		t.Fatalf("logged the fallback %d times, want once; log:\n%s", got, log.String())
	}
	if strings.Contains(log.String(), "over a stream\n") {
		t.Fatalf("log:\n%s", log.String())
	}
}

// When a stream breaks, as when the control plane restarts, the daemon opens
// another, and each slot that was waiting for a run asks again on it.
func TestDaemonOpensAnotherStreamAndAsksAgainWhenOneBreaks(t *testing.T) {
	plane := newFakeControlPlane()
	server := h2cServer(plane.Handler())
	t.Cleanup(server.Close)
	log := logged(t, server, 2, executorFunc(succeed))
	readies := func(want int) func() bool {
		return func() bool {
			_, _, got := plane.seen()
			return got == want
		}
	}
	waitFor(t, readies(2))
	plane.drop()
	waitFor(t, func() bool { return plane.streamCount() == 2 })
	waitFor(t, readies(4))
	plane.push(runnerv1.RunRequest{RunID: fixtureRun, Pipeline: "default"}, runnerv1.RunRequest{RunID: secondRun, Pipeline: "default"})
	waitDone(t, plane)
	waitDone(t, plane)
	if got := strings.Count(log.String(), "over a stream\n"); got != 2 {
		t.Fatalf("connected %d times, want twice; log:\n%s", got, log.String())
	}
	if !strings.Contains(log.String(), "jidoka: the stream to the control plane at "+server.URL+" ended") {
		t.Fatalf("the broken stream was not logged:\n%s", log.String())
	}
}

// Once a stream has worked, the control plane holds streams, so a daemon whose
// stream breaks keeps trying a stream and never falls back.
func TestDaemonThatStreamedKeepsTryingAStream(t *testing.T) {
	plane := newFakeControlPlane()
	server := h2cServer(plane.Handler())
	t.Cleanup(server.Close)
	log := logged(t, server, 1, executorFunc(succeed))
	waitFor(t, func() bool { return plane.streamCount() == 1 })
	plane.refuseStreams(true)
	plane.drop()
	time.Sleep(50 * time.Millisecond)
	plane.refuseStreams(false)
	plane.push(runnerv1.RunRequest{RunID: fixtureRun, Pipeline: "default"})
	waitDone(t, plane)
	if strings.Contains(log.String(), "long poll") || plane.streamCount() != 2 {
		t.Fatalf("streams = %d, log:\n%s", plane.streamCount(), log.String())
	}
}

// The control plane stops a run on the stream as soon as its job is
// cancelled, without waiting for a heartbeat.
func TestDaemonStopsTheRunWhenTheStreamSaysCancel(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := h2cServer(plane.Handler())
	t.Cleanup(server.Close)
	started := make(chan struct{})
	daemon := testDaemon(t, server.URL, 1, executorFunc(func(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
		close(started)
		return untilCancelled(ctx, request)
	}))
	daemon.heartbeatInterval = time.Hour
	run(t, daemon)
	<-started
	plane.cancelRun(fixtureRun)
	waitDone(t, plane)
	if got := plane.completion(fixtureRun).State; got != "cancelled" {
		t.Fatalf("state = %s", got)
	}
}
