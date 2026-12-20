package prometheus

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/metrics"
)

func scrape(t *testing.T, handler http.Handler, authorization string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestTheRegistryWritesTheTextFormat(t *testing.T) {
	registry := New()
	lost := registry.Counter("jidoka_runs_lost_total", "Runs whose runner was lost.")
	claim := registry.Histogram("jidoka_run_claim_seconds", "From queued to claimed.", []float64{1, 0.5, 5})
	online := registry.Gauge("jidoka_runners_online", "Runners online.\nBy isolation.", "isolation")
	registry.Gauge("jidoka_runs_queued", "Runs queued.")
	lost.Inc()
	lost.Inc()
	claim.Observe(0.25)
	claim.Observe(2)
	claim.Observe(60)
	online.Set(metrics.Value{Labels: []string{"none"}, Value: 2}, metrics.Value{Labels: []string{`a"b\`}, Value: 1})

	var out strings.Builder
	if _, err := registry.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	want := `# HELP jidoka_run_claim_seconds From queued to claimed.
# TYPE jidoka_run_claim_seconds histogram
jidoka_run_claim_seconds_bucket{le="0.5"} 1
jidoka_run_claim_seconds_bucket{le="1"} 1
jidoka_run_claim_seconds_bucket{le="5"} 2
jidoka_run_claim_seconds_bucket{le="+Inf"} 3
jidoka_run_claim_seconds_sum 62.25
jidoka_run_claim_seconds_count 3
# HELP jidoka_runners_online Runners online.\nBy isolation.
# TYPE jidoka_runners_online gauge
jidoka_runners_online{isolation="none"} 2
jidoka_runners_online{isolation="a\"b\\"} 1
# HELP jidoka_runs_lost_total Runs whose runner was lost.
# TYPE jidoka_runs_lost_total counter
jidoka_runs_lost_total 2
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}

	online.Clear()
	out.Reset()
	_, _ = registry.WriteTo(&out)
	if strings.Contains(out.String(), "jidoka_runners_online") {
		t.Errorf("a cleared gauge is still written:\n%s", out.String())
	}
}

func TestTheRegistryRefusesALabelJidokaDoesNotAllow(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a gauge labelled by run_id was made")
		}
	}()
	New().Gauge("jidoka_runs_running", "Runs running.", "run_id")
}

func TestAMetricIsMadeOnce(t *testing.T) {
	registry := New()
	registry.Counter("jidoka_runs_lost_total", "help")
	defer func() {
		if recover() == nil {
			t.Error("the same metric was made twice")
		}
	}()
	registry.Counter("jidoka_runs_lost_total", "help")
}

func TestAScrapeWithoutTheTokenGets401(t *testing.T) {
	registry := New()
	registry.Counter("jidoka_runs_lost_total", "help")
	handler := Handler(registry, "s3cret")
	for _, authorization := range []string{"", "Bearer wrong", "s3cret", "Bearer s3cret2", "Basic s3cret"} {
		if got := scrape(t, handler, authorization); got.Code != http.StatusUnauthorized || strings.Contains(got.Body.String(), "jidoka_") {
			t.Errorf("Authorization %q: %d %q, want 401 and no metrics", authorization, got.Code, got.Body.String())
		}
	}
	got := scrape(t, handler, "Bearer s3cret")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "jidoka_runs_lost_total 0") {
		t.Errorf("with the token: %d %q", got.Code, got.Body.String())
	}
	if got.Header().Get("Content-Type") != ContentType {
		t.Errorf("Content-Type = %q", got.Header().Get("Content-Type"))
	}
	if got := scrape(t, Handler(registry, ""), ""); got.Code != http.StatusOK {
		t.Errorf("with no token set: %d, want 200", got.Code)
	}
}

func TestTheHandlerServesOnlyMetrics(t *testing.T) {
	handler := Handler(New(), "")
	for _, path := range []string{"/", "/healthz", "/metrics/", "/api/jidoka.v1.JobService/ListJobs"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /metrics: %d, want 405", recorder.Code)
	}
}

