package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/metrics"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// recorded is a Meter that keeps what the engine records, by metric name and
// then its label values, as name{value,value}.
type recorded struct {
	mu       sync.Mutex
	counts   map[string]int
	observed map[string][]float64
}

func (r *recorded) Counter(name, _ string, labels ...string) metrics.Counter {
	metrics.MustCheck(name, true, labels)
	return counted{r, name}
}

func (r *recorded) Histogram(name, _ string, _ []float64, labels ...string) metrics.Histogram {
	metrics.MustCheck(name, false, labels)
	return observed{r, name}
}

func (r *recorded) GaugeFunc(name, _ string, _ func() float64) { metrics.MustCheck(name, false, nil) }

func (r *recorded) CounterFunc(name, _ string, _ func() float64) { metrics.MustCheck(name, true, nil) }

func series(name string, labels []string) string {
	if len(labels) == 0 {
		return name
	}
	return name + "{" + strings.Join(labels, ",") + "}"
}

func (r *recorded) Gauge(name, _ string, labels ...string) metrics.Gauge {
	metrics.MustCheck(name, false, labels)
	return metrics.Discard.Gauge(name, "", labels...)
}

type counted struct {
	r    *recorded
	name string
}

func (c counted) Inc(labels ...string) { c.Add(1, labels...) }

func (c counted) Add(n uint64, labels ...string) {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	c.r.counts[series(c.name, labels)] += int(n)
}

type observed struct {
	r    *recorded
	name string
}

func (o observed) Observe(value float64, labels ...string) {
	o.r.mu.Lock()
	defer o.r.mu.Unlock()
	key := series(o.name, labels)
	o.r.observed[key] = append(o.r.observed[key], value)
}

func measuredEngine(t *testing.T) (*Engine, *recorded) {
	t.Helper()
	e := newEngine(t)
	meter := observeWork(e)
	e.measured = measure(meter)
	return e, meter
}

// observeWork has the engine record the work its store commits.
func observeWork(e *Engine) *recorded {
	meter := &recorded{counts: map[string]int{}, observed: map[string][]float64{}}
	e.Store.Observe(measureWork(meter))
	return meter
}

func (r *recorded) wantCounts(t *testing.T, want map[string]int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, n := range want {
		if got := r.counts[key]; got != n {
			t.Errorf("%s = %d, want %d (all: %v)", key, got, n, r.counts)
		}
	}
}

func TestARunThatFailsAStepAndIsRetriedIsCountedOnceForEachReport(t *testing.T) {
	e, meter := measuredEngine(t)
	e.Factory.Pipelines["default"] = retryingPipeline("default", factory.Retry{RunFailed: every(1, 0)})
	newJob(t, e, jobstore.NewJob{})
	started := time.Now()
	input, output := int64(1200), int64(300)
	failed := runnerv1.Completion{State: string(runs.Failed), Error: "exit status 1", Stages: []runnerv1.StageResult{
		{Name: "checkout", State: string(runs.Succeeded), StartedAt: started, DurationMillis: 2000},
		{Name: "work", State: string(runs.Failed), StartedAt: started.Add(2 * time.Second), DurationMillis: 5000, Agents: []runnerv1.Agent{
			{Name: "coder", Harness: "claude", Model: "opus", InputTokens: &input, OutputTokens: &output},
		}},
	}}
	first := assignRun(t, e)
	complete(t, e, first.RunID, failed)
	if err := e.Complete(t.Context(), first.RunID, failed); err == nil {
		t.Fatal("a second report of a run that ended was taken")
	}
	complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{State: string(runs.Succeeded), Stages: []runnerv1.StageResult{
		{Name: "checkout", State: string(runs.Succeeded), StartedAt: started, DurationMillis: 1000},
		{Name: "work", State: string(runs.Succeeded), StartedAt: started, DurationMillis: 3000},
	}})

	meter.wantCounts(t, map[string]int{
		"jidoka_runs_ended_total{default,owner/repo,failed}":    1,
		"jidoka_runs_ended_total{default,owner/repo,succeeded}": 1,
		"jidoka_run_retries_total{default,run_failed}":          1,
		"jidoka_tokens_total{claude,opus,input}":                1200,
		"jidoka_tokens_total{claude,opus,output}":               300,
	})
	if got := len(meter.counts); got != 5 {
		t.Errorf("counted %d series, want 5: %v", got, meter.counts)
	}
	for key, want := range map[string][]float64{
		"jidoka_step_duration_seconds{default,checkout,succeeded}": {2, 1},
		"jidoka_step_duration_seconds{default,work,failed}":        {5},
		"jidoka_step_duration_seconds{default,work,succeeded}":     {3},
	} {
		if got := meter.observed[key]; !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	for _, key := range []string{"jidoka_run_duration_seconds{default,failed}", "jidoka_run_duration_seconds{default,succeeded}"} {
		if got := meter.observed[key]; len(got) != 1 {
			t.Errorf("%s = %v, want one run", key, got)
		}
	}
}

