package sdk

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const secondRun = "run_0123456789abcdef01234568"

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
