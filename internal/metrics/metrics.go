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

// A Meter panics when a name is made twice, or when Check refuses a name or a
// label.
type Meter interface {
	Counter(name, help string, labels ...string) Counter
	Histogram(name, help string, buckets []float64, labels ...string) Histogram
	Gauge(name, help string, labels ...string) Gauge
	// read must be cheap and touch no database.
	GaugeFunc(name, help string, read func() float64)
	CounterFunc(name, help string, read func() float64)
}

type Counter interface {
	Inc(labels ...string)
	Add(n uint64, labels ...string)
}

type Histogram interface {
	Observe(value float64, labels ...string)
}

// Set replaces every value, and Clear ends the report, so a process that lost the lease reports no
// stale figure.
type Gauge interface {
	Set(values ...Value)
	Clear()
}

type Value struct {
	Labels []string
	Value  float64
}

// A label never takes a job ID, run ID, branch, user, URL, error text or text
// that a model wrote. So a metric has few series.
var allowed = []string{
	"isolation",
	"method",
	"code",
	"kind",
	"outcome",
	"service",
	"operation",
	"reason",
	"pipeline",
	"step",
	"harness",
	"model",
	// Only a counter carries repository. A histogram for each repository would make
	// too many series.
	"repository",
}

var counterOnly = []string{"repository"}

var namePattern = regexp.MustCompile(`^jidoka_[a-z][a-z0-9_]*[a-z0-9]$`)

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

func MustCheck(name string, counter bool, labels []string) {
	if err := Check(name, counter, labels); err != nil {
		panic(err)
	}
}
