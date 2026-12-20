package engine

import (
	"sync"
	"testing"
	"time"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/metrics"
)

// recorded is a Meter that keeps what the engine records, by metric name.
type recorded struct {
	mu       sync.Mutex
	counts   map[string]int
	observed map[string][]float64
}

func (r *recorded) Counter(name, _ string) metrics.Counter {
	metrics.MustCheck(name, true, nil)
	return counted{r, name}
}

func (r *recorded) Histogram(name, _ string, _ []float64) metrics.Histogram {
	metrics.MustCheck(name, false, nil)
	return observed{r, name}
}

func (r *recorded) Gauge(name, _ string, labels ...string) metrics.Gauge {
	metrics.MustCheck(name, false, labels)
	return metrics.Discard.Gauge(name, "", labels...)
}

type counted struct {
	r    *recorded
	name string
}

func (c counted) Inc() {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	c.r.counts[c.name]++
}

type observed struct {
	r    *recorded
	name string
}

func (o observed) Observe(value float64) {
	o.r.mu.Lock()
	defer o.r.mu.Unlock()
	o.r.observed[o.name] = append(o.r.observed[o.name], value)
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
