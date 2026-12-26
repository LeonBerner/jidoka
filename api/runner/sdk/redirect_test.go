package sdk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

type otherServer struct {
	address string
	calls   *atomic.Int32
}

func counted(calls *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) })
}

var otherServers = map[string]func(t *testing.T) otherServer{
	"to another port": func(t *testing.T) otherServer {
		calls := &atomic.Int32{}
		server := h2cServer(counted(calls))
		t.Cleanup(server.Close)
		return otherServer{server.URL, calls}
	},
	"to another host": func(t *testing.T) otherServer {
		calls := &atomic.Int32{}
		server := h2cServer(counted(calls))
		t.Cleanup(server.Close)
		return otherServer{strings.Replace(server.URL, "127.0.0.1", "localhost", 1), calls}
	},
	"from http to https": func(t *testing.T) otherServer {
		calls := &atomic.Int32{}
		server := httptest.NewUnstartedServer(counted(calls))
		server.EnableHTTP2 = true
		server.StartTLS()
		t.Cleanup(server.Close)
		before := http.DefaultTransport
		http.DefaultTransport = server.Client().Transport
		t.Cleanup(func() { http.DefaultTransport = before })
		return otherServer{server.URL, calls}
	},
}

func eachRedirect(t *testing.T, test func(t *testing.T, other otherServer, redirects http.Handler)) {
	for where, start := range otherServers {
		for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
			t.Run(where+" with "+http.StatusText(status), func(t *testing.T) {
				other := start(t)
				location := strings.Replace(other.address, "://", "://private-user:private-password@", 1) + "/private-page?state=private-state"
				test(t, other, http.RedirectHandler(location, status))
			})
		}
	}
}

func requireOnlyTheHost(t *testing.T, said string, other otherServer) {
	t.Helper()
	if !strings.Contains(said, "it redirects to "+other.address) {
		t.Errorf("the runner says %q, want it to say that it redirects to %s", said, other.address)
	}
	for _, private := range []string{"private", "runner-token"} {
		if strings.Contains(said, private) {
			t.Errorf("the runner says %q, which shows %q", said, private)
		}
	}
	if calls := other.calls.Load(); calls != 0 {
		t.Errorf("%s got %d calls, want none", other.address, calls)
	}
}

func TestACallOfTheRunnerFollowsNoRedirect(t *testing.T) {
	eachRedirect(t, func(t *testing.T, other otherServer, redirects http.Handler) {
		server := httptest.NewServer(redirects)
		t.Cleanup(server.Close)
		_, err := RefreshToken(t.Context(), server.URL, "runner-token", fixtureRun)
		if err == nil {
			t.Fatal("RefreshToken gave no error")
		}
		requireOnlyTheHost(t, err.Error(), other)
	})
}

func TestTheStreamOfTheRunnerFollowsNoRedirect(t *testing.T) {
	eachRedirect(t, func(t *testing.T, other otherServer, redirects http.Handler) {
		server := h2cServer(redirects)
		t.Cleanup(server.Close)
		reach := newStream(newClient(server.URL, "runner-token"), runnerv1.Hello{}, func(string) {}, &lockedBuffer{}, 1)
		defer reach.shutdown()
		_, err := reach.session(t.Context())
		if err == nil {
			t.Fatal("the stream opened")
		}
		requireOnlyTheHost(t, err.Error(), other)
	})
}

func TestTheRunnerWaitsForItsControlPlaneToStopRedirecting(t *testing.T) {
	eachTransport(t, func(t *testing.T, serve func(http.Handler) *httptest.Server) {
		eachRedirect(t, func(t *testing.T, other otherServer, redirects http.Handler) {
			plane := newFakeControlPlane(fixtureRun)
			answers, redirected := plane.Handler(), atomic.Bool{}
			server := serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if redirected.Load() {
					redirects.ServeHTTP(w, r)
					return
				}
				answers.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			log, started, ends := &lockedBuffer{}, make(chan struct{}, 2), make(chan struct{})
			daemon := testDaemon(t, server.URL, 2, executorFunc(func(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
				started <- struct{}{}
				select {
				case <-ends:
				case <-ctx.Done():
				}
				return succeed(ctx, request)
			}))
			daemon.log = log
			daemon.reconnect.limit = daemon.reconnect.first
			run(t, daemon)
			<-started

			redirected.Store(true)
			close(ends)
			waitFor(t, func() bool {
				plane.drop()
				return strings.Count(log.String(), "asking the control plane for a run:") > 3
			})
			said := log.String()
			redirected.Store(false)

			if id := waitDone(t, plane); id != fixtureRun {
				t.Errorf("the control plane got the end of %q, want that of the run which ended while it redirected", id)
			}
			plane.push(runnerv1.RunRequest{RunID: secondRun, Pipeline: "default"})
			if id := waitDone(t, plane); id != secondRun {
				t.Errorf("the control plane got the end of %q, want that of the next run", id)
			}
			requireOnlyTheHost(t, said, other)
		})
	})
}
