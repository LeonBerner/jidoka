package controlplane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/metrics/prometheus"
	"github.com/LeonBerner/jidoka/internal/traces"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

func scrapeRegistry(t *testing.T, registry *prometheus.Registry) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	prometheus.Handler(registry, "").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return recorder.Body.String()
}

func hasAll(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(body, line) {
			t.Errorf("no %q in:\n%s", line, body)
		}
	}
}

// The GitHub forge goes through gh, here fakegh: one call it answers and one
// it fails.
func TestAForgeCallIsTimedByTheForgesKindTheOperationAndTheOutcome(t *testing.T) {
	f := metricsFixture(t)
	repo := forge.RepoRef{Host: forge.GitHubHost, Owner: "owner", Name: "repo"}
	github, err := f.server.state().forges.For(repo)
	if err != nil {
		t.Fatal(err)
	}
	f.github.SetIssue(7, "Title", "Body")
	if _, err := github.Issue(t.Context(), repo, 7); err != nil {
		t.Fatal(err)
	}
	f.github.Fail("gh: Bad Gateway (HTTP 502)")
	if _, err := github.Issue(t.Context(), repo, 7); err == nil {
		t.Fatal("the failed call succeeded")
	}
	body := scraped(t, f.server)
	hasAll(t, body,
		`jidoka_forge_call_seconds_count{service="github",operation="issue",outcome="ok"} 1`,
		`jidoka_forge_call_seconds_count{service="github",operation="issue",outcome="transient"} 1`,
	)
	if strings.Contains(body, "owner") || strings.Contains(body, "github.com") {
		t.Errorf("a forge call's labels name the repository or the host:\n%s", body)
	}
}

// A Forgejo is named by its kind and never by the host config.yaml gives it,
// and a reload measures the forges it makes too.
func TestAForgeIsNamedByItsKindAndNeverItsHost(t *testing.T) {
	f := metricsFixture(t)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(down.Close)
	forges := f.server.calls.measureForges(newForges(nil, []config.Forge{{Host: "git.example.test", Kind: config.ForgeKindForgejo, APIURL: down.URL, Token: "t"}}))
	repo := forge.RepoRef{Host: "git.example.test", Owner: "team", Name: "app"}
	if _, err := forges["git.example.test"].Issue(t.Context(), repo, 3); err == nil {
		t.Fatal("a missing issue was found")
	}
	body := scraped(t, f.server)
	hasAll(t, body, `jidoka_forge_call_seconds_count{service="forgejo",operation="issue",outcome="not_found"} 1`)
	if strings.Contains(body, "example") || strings.Contains(body, "team") {
		t.Errorf("a forge call's labels name the host or the repository:\n%s", body)
	}
}

// downTracker answers States and fails everything else.
type downTracker struct{}

var errTrackerDown = errors.New("tracker down")

func (downTracker) Name() string           { return "linear" }
func (downTracker) Scope() string          { return "" }
func (downTracker) Unrouted(string) string { return "" }
func (downTracker) Assignments(context.Context, time.Time) ([]tracker.Assignment, error) {
	return nil, errTrackerDown
}
func (downTracker) Start(context.Context, string, string) error { return errTrackerDown }
func (downTracker) Replies(context.Context, time.Time, time.Time) ([]tracker.Reply, error) {
	return nil, errTrackerDown
}
func (downTracker) Return(context.Context, string, string, string) error  { return errTrackerDown }
func (downTracker) Review(context.Context, string, string, string) error  { return errTrackerDown }
func (downTracker) Comment(context.Context, string, string, string) error { return errTrackerDown }
func (downTracker) Fail(context.Context, string, string, string) error    { return errTrackerDown }
func (downTracker) Finish(context.Context, string, string) error          { return errTrackerDown }
func (downTracker) States(context.Context, []string) (map[string]tracker.IssueState, error) {
	return map[string]tracker.IssueState{}, nil
}

func TestATrackerCallIsTimedByTheTrackerTheOperationAndTheOutcome(t *testing.T) {
	registry := prometheus.New()
	measured := newCalls(registry).measureTracker(downTracker{})
	if _, err := measured.States(t.Context(), []string{"ENG-1"}); err != nil {
		t.Fatal(err)
	}
	if err := measured.Comment(t.Context(), "ENG-1", "text", "key"); !errors.Is(err, errTrackerDown) {
		t.Fatalf("Comment: %v, want the tracker's error unchanged", err)
	}
	body := scrapeRegistry(t, registry)
	hasAll(t, body,
		`jidoka_tracker_call_seconds_count{service="linear",operation="states",outcome="ok"} 1`,
		`jidoka_tracker_call_seconds_count{service="linear",operation="comment",outcome="error"} 1`,
	)
	if strings.Contains(body, "ENG-1") {
		t.Errorf("a tracker call's labels name the issue:\n%s", body)
	}
}

type fakeExporter struct{ err error }

func (e fakeExporter) Export(context.Context, []traces.Span) error { return e.err }

func TestACollectorCallIsTimedByItsOutcome(t *testing.T) {
	registry := prometheus.New()
	calls := newCalls(registry)
	if err := calls.measureExporter(fakeExporter{}).Export(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	refused := calls.measureExporter(fakeExporter{err: traces.ErrPermanent})
	if err := refused.Export(t.Context(), nil); !errors.Is(err, traces.ErrPermanent) {
		t.Fatalf("Export: %v", err)
	}
	hasAll(t, scrapeRegistry(t, registry),
		`jidoka_collector_call_seconds_count{service="otlp",operation="export",outcome="ok"} 1`,
		`jidoka_collector_call_seconds_count{service="otlp",operation="export",outcome="permanent"} 1`,
	)
	if calls.measureExporter(nil) != nil {
		t.Error("no exporter was measured into one")
	}
}

func TestACallsOutcomeComesFromHowItFailed(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []struct {
		ctx  context.Context
		err  error
		want string
	}{
		{t.Context(), nil, outcomeOK},
		{cancelled, errors.New("stopped"), outcomeCanceled},
		{t.Context(), forge.Classify(forge.RateLimited, errors.New("slow down")), outcomeRateLimited},
		{t.Context(), forge.Classify(forge.Conflict, errors.New("moved")), outcomeConflict},
		{t.Context(), forge.Classify(forge.Permanent, errors.New("no")), outcomePermanent},
		{t.Context(), context.DeadlineExceeded, outcomeTransient},
		{t.Context(), errors.New("?"), outcomeError},
	} {
		if got := outcome(c.ctx, c.err); got != c.want {
			t.Errorf("outcome(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
