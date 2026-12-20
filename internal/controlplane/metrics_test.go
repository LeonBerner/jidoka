package controlplane

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func metricsConfig(token string) config.Config {
	cfg := testConfig()
	cfg.Telemetry.MetricsListen = "127.0.0.1:0"
	cfg.Telemetry.MetricsToken = token
	return cfg
}

// written is what the server's metrics registry would answer a scrape with.
func written(t *testing.T, s *Server) string {
	t.Helper()
	var out strings.Builder
	if _, err := s.metrics.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// serving runs Serve until the test ends, and returns the addresses of its
// listener and of its metrics listener, empty when it opened none.
func serving(t *testing.T, s *Server, role Role) (main, metrics string, log *lockedLog) {
	t.Helper()
	log = &lockedLog{}
	s.log = log
	scraped := make(chan string, 1)
	s.metricsListening = func(addr net.Addr) { scraped <- addr.String() }
	listening := make(chan string, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, role, func(addr net.Addr) { listening <- addr.String() }) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	select {
	case main = <-listening:
	case err := <-done:
		t.Fatalf("Serve: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not listen")
	}
	select {
	case metrics = <-scraped:
	default:
	}
	return main, metrics, log
}

type lockedLog struct {
	mu  sync.Mutex
	out strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out.String()
}

func get(t *testing.T, url, token string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "localhost"
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

func TestNoMetricsListenerOpensUnlessAnAddressIsSet(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	server, err := New(testConfig(), openTestStores(t), testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if server.metrics != nil {
		t.Fatal("a registry was made with metrics off")
	}
	main, metrics, _ := serving(t, server, RoleAll)
	if metrics != "" {
		t.Fatalf("a metrics listener opened on %s", metrics)
	}
	if status, body := get(t, "http://"+main+"/metrics", ""); status == http.StatusOK || strings.Contains(body, "jidoka_") {
		t.Errorf("/metrics on the main listener answered %d: %s", status, body)
	}
}

func TestTheMetricsListenerServesMetricsAndTheMainOneNever(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	server, err := New(metricsConfig("s3cret"), openTestStores(t), testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	main, metrics, log := serving(t, server, RoleAll)
	if metrics == "" {
		t.Fatal("no metrics listener opened")
	}
	if status, _ := get(t, "http://"+metrics+"/metrics", ""); status != http.StatusUnauthorized {
		t.Errorf("a scrape without the token got %d, want 401", status)
	}
	if status, _ := get(t, "http://"+metrics+"/metrics", "wrong"); status != http.StatusUnauthorized {
		t.Errorf("a scrape with the wrong token got %d, want 401", status)
	}
	status, body := get(t, "http://"+metrics+"/metrics", "s3cret")
	if status != http.StatusOK || !strings.Contains(body, "jidoka_run_claim_seconds_count 0") {
		t.Errorf("a scrape with the token got %d: %s", status, body)
	}
	if status, _ := get(t, "http://"+metrics+"/healthz", "s3cret"); status != http.StatusNotFound {
		t.Errorf("/healthz on the metrics listener got %d, want 404", status)
	}
	if status, body := get(t, "http://"+main+"/metrics", "s3cret"); status == http.StatusOK || strings.Contains(body, "jidoka_") {
		t.Errorf("/metrics on the main listener answered %d: %s", status, body)
	}
	if strings.Contains(log.String(), config.MetricsTokenEnv) {
		t.Errorf("warned about a missing token that is set:\n%s", log)
	}
}

func TestStartWarnsWhenMetricsNeedNoToken(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	server, err := New(metricsConfig(""), openTestStores(t), testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	_, metrics, log := serving(t, server, RoleAll)
	if !strings.Contains(log.String(), "warning: metrics on "+metrics+" need no token: set "+config.MetricsTokenEnv) {
		t.Errorf("log = %q, want a warning naming %s", log, config.MetricsTokenEnv)
	}
	if status, _ := get(t, "http://"+metrics+"/metrics", ""); status != http.StatusOK {
		t.Errorf("a scrape got %d, want 200", status)
	}
}

func TestTheLeaderReportsTheQueueAndTheFleet(t *testing.T) {
	f := newFixtureWith(t, openTestStores(t), metricsConfig(""))
	f.queueRun(t)
	if body := written(t, f.server); !strings.Contains(body, "jidoka_run_claim_seconds_count 1\n") {
		t.Errorf("the claim was not recorded:\n%s", body)
	}
	waiting, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "T", Body: "Wait", Agent: "default", CreatedBy: "alice", SourceKey: "waiting"})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, waiting.ID)

	if err := f.server.readQueueGauges(t.Context()); err != nil {
		t.Fatal(err)
	}
	body := written(t, f.server)
	for _, want := range []string{
		"jidoka_runs_queued 1\n",
		"jidoka_runs_running 1\n",
		`jidoka_runners_online{isolation="none"} 1` + "\n",
		`jidoka_runners_online{isolation="gvisor"} 0` + "\n",
		"jidoka_runner_slots 1\n",
		"jidoka_runner_slots_used 1\n",
		"jidoka_oldest_queued_run_age_seconds ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in:\n%s", want, body)
		}
	}
}

// With two schedulers on one database, only the one that holds the lease
// reports the queue, and the figures move with the lease.
func TestOnlyTheLeaseHolderReportsTheQueue(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	servers := make([]*Server, 2)
	for i := range servers {
		server, err := New(metricsConfig(""), stores, testFactory(), "v", io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		server.bgWorkers = server.runQueueGauges
		server.gaugeInterval = 20 * time.Millisecond
		server.leaderCfg = leaderConfig{
			holderID:        []string{"cp_one", "cp_two"}[i],
			ttl:             10 * time.Second,
			renewInterval:   100 * time.Millisecond,
			acquireInterval: 50 * time.Millisecond,
			rpcTimeout:      2 * time.Second,
			safetyMargin:    500 * time.Millisecond,
			releaseTimeout:  2 * time.Second,
			drainTimeout:    2 * time.Second,
		}
		servers[i] = server
	}
	reports := func(s *Server) bool { return strings.Contains(written(t, s), "jidoka_runs_queued 0\n") }
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}

	firstCtx, stopFirst := context.WithCancel(t.Context())
	firstDone := make(chan struct{})
	go func() { defer close(firstDone); servers[0].runLeaderSupervisorWithDrain(firstCtx, nil) }()
	waitFor("the first to report the queue", func() bool { return reports(servers[0]) })

	secondCtx, stopSecond := context.WithCancel(t.Context())
	defer stopSecond()
	secondDone := make(chan struct{})
	go func() { defer close(secondDone); servers[1].runLeaderSupervisorWithDrain(secondCtx, nil) }()
	time.Sleep(300 * time.Millisecond)
	if reports(servers[1]) {
		t.Fatal("the second reports the queue while the first holds the lease")
	}

	stopFirst()
	<-firstDone
	if reports(servers[0]) {
		t.Error("the first still reports the queue after it gave up the lease")
	}
	waitFor("the second to report the queue", func() bool { return reports(servers[1]) })
	stopSecond()
	<-secondDone
	if reports(servers[1]) {
		t.Error("the second still reports the queue after it gave up the lease")
	}
}
