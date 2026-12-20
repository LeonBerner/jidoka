package prometheus

import (
	"net/http"
	"net/http/httptest"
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
