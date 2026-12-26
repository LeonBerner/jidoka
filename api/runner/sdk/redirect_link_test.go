package sdk

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestARunnerWhoseStreamIsRedirectedDoesNotChangeToTheLongPoll(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	answers, streams, redirected := plane.Handler(), atomic.Int32{}, atomic.Bool{}
	redirected.Store(true)
	server := h2cServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirected.Load() && strings.HasSuffix(r.URL.Path, runnerv1.ConnectProcedure) {
			streams.Add(1)
			http.Redirect(w, r, "https://other.example/private-page", http.StatusTemporaryRedirect)
			return
		}
		answers.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	log := logged(t, server, 1, executorFunc(succeed))
	waitFor(t, func() bool { return streams.Load() > 2 })
	redirected.Store(false)
	waitDone(t, plane)
	if said := log.String(); strings.Contains(said, "long poll") || !strings.Contains(said, "over a stream\n") {
		t.Fatalf("log:\n%s", said)
	}
}

func TestTheRunnerSaysWhyItStopsAtARedirect(t *testing.T) {
	for location, want := range map[string]string{
		"/private-page":             "it redirects to another page on the same host",
		"http://[private-broken":    "it redirects to an address that is not valid",
		"//other.example/private-a": "it redirects to http://other.example,",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusPermanentRedirect)
		}))
		_, err := RefreshToken(t.Context(), server.URL, "runner-token", fixtureRun)
		server.Close()
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private") {
			t.Errorf("with the location %q, the error is %v, want %q and no path", location, err, want)
		}
	}
}