func TestLabelledCountersAndHistogramsWriteASeriesForEachSetOfValues(t *testing.T) {
	registry := New()
	attempts := registry.Counter("jidoka_outbox_attempts_total", "Attempts.", "kind", "outcome")
	calls := registry.Histogram("jidoka_forge_call_seconds", "Calls.", []float64{0.1, 1}, "service", "outcome")
	waits := 3.0
	registry.CounterFunc("jidoka_db_connection_waits_total", "Waits.", func() float64 { return waits })
	registry.GaugeFunc("jidoka_db_connections_open", "Open.", func() float64 { return 2 })
	var out strings.Builder
	_, _ = registry.WriteTo(&out)
	if strings.Contains(out.String(), "jidoka_outbox_attempts_total") || strings.Contains(out.String(), "jidoka_forge_call_seconds") {
		t.Errorf("a labelled metric with no series is written:\n%s", out.String())
	}
	attempts.Inc("trace", "failed")
	attempts.Inc("message", "delivered")
	attempts.Inc("trace", "failed")
	calls.Observe(0.05, "github", "ok")
	calls.Observe(2, "github", "transient")
	waits = 4
	out.Reset()
	_, _ = registry.WriteTo(&out)
	want := `# HELP jidoka_db_connection_waits_total Waits.
# TYPE jidoka_db_connection_waits_total counter
jidoka_db_connection_waits_total 4
# HELP jidoka_db_connections_open Open.
# TYPE jidoka_db_connections_open gauge
jidoka_db_connections_open 2
# HELP jidoka_forge_call_seconds Calls.
# TYPE jidoka_forge_call_seconds histogram
jidoka_forge_call_seconds_bucket{service="github",outcome="ok",le="0.1"} 1
jidoka_forge_call_seconds_bucket{service="github",outcome="ok",le="1"} 1
jidoka_forge_call_seconds_bucket{service="github",outcome="ok",le="+Inf"} 1
jidoka_forge_call_seconds_sum{service="github",outcome="ok"} 0.05
jidoka_forge_call_seconds_count{service="github",outcome="ok"} 1
jidoka_forge_call_seconds_bucket{service="github",outcome="transient",le="0.1"} 0
jidoka_forge_call_seconds_bucket{service="github",outcome="transient",le="1"} 0
jidoka_forge_call_seconds_bucket{service="github",outcome="transient",le="+Inf"} 1
jidoka_forge_call_seconds_sum{service="github",outcome="transient"} 2
jidoka_forge_call_seconds_count{service="github",outcome="transient"} 1
# HELP jidoka_outbox_attempts_total Attempts.
# TYPE jidoka_outbox_attempts_total counter
jidoka_outbox_attempts_total{kind="message",outcome="delivered"} 1
jidoka_outbox_attempts_total{kind="trace",outcome="failed"} 2
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestAValueForEachLabelOrAPanic(t *testing.T) {
	registry := New()
	counter := registry.Counter("jidoka_outbox_attempts_total", "help", "kind", "outcome")
	histogram := registry.Histogram("jidoka_forge_call_seconds", "help", []float64{1}, "service")
	for name, record := range map[string]func(){
		"a counter given one value for two labels": func() { counter.Inc("trace") },
		"a counter given none":                     func() { counter.Inc() },
		"a histogram given two values for one":     func() { histogram.Observe(1, "github", "extra") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s did not panic", name)
				}
			}()
			record()
		}()
	}
}

func TestTheRuntimeIsReportedUnderTheGoClientsNames(t *testing.T) {
	registry := New()
	registry.CollectRuntime()
	var out strings.Builder
	_, _ = registry.WriteTo(&out)
	for _, want := range []string{
		"# TYPE go_goroutines gauge\ngo_goroutines ",
		"go_info{version=\"go",
		"go_memstats_heap_alloc_bytes ",
		"go_threads ",
		"# TYPE process_cpu_seconds_total counter\nprocess_cpu_seconds_total ",
		"process_start_time_seconds ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if name, ok := strings.CutPrefix(line, "# TYPE "); ok {
			name, _, _ = strings.Cut(name, " ")
			if !slices.Contains(registry.Names(), name) {
				t.Errorf("Names leaves out %s, which a scrape writes", name)
			}
		}
	}
	out.Reset()
	if _, _ = New().WriteTo(&out); out.Len() != 0 {
		t.Errorf("a registry that does not collect the runtime reports it:\n%s", out.String())
	}
}

func TestACounterAddsWhatItIsGiven(t *testing.T) {
	registry := New()
	tokens := registry.Counter("jidoka_tokens_total", "Tokens.", "kind")
	tokens.Add(1200, "input")
	tokens.Add(300, "input")
	tokens.Inc("output")
	var out strings.Builder
	_, _ = registry.WriteTo(&out)
	for _, want := range []string{"jidoka_tokens_total{kind=\"input\"} 1500\n", "jidoka_tokens_total{kind=\"output\"} 1\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
}
