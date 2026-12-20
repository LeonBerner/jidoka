// Package metrics is the port through which modules record figures for an
// operator to scrape. Modules hold a Meter and never import a metrics library,
// so another adapter, such as OTLP push, can stand in for the Prometheus one.
package metrics

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Meter makes the metrics a module records. A name is made once in a process.
// To make it again is a mistake in the code and panics. A name or a label that
// Check refuses also panics.
type Meter interface {
	// Counter makes a count that only grows, with a count for each set of
	// label values. Its name ends in _total.
	Counter(name, help string, labels ...string) Counter
	// Histogram makes a distribution of observations, counted into buckets
	// by their upper bounds, with one for each set of label values.
	Histogram(name, help string, buckets []float64, labels ...string) Histogram
	// Gauge makes a figure that one place sets whole, with a value for each
	// set of label values.
	Gauge(name, help string, labels ...string) Gauge
	// GaugeFunc makes a figure that read gives at each scrape. read must be
	// cheap and touch no database: a scrape must not load anything.
	GaugeFunc(name, help string, read func() float64)
	// CounterFunc makes a count that only grows, which read gives at each
	// scrape, such as a total another library keeps. Its name ends in _total.
	CounterFunc(name, help string, read func() float64)
}

// Counter counts. Inc and Add take a value for each of the counter's labels,
// in the order it names them. Any other number of values panics.
type Counter interface {
	Inc(labels ...string)
	// Add adds n, such as the tokens of one agent.
	Add(n uint64, labels ...string)
}

// Histogram observes. Observe takes a value for each of its labels, as
// Counter.Inc does.
type Histogram interface {
	Observe(value float64, labels ...string)
}

type Gauge interface {
	// Set replaces every value the gauge had with these.
	Set(values ...Value)
	// Clear removes every value, so the gauge is not reported until the next
	// Set: a process that stops knowing a figure stops reporting it.
	Clear()
}

// Value is one value of a gauge, with its label values in the order the gauge
// names its labels.
type Value struct {
	Labels []string
	Value  float64
}

// allowed is every label a metric may carry. Each takes a few values that
// Jidoka's code fixes, or that a Bound caps. A label never takes a job ID, run
// ID, branch, user, URL, error text or text a model wrote, so a metric's series
// stay few.
var allowed = []string{
	// isolation is a runner's isolation level, as runnerv1.Isolation names it.
	"isolation",
	// method is a procedure of the API contract or the runner protocol, such
	// as jidoka.v1.JobService/ListJobs. Only a procedure the contract has gets
	// one: an unknown path is refused before it is measured.
	"method",
	// code is a Connect code, such as ok or not_found.
	"code",
	// kind is a kind the code names: an outbox row's (jobstore.Deliver*), a
	// stream's (watch or runner) or a token's (input or output).
	"kind",
	// outcome is how a call or an attempt ended, from a list its metric fixes.
	"outcome",
	// service is the adapter a call went through: a forge's kind, a
	// tracker's Name, or a collector's protocol. Never a host or a URL.
	"service",
	// operation is the method of a port the call made, such as find_pr,
	// named in the code that wraps the port. Never a path.
	"operation",
	// reason is why something happened, from a list its metric fixes, such
	// as why a run was retried.
	"reason",
	// pipeline and step are a pipeline's and a step's names, from the
	// factory files. A Bound caps them, as an operator writes them.
	"pipeline",
	"step",
	// harness and model are what ran an agent, as a runner reports them. A
	// Bound caps them.
	"harness",
	"model",
	// repository is a job's repository, as owner/name or host/owner/name. A
	// Bound caps it, and only a counter carries it: a histogram's buckets
	// for each repository would be too many series.
	"repository",
}

// counterOnly are the labels only a counter may carry.
var counterOnly = []string{"repository"}

var namePattern = regexp.MustCompile(`^jidoka_[a-z][a-z0-9_]*[a-z0-9]$`)

// Check says what is wrong with a metric's name or labels. A name must start
// with jidoka_, and a counter's name must end in _total. Each label must be one
// that allowed holds, once.
func Check(name string, counter bool, labels []string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("metric %q: a name is jidoka_ and lower-case words joined by _", name)
	}
	if counter != strings.HasSuffix(name, "_total") {
		return fmt.Errorf("metric %q: a counter's name, and only a counter's, ends in _total", name)
	}
	for i, label := range labels {
		if !slices.Contains(allowed, label) {
			return fmt.Errorf("metric %q: label %q is not one of %v", name, label, allowed)
		}
		if slices.Contains(labels[:i], label) {
			return fmt.Errorf("metric %q: label %q twice", name, label)
		}
		if !counter && slices.Contains(counterOnly, label) {
			return fmt.Errorf("metric %q: only a counter may carry label %q", name, label)
		}
	}
	return nil
}

// Discard records nothing. It is the Meter of a process that serves no
// metrics.
var Discard Meter = discard{}

type discard struct{}

func (discard) Counter(name, help string, labels ...string) Counter {
	MustCheck(name, true, labels)
	return nothing{}
}

func (discard) Histogram(name, help string, buckets []float64, labels ...string) Histogram {
	MustCheck(name, false, labels)
	return nothing{}
}

func (discard) Gauge(name, help string, labels ...string) Gauge {
	MustCheck(name, false, labels)
	return nothing{}
}

func (discard) GaugeFunc(name, help string, read func() float64) { MustCheck(name, false, nil) }

func (discard) CounterFunc(name, help string, read func() float64) { MustCheck(name, true, nil) }

type nothing struct{}

func (nothing) Inc(...string)              {}
func (nothing) Add(uint64, ...string)      {}
func (nothing) Observe(float64, ...string) {}
func (nothing) Set(...Value)               {}
func (nothing) Clear()                     {}

// MustCheck panics with what Check finds. Every adapter calls it as it makes a
// metric.
func MustCheck(name string, counter bool, labels []string) {
	if err := Check(name, counter, labels); err != nil {
		panic(err)
	}
}
