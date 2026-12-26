package controlplane_test

import (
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

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/runs"
)

var (
	methodLabel   = regexp.MustCompile(`tsune_api_request_seconds_count\{method="([^"]*)"`)
	exampleMetric = regexp.MustCompile(`\b(?:tsune|go|process)_[a-z0-9_]*[a-z0-9]\b`)
)

func listRunners(t *testing.T, by *planetest.Client) error {
	t.Helper()
	_, err := planetest.Call(t, by.Runners.ListRunners, &tsunev1.ListRunnersRequest{})
	return err
}

func TestAnAPICallIsTimedByItsProcedureAndCode(t *testing.T) {
	p := planetest.Start(t, measured())
	if err := listRunners(t, p.Operator); err != nil {
		t.Fatal(err)
	}
	if err := listRunners(t, p.WithToken("wrong")); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a wrong token: %v", err)
	}
	if _, err := planetest.Call(t, p.Operator.Jobs.GetJob, &tsunev1.GetJobRequest{JobId: "job_missing"}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: %v", err)
	}
	if got := p.WithToken("wrong").Post(t, "/api"+runnerv1.RefreshTokenProcedure, map[string]any{}); got.Status != http.StatusUnauthorized {
		t.Fatalf("a runner with a wrong token: %d", got.Status)
	}
	scrapes(t, p,
		`tsune_api_request_seconds_count{method="`+strings.TrimPrefix(runnerv1.RefreshTokenProcedure, "/")+`",code="unauthenticated"} 1`,
		`tsune_api_request_seconds_count{method="tsune.v1.RunnerService/ListRunners",code="ok"} 1`,
		`tsune_api_request_seconds_count{method="tsune.v1.RunnerService/ListRunners",code="unauthenticated"} 1`,
		`tsune_api_request_seconds_count{method="tsune.v1.JobService/GetJob",code="not_found"} 1`,
		`tsune_api_request_seconds_bucket{method="tsune.v1.RunnerService/ListRunners",code="ok",le="+Inf"} 1`,
	)
}

func TestAnUnknownRouteOrMethodAddsNoLabelValue(t *testing.T) {
	p := planetest.Start(t, measured())
	if err := listRunners(t, p.Operator); err != nil {
		t.Fatal(err)
	}
	before := methodLabel.FindAllString(scraped(t, p), -1)
	if len(before) == 0 {
		t.Fatal("no call was timed")
	}
	for _, path := range []string{
		"/api/tsune.v1.RunnerService/NoSuchMethod",
		"/api/tsune.v1.NoSuchService/ListRunners",
		"/api/tsune.v1.RunnerService/ListRunners/owner/repo",
		"/api/owner/repo/issues/7",
		"/api" + runnerv1.ExchangeProcedure + "/extra",
	} {
		if got := p.Operator.Post(t, path, map[string]any{}); got.Status != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, got.Status)
		}
	}
	body := scraped(t, p)
	if after := methodLabel.FindAllString(body, -1); !slices.Equal(after, before) {
		t.Errorf("series before:\n%s\nafter:\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	for _, word := range []string{"NoSuch", "owner", "issues"} {
		if strings.Contains(body, word) {
			t.Errorf("a scrape names %q:\n%s", word, body)
		}
	}
}

func TestAStreamIsCountedWhileItIsOpenAndNotTimed(t *testing.T) {
	p := planetest.Start(t, measured())
	runner := p.NewRunner(t, "runner-1")
	scrapes(t, p, `tsune_streams_open{kind="watch"} 0`, `tsune_streams_open{kind="runner"} 0`)
	watch := planetest.Watch(t, p.Operator.Jobs.WatchJobs, &tsunev1.WatchJobsRequest{})
	stream := runner.Welcomed(t)
	scrapes(t, p, `tsune_streams_open{kind="watch"} 1`, `tsune_streams_open{kind="runner"} 1`)

	if err := p.RunnerWith("runner-1", "wrong").Connect(t, runnerv1.RunnerMessage{Hello: &runner.Hello}).End(); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a runner with a wrong token: %v", err)
	}
	if _, err := planetest.Watch(t, p.WithToken("wrong").Jobs.WatchJobs, &tsunev1.WatchJobsRequest{}).End(); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a watch with a wrong token: %v", err)
	}
	scrapes(t, p, `tsune_streams_open{kind="watch"} 1`, `tsune_streams_open{kind="runner"} 1`)

	watch.Close()
	stream.Close()
	scrapes(t, p, `tsune_streams_open{kind="watch"} 0`, `tsune_streams_open{kind="runner"} 0`)
	if body := scraped(t, p); strings.Contains(body, `method="tsune.v1.JobService/WatchJobs"`) || strings.Contains(body, `method="`+strings.TrimPrefix(runnerv1.ConnectProcedure, "/")+`"`) {
		t.Errorf("a stream was timed as a request:\n%s", body)
	}
}

