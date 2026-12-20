package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"go.yaml.in/yaml/v3"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/metrics/prometheus"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// scraped is what GET /metrics on the metrics listener answers.
func scraped(t *testing.T, s *Server) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	prometheus.Handler(s.metrics, "").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("scrape: %d", recorder.Code)
	}
	return recorder.Body.String()
}

// scrapes waits until a scrape has every one of want.
func scrapes(t *testing.T, s *Server, want ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		body := scraped(t, s)
		missing := ""
		for _, line := range want {
			if !strings.Contains(body, line) {
				missing = line
				break
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %q in:\n%s", missing, body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func metricsFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, openTestStores(t), metricsConfig(""))
}

var methodLabel = regexp.MustCompile(`jidoka_api_request_seconds_count\{method="([^"]*)"`)

func TestAnAPICallIsTimedByItsProcedureAndCode(t *testing.T) {
	f := metricsFixture(t)
	f.listRunners(t, f.token)
	if _, err := f.runnerClient().ListRunners(t.Context(), withToken(connect.NewRequest(&jidokav1.ListRunnersRequest{}), "wrong")); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a wrong token: %v", err)
	}
	if _, err := f.streamClient().GetJob(t.Context(), withToken(connect.NewRequest(&jidokav1.GetJobRequest{JobId: "job_missing"}), f.token)); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v", err)
	}
	if got := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+"/api"+runnerv1.RefreshTokenProcedure, "wrong", map[string]any{}); got.Code != http.StatusUnauthorized {
		t.Fatalf("a runner with a wrong token: %d", got.Code)
	}
	scrapes(t, f.server,
		`jidoka_api_request_seconds_count{method="`+strings.TrimPrefix(runnerv1.RefreshTokenProcedure, "/")+`",code="unauthenticated"} 1`,
		`jidoka_api_request_seconds_count{method="jidoka.v1.RunnerService/ListRunners",code="ok"} 1`,
		`jidoka_api_request_seconds_count{method="jidoka.v1.RunnerService/ListRunners",code="unauthenticated"} 1`,
		`jidoka_api_request_seconds_count{method="jidoka.v1.JobService/GetJob",code="not_found"} 1`,
		`jidoka_api_request_seconds_bucket{method="jidoka.v1.RunnerService/ListRunners",code="ok",le="+Inf"} 1`,
	)
}

func TestAnUnknownRouteOrMethodAddsNoLabelValue(t *testing.T) {
	f := metricsFixture(t)
	f.listRunners(t, f.token)
	before := methodLabel.FindAllString(scraped(t, f.server), -1)
	for _, path := range []string{
		"/api/jidoka.v1.RunnerService/NoSuchMethod",
		"/api/jidoka.v1.NoSuchService/ListRunners",
		"/api/jidoka.v1.RunnerService/ListRunners/owner/repo",
		"/api/owner/repo/issues/7",
		"/api" + runnerv1.ExchangeProcedure + "/extra",
	} {
		if got := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+path, f.token, map[string]any{}); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, got.Code)
		}
	}
	body := scraped(t, f.server)
	if after := methodLabel.FindAllString(body, -1); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("series before:\n%s\nafter:\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	for _, word := range []string{"NoSuch", "owner", "issues"} {
		if strings.Contains(body, word) {
			t.Errorf("a scrape names %q:\n%s", word, body)
		}
	}
}

func TestAStreamIsCountedWhileItIsOpenAndNotTimed(t *testing.T) {
	f := metricsFixture(t)
	scrapes(t, f.server, `jidoka_streams_open{kind="watch"} 0`, `jidoka_streams_open{kind="runner"} 0`)
	watch := f.watchJobs(t)
	stream := f.welcomed(t, f.token, stepsHello)
	scrapes(t, f.server, `jidoka_streams_open{kind="watch"} 1`, `jidoka_streams_open{kind="runner"} 1`)

	// A stream its caller may not open is never counted as open.
	refused := openStream(t, f.http.URL, "wrong", stepsHello)
	if err := refused.end(5 * time.Second); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a runner with a wrong token: %v", err)
	}
	stream2, err := f.streamClient().WatchJobs(t.Context(), withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), "wrong"))
	if err == nil {
		stream2.Receive()
		err = stream2.Err()
		stream2.Close()
	}
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a watch with a wrong token: %v", err)
	}
	scrapes(t, f.server, `jidoka_streams_open{kind="watch"} 1`, `jidoka_streams_open{kind="runner"} 1`)

	watch.cancel()
	_ = stream.stream.CloseRequest()
	_ = stream.stream.CloseResponse()
	scrapes(t, f.server, `jidoka_streams_open{kind="watch"} 0`, `jidoka_streams_open{kind="runner"} 0`)
	if body := scraped(t, f.server); strings.Contains(body, `method="jidoka.v1.JobService/WatchJobs"`) || strings.Contains(body, `method="`+strings.TrimPrefix(runnerv1.ConnectProcedure, "/")+`"`) {
		t.Errorf("a stream was timed as a request:\n%s", body)
	}
}

