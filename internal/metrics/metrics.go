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

// Meter makes the metrics a module records. A name is made once in a process;
// making it again is a mistake in the code and panics, as does a name or a
// label that Check refuses.
type Meter interface {
	// Counter makes a count that only grows. Its name ends in _total.
	Counter(name, help string) Counter
	// Histogram makes a distribution of observations, counted into buckets
	// by their upper bounds.
	Histogram(name, help string, buckets []float64) Histogram
	// Gauge makes a figure that one place sets whole, with a value for each
	// set of label values.
	Gauge(name, help string, labels ...string) Gauge
}

type Counter interface{ Inc() }

type Histogram interface{ Observe(value float64) }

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
// Jidoka's code fixes, never a job ID, run ID, branch, user, error text or
// text a model wrote, so a metric's series stay few.
var allowed = []string{
	// isolation is a runner's isolation level, as runnerv1.Isolation names it.
	"isolation",
}

var namePattern = regexp.MustCompile(`^jidoka_[a-z][a-z0-9_]*[a-z0-9]$`)

// Check says what is wrong with a metric's name or labels: a name must start
// with jidoka_, a counter's must end in _total, and each label must be one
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
	}
	return nil
}

// Discard records nothing. It is the Meter of a process that serves no
// metrics.
var Discard Meter = discard{}

type discard struct{}

func (discard) Counter(name, help string) Counter {
	MustCheck(name, true, nil)
	return nothing{}
}

func (discard) Histogram(name, help string, buckets []float64) Histogram {
	MustCheck(name, false, nil)
	return nothing{}
}

func (discard) Gauge(name, help string, labels ...string) Gauge {
	MustCheck(name, false, labels)
	return nothing{}
}

type nothing struct{}

func (nothing) Inc()            {}
func (nothing) Observe(float64) {}
func (nothing) Set(...Value)    {}
func (nothing) Clear()          {}

// MustCheck panics with what Check finds. Every adapter calls it as it makes a
// metric.
func MustCheck(name string, counter bool, labels []string) {
	if err := Check(name, counter, labels); err != nil {
		panic(err)
	}
}
