package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/metrics"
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

func (c counted) Inc(labels ...string) {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	c.r.counts[series(c.name, labels)]++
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
	meter := &recorded{counts: map[string]int{}, observed: map[string][]float64{}}
	e := newEngine(t)
	e.measured = measure(meter)
	return e, meter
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