func TestABatchOfEventsIsTimedByWhetherItWasStored(t *testing.T) {
	f := metricsFixture(t)
	f.queueJob(t, "k")
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	run := stream.receive(5 * time.Second).Run
	if run == nil {
		t.Fatal("no run")
	}
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	stream.send(runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: run.RunID, Events: []json.RawMessage{event}}})
	if ack := stream.receive(5 * time.Second).Ack; ack == nil || ack.Error != "" {
		t.Fatalf("ack = %+v", ack)
	}
	stream.send(runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: "run_000000000000000000000000", Events: []json.RawMessage{event}}})
	if ack := stream.receive(5 * time.Second).Ack; ack == nil || ack.Error == "" {
		t.Fatalf("ack = %+v, want a refusal", ack)
	}
	scrapes(t, f.server,
		`jidoka_run_event_batch_seconds_count{outcome="stored"} 1`,
		`jidoka_run_event_batch_seconds_count{outcome="refused"} 1`,
	)
}

func TestTheLeaderGaugeIsOneOnlyWhileThisProcessLeads(t *testing.T) {
	f := metricsFixture(t)
	scrapes(t, f.server, "jidoka_leader 0\n")
	running := make(chan struct{})
	f.server.bgWorkers = func(ctx context.Context) {
		close(running)
		<-ctx.Done()
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.server.runBackgroundWorkers(ctx) }()
	<-running
	scrapes(t, f.server, "jidoka_leader 1\n")
	stop()
	<-done
	scrapes(t, f.server, "jidoka_leader 0\n")
}

// A webhook that fails once and then takes the notice: the leader reports the
// row as undelivered until it is sent, and both attempts are counted.
func TestTheOutboxReportsItsBacklogAndEachAttempt(t *testing.T) {
	var calls atomic.Int32
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(webhook.Close)
	cfg := metricsConfig("")
	cfg.Notify.Webhook = webhook.URL
	f := newFixtureWith(t, openTestStores(t), cfg)
	run := f.queueRun(t)
	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	if err := f.server.readQueueGauges(t.Context()); err != nil {
		t.Fatal(err)
	}
	scrapes(t, f.server, `jidoka_outbox_undelivered{kind="webhook"} 1`, `jidoka_outbox_undelivered{kind="trace"} 0`, `jidoka_outbox_oldest_due_seconds{kind="webhook"} `)

	for deadline := time.Now().Add(5 * time.Second); calls.Load() < 2; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the webhook was called %d times, want 2", calls.Load())
		}
		_ = f.server.engine.Deliver(t.Context())
	}
	if err := f.server.readQueueGauges(t.Context()); err != nil {
		t.Fatal(err)
	}
	scrapes(t, f.server,
		`jidoka_outbox_attempts_total{kind="webhook",outcome="failed"} 1`,
		`jidoka_outbox_attempts_total{kind="webhook",outcome="delivered"} 1`,
		`jidoka_outbox_undelivered{kind="webhook"} 0`,
		`jidoka_outbox_oldest_due_seconds{kind="webhook"} 0`,
	)
}

func TestEachProcessReportsItsDatabasePoolAndItsRuntime(t *testing.T) {
	f := metricsFixture(t)
	f.listRunners(t, f.token)
	scrapes(t, f.server,
		"jidoka_db_connections_open ",
		"jidoka_db_connections_in_use ",
		"jidoka_db_connections_max ",
		"# TYPE jidoka_db_connection_waits_total counter\n",
		"jidoka_db_connection_wait_seconds_total ",
		"go_goroutines ",
		"go_memstats_heap_alloc_bytes ",
		"process_start_time_seconds ",
		"process_cpu_seconds_total ",
	)
}

func TestTheConfigurationDocListsEveryMetric(t *testing.T) {
	f := metricsFixture(t)
	doc, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	names := f.server.metrics.Names()
	if len(names) < 20 {
		t.Fatalf("only %d metrics were made: %v", len(names), names)
	}
	for _, name := range names {
		if !strings.Contains(string(doc), "`"+name) {
			t.Errorf("docs/configuration.md does not list %s", name)
		}
	}
}

// exampleMetric is a metric's name as a PromQL expression writes it.
var exampleMetric = regexp.MustCompile(`\b(?:jidoka|go|process)_[a-z0-9_]*[a-z0-9]\b`)

func TestTheExampleDashboardAndAlertsNameOnlyMetricsJidokaExports(t *testing.T) {
	f := metricsFixture(t)
	exported := f.server.metrics.Names()
	dashboard, err := os.ReadFile("../../deploy/monitoring/grafana-dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(dashboard) {
		t.Error("the dashboard is not JSON")
	}
	alerts, err := os.ReadFile("../../deploy/monitoring/alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var rules struct {
		Groups []struct {
			Rules []struct {
				Alert, Expr string
			}
		}
	}
	if err := yaml.Unmarshal(alerts, &rules); err != nil || len(rules.Groups) == 0 || len(rules.Groups[0].Rules) < 5 {
		t.Errorf("the alert rules do not parse as rules: %v", err)
	}
	for file, text := range map[string][]byte{"grafana-dashboard.json": dashboard, "alerts.yaml": alerts} {
		named := exampleMetric.FindAllString(string(text), -1)
		if len(named) < 5 {
			t.Errorf("%s names only %v", file, named)
		}
		for _, name := range named {
			if !exports(exported, name) {
				t.Errorf("%s names %s, which Jidoka does not export", file, name)
			}
		}
	}
}

// exports says name is a metric of exported, or a series a histogram of it
// writes.
func exports(exported []string, name string) bool {
	if slices.Contains(exported, name) {
		return true
	}
	for _, suffix := range []string{"_bucket", "_sum", "_count"} {
		if base, ok := strings.CutSuffix(name, suffix); ok && slices.Contains(exported, base) {
			return true
		}
	}
	return false
}