func TestABatchOfEventsIsTimedByWhetherItWasStored(t *testing.T) {
	p := planetest.Start(t, measured())
	p.StartJob(t, planetest.NewJob("k"))
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stream.Ready()
	run := stream.Receive(soon).Run
	if run == nil {
		t.Fatal("no run")
	}
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	stream.Send(runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: run.RunID, Events: []json.RawMessage{event}}})
	if ack := stream.Receive(soon).Ack; ack == nil || ack.Error != "" {
		t.Fatalf("ack = %+v", ack)
	}
	stream.Send(runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: "run_000000000000000000000000", Events: []json.RawMessage{event}}})
	if ack := stream.Receive(soon).Ack; ack == nil || ack.Error == "" {
		t.Fatalf("ack = %+v, want a refusal", ack)
	}
	scrapes(t, p,
		`tsune_run_event_batch_seconds_count{outcome="stored"} 1`,
		`tsune_run_event_batch_seconds_count{outcome="refused"} 1`,
	)
}

func TestTheLeaderGaugeIsOneOnlyWhileThisProcessLeads(t *testing.T) {
	options := measured()
	options.Clock, options.Intervals.Lease = planetest.NewClock(time.Now().UTC()), 20*time.Millisecond
	p := planetest.Start(t, options)
	scrapes(t, p, "tsune_leader 1\n", "tsune_runs_queued 0\n")
	release := p.TakeLease(t)
	scrapes(t, p, "tsune_leader 0\n")
	for deadline := time.Now().Add(soon); strings.Contains(scraped(t, p), "tsune_runs_queued 0\n"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a control plane that lost the lease still reports the queue")
		}
	}
	release()
	scrapes(t, p, "tsune_leader 1\n", "tsune_runs_queued 0\n")
}

func TestTheOutboxReportsItsBacklogAndEachAttempt(t *testing.T) {
	var calls atomic.Int32
	seen := make(chan struct{})
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			<-seen
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(webhook.Close)
	options := measured()
	options.Config = func(settings *config.Config) {
		withMetrics("")(settings)
		settings.Notify.Webhook = webhook.URL
	}
	p := planetest.Start(t, options)
	p.StartJob(t, planetest.NewJob("fails"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	scrapes(t, p, `tsune_outbox_undelivered{kind="webhook"} 1`, `tsune_outbox_undelivered{kind="trace"} 0`, `tsune_outbox_oldest_due_seconds{kind="webhook"} `)
	close(seen)
	scrapes(t, p,
		`tsune_outbox_attempts_total{kind="webhook",outcome="failed"} 1`,
		`tsune_outbox_attempts_total{kind="webhook",outcome="delivered"} 1`,
		`tsune_outbox_undelivered{kind="webhook"} 0`,
		`tsune_outbox_oldest_due_seconds{kind="webhook"} 0`,
	)
}

func TestEachProcessReportsItsDatabasePoolAndItsRuntime(t *testing.T) {
	scrapes(t, planetest.Start(t, measured()),
		"tsune_db_connections_open ",
		"tsune_db_connections_in_use ",
		"tsune_db_connections_max ",
		"# TYPE tsune_db_connection_waits_total counter\n",
		"tsune_db_connection_wait_seconds_total ",
		"go_goroutines ",
		"go_memstats_heap_alloc_bytes ",
		"process_start_time_seconds ",
		"process_cpu_seconds_total ",
	)
}

func TestTheMonitoringDocListsEveryMetric(t *testing.T) {
	doc, err := os.ReadFile("../../docs/monitoring.md")
	if err != nil {
		t.Fatal(err)
	}
	names := planetest.Start(t, measured()).Server.MetricNames()
	if len(names) < 20 {
		t.Fatalf("only %d metrics were made: %v", len(names), names)
	}
	for _, name := range names {
		if !strings.Contains(string(doc), "`"+name) {
			t.Errorf("docs/monitoring.md does not list %s", name)
		}
	}
}

func TestTheExampleDashboardAndAlertsNameOnlyMetricsTsuneExports(t *testing.T) {
	exported := planetest.Start(t, measured()).Server.MetricNames()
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
				t.Errorf("%s names %s, which Tsune does not export", file, name)
			}
		}
	}
}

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
