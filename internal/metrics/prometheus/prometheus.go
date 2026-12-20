// Package prometheus is the adapter that serves the metrics of the metrics
// port in the Prometheus text format, which Prometheus and most other
// collectors and agents scrape. It writes the format itself: the Prometheus Go
// client would add megabytes to the binary for a page of text.
package prometheus

import (
	"bytes"
	"crypto/subtle"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/LeonBerner/jidoka/internal/metrics"
)

// ContentType is the text exposition format, version 0.0.4.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Registry is a Meter whose metrics WriteTo writes, sorted by name.
type Registry struct {
	mu       sync.Mutex
	families map[string]family
}

type family interface {
	write(w *bytes.Buffer)
}

func New() *Registry { return &Registry{families: map[string]family{}} }

var _ metrics.Meter = (*Registry)(nil)

func (r *Registry) add(name string, made family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.families[name]; ok {
		panic(fmt.Sprintf("metric %q made twice", name))
	}
	r.families[name] = made
}

func (r *Registry) Counter(name, help string) metrics.Counter {
	metrics.MustCheck(name, true, nil)
	made := &counter{header: header(name, help, "counter"), name: name}
	r.add(name, made)
	return made
}

func (r *Registry) Histogram(name, help string, buckets []float64) metrics.Histogram {
	metrics.MustCheck(name, false, nil)
	bounds := slices.Clone(buckets)
	slices.Sort(bounds)
	bounds = slices.Compact(bounds)
	if len(bounds) == 0 || math.IsInf(bounds[len(bounds)-1], 1) || math.IsNaN(bounds[0]) {
		panic(fmt.Sprintf("metric %q: a histogram needs finite buckets", name))
	}
	made := &histogram{header: header(name, help, "histogram"), name: name, bounds: bounds, counts: make([]uint64, len(bounds))}
	r.add(name, made)
	return made
}

func (r *Registry) Gauge(name, help string, labels ...string) metrics.Gauge {
	metrics.MustCheck(name, false, labels)
	made := &gauge{header: header(name, help, "gauge"), name: name, labels: slices.Clone(labels)}
	r.add(name, made)
	return made
}

// WriteTo writes every metric that has a value, in the text format.
func (r *Registry) WriteTo(w io.Writer) (int64, error) {
	r.mu.Lock()
	names := make([]string, 0, len(r.families))
	for name := range r.families {
		names = append(names, name)
	}
	families := make([]family, 0, len(names))
	slices.Sort(names)
	for _, name := range names {
		families = append(families, r.families[name])
	}
	r.mu.Unlock()
	var out bytes.Buffer
	for _, made := range families {
		made.write(&out)
	}
	return out.WriteTo(w)
}

// Handler serves GET /metrics and nothing else. With a token, a request must
// carry it as a bearer token or it gets 401.
func Handler(registry *Registry, token string) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", ContentType)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = registry.WriteTo(w)
	})
}

func header(name, help, kind string) string {
	help = strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(help)
	return "# HELP " + name + " " + help + "\n# TYPE " + name + " " + kind + "\n"
}

func number(value float64) string {
	switch {
	case math.IsInf(value, 1):
		return "+Inf"
	case math.IsInf(value, -1):
		return "-Inf"
	case math.IsNaN(value):
		return "NaN"
	}
	return strconv.FormatFloat(value, 'g', -1, 64)
}

var labelValue = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func labelSet(names, values []string) string {
	if len(names) == 0 {
		return ""
	}
	pairs := make([]string, len(names))
	for i, name := range names {
		value := ""
		if i < len(values) {
			value = values[i]
		}
		pairs[i] = name + `="` + labelValue.Replace(value) + `"`
	}
	return "{" + strings.Join(pairs, ",") + "}"
}

type counter struct {
	header string
	name   string
	mu     sync.Mutex
	count  uint64
}

func (c *counter) Inc() {
	c.mu.Lock()
	c.count++
	c.mu.Unlock()
}

func (c *counter) write(w *bytes.Buffer) {
	c.mu.Lock()
	count := c.count
	c.mu.Unlock()
	w.WriteString(c.header)
	fmt.Fprintf(w, "%s %d\n", c.name, count)
}

type histogram struct {
	header string
	name   string
	bounds []float64
	mu     sync.Mutex
	counts []uint64
	count  uint64
	sum    float64
}

func (h *histogram) Observe(value float64) {
	if math.IsNaN(value) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if i, _ := slices.BinarySearch(h.bounds, value); i < len(h.bounds) {
		h.counts[i]++
	}
	h.count++
	h.sum += value
}

func (h *histogram) write(w *bytes.Buffer) {
	h.mu.Lock()
	counts, count, sum := slices.Clone(h.counts), h.count, h.sum
	h.mu.Unlock()
	w.WriteString(h.header)
	var cumulative uint64
	for i, bound := range h.bounds {
		cumulative += counts[i]
		fmt.Fprintf(w, "%s_bucket{le=\"%s\"} %d\n", h.name, number(bound), cumulative)
	}
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n", h.name, count)
	fmt.Fprintf(w, "%s_sum %s\n", h.name, number(sum))
	fmt.Fprintf(w, "%s_count %d\n", h.name, count)
}

type gauge struct {
	header string
	name   string
	labels []string
	mu     sync.Mutex
	values []metrics.Value
}

func (g *gauge) Set(values ...metrics.Value) {
	copied := make([]metrics.Value, len(values))
	for i, value := range values {
		if len(value.Labels) != len(g.labels) {
			panic(fmt.Sprintf("metric %q: %d label values for labels %v", g.name, len(value.Labels), g.labels))
		}
		copied[i] = metrics.Value{Labels: slices.Clone(value.Labels), Value: value.Value}
	}
	g.mu.Lock()
	g.values = copied
	g.mu.Unlock()
}

func (g *gauge) Clear() { g.Set() }

func (g *gauge) write(w *bytes.Buffer) {
	g.mu.Lock()
	values := g.values
	g.mu.Unlock()
	if len(values) == 0 {
		return
	}
	w.WriteString(g.header)
	for _, value := range values {
		fmt.Fprintf(w, "%s%s %s\n", g.name, labelSet(g.labels, value.Labels), number(value.Value))
	}
}