func TestALostRunIsCountedAsARetryOfItsJob(t *testing.T) {
	e, meter := measuredEngine(t)
	now := time.Now()
	e.now = func() time.Time { return now.Add(-LeaseDuration - time.Minute) }
	newJob(t, e, jobstore.NewJob{})
	assignRun(t, e)
	e.now = time.Now
	expireLeases(t, e)
	expireLeases(t, e)
	meter.wantCounts(t, map[string]int{
		"jidoka_runs_ended_total{default,owner/repo,interrupted}": 1,
		"jidoka_run_retries_total{default,runner_lost}":           1,
	})
}

func TestAWaitAtAGateIsObservedWhenItEnds(t *testing.T) {
	e := newEngine(t)
	meter := observeWork(e)
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	e.Store.SetClock(func() time.Time { return now })
	job := newJob(t, e, jobstore.NewJob{})
	waitAtGates(t, e, map[string]jobs.Pause{job.ID: {Step: "approve", Message: "Go?", Timeout: time.Hour}})
	if got := meter.observed["jidoka_gate_wait_seconds{default,timed_out}"]; len(got) != 0 {
		t.Fatalf("a wait that goes on was observed: %v", got)
	}
	now = now.Add(2 * time.Hour)
	advance(t, e, job.ID)
	if got := meter.observed["jidoka_gate_wait_seconds{default,timed_out}"]; !slices.Equal(got, []float64{7200}) {
		t.Fatalf("gate waits = %v, want one of 2h", meter.observed)
	}
}

func TestAFixRunOfPRStewardIsCountedByWhyItWasSent(t *testing.T) {
	e, pull, _ := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	meter := observeWork(e)
	e.StewardRetries = 2
	pull.Checks = []forge.Check{{Name: "Linux checks", State: forge.CheckFail, Link: "https://ci.example.test/99"}}
	checkPRs(t, e)
	checkPRs(t, e)
	meter.wantCounts(t, map[string]int{"jidoka_steward_runs_total{default,failed_check}": 1})
}

func TestPipelinesBeyondTheBoundAreCountedAsOther(t *testing.T) {
	e, meter := measuredEngine(t)
	var names []string
	for i := range 101 {
		name := fmt.Sprintf("pipeline-%03d", i)
		names = append(names, name)
		e.Factory.Pipelines[name] = retryingPipeline(name, factory.Retry{})
	}
	for _, name := range names {
		newJob(t, e, jobstore.NewJob{Agent: name, Title: name})
		complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit status 1"})
	}
	meter.wantCounts(t, map[string]int{
		"jidoka_runs_ended_total{pipeline-000,owner/repo,failed}": 1,
		"jidoka_runs_ended_total{pipeline-099,owner/repo,failed}": 1,
		"jidoka_runs_ended_total{other,owner/repo,failed}":        1,
	})
	if got := len(meter.counts); got != 101 {
		t.Errorf("counted %d series, want 101", got)
	}
}

func TestAClaimRecordsHowLongItsRunWaited(t *testing.T) {
	e, meter := measuredEngine(t)
	queuedAt := time.Now()
	e.now = func() time.Time { return queuedAt }
	newJob(t, e, jobstore.NewJob{})
	e.now = func() time.Time { return queuedAt.Add(90 * time.Second) }
	assignRun(t, e)
	waited := meter.observed["jidoka_run_claim_seconds"]
	if len(waited) != 1 || waited[0] < 89 || waited[0] > 91 {
		t.Fatalf("claim seconds = %v, want one of about 90", waited)
	}
}

func TestALostRunIsCountedByTheProcessThatEndsIt(t *testing.T) {
	e, meter := measuredEngine(t)
	now := time.Now()
	e.now = func() time.Time { return now.Add(-LeaseDuration - time.Minute) }
	newJob(t, e, jobstore.NewJob{})
	assignRun(t, e)
	e.now = time.Now
	expireLeases(t, e)
	if got := meter.counts["jidoka_runs_lost_total"]; got != 1 {
		t.Fatalf("runs lost = %d, want 1", got)
	}
	expireLeases(t, e)
	if got := meter.counts["jidoka_runs_lost_total"]; got != 1 {
		t.Fatalf("runs lost after a second sweep = %d, want still 1", got)
	}
}

func TestEachOutboxAttemptIsCountedByItsKindAndHowItEnded(t *testing.T) {
	e, meter := measuredEngine(t)
	newIssueJob(t, e)
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	failures := []error{errors.New("down"), nil}
	fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		failure := failures[0]
		failures = failures[1:]
		return failure
	}
	deliver(t, e)
	now = now.Add(retryAfter(1))
	deliver(t, e)
	for key, want := range map[string]int{
		"jidoka_outbox_attempts_total{message,failed}":    1,
		"jidoka_outbox_attempts_total{message,delivered}": 1,
	} {
		if got := meter.counts[key]; got != want {
			t.Errorf("%s = %d, want %d (all: %v)", key, got, want, meter.counts)
		}
	}

	e, meter = measuredEngine(t)
	newIssueJob(t, e)
	fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		return forge.Classify(forge.Permanent, errors.New("locked"))
	}
	deliver(t, e)
	if got := meter.counts["jidoka_outbox_attempts_total{message,dropped}"]; got != 1 {
		t.Errorf("dropped = %d, want 1 (all: %v)", got, meter.counts)
	}
}
