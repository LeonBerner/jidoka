package controlplane

import (
	"context"
	"database/sql"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/LeonBerner/jidoka/internal/metrics"
)

var requestBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

var ingestBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

const (
	streamWatch  = "watch"
	streamRunner = "runner"
)

var streamKinds = []string{streamWatch, streamRunner}

const (
	ingestStored  = "stored"
	ingestRefused = "refused"
)

type served struct {
	requests metrics.Histogram
	ingest   metrics.Histogram
	streams  metrics.Gauge
	leader   metrics.Gauge

	mu   sync.Mutex
	open map[string]int
}

func newServed(meter metrics.Meter) *served {
	s := &served{
		requests: meter.Histogram("jidoka_api_request_seconds",
			"Seconds this process took to answer a call of the API or the runner protocol, by the procedure and its Connect code. Streams are counted in jidoka_streams_open instead.",
			requestBuckets, "method", "code"),
		ingest: meter.Histogram("jidoka_run_event_batch_seconds",
			"Seconds from this process taking a batch of a run's events from its runner to having stored it, by whether it was stored or refused.",
			ingestBuckets, "outcome"),
		streams: meter.Gauge("jidoka_streams_open",
			"Streams this process holds open, by their kind: watch for WatchJobs and WatchJob, runner for a runner's stream.", "kind"),
		leader: meter.Gauge("jidoka_leader",
			"1 while this process holds the control-plane lease and runs the leader's work, 0 otherwise."),
		open: map[string]int{},
	}
	s.leader.Set(metrics.Value{Value: 0})
	s.reportStreams()
	return s
}

func (s *served) reportStreams() {
	values := make([]metrics.Value, len(streamKinds))
	for i, kind := range streamKinds {
		values[i] = metrics.Value{Labels: []string{kind}, Value: float64(s.open[kind])}
	}
	s.streams.Set(values...)
}

func (s *served) streamOpened(kind string, by int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open[kind] += by
	s.reportStreams()
}

func (s *served) leading(holds bool) {
	value := 0.0
	if holds {
		value = 1
	}
	s.leader.Set(metrics.Value{Value: value})
}

func (s *Server) counted(kind string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.served.streamOpened(kind, 1)
		defer s.served.streamOpened(kind, -1)
		next.ServeHTTP(w, r)
	})
}

// The name comes from the contract, so a request path cannot add a series.
func procedure(method protoreflect.MethodDescriptor) string {
	return string(method.Parent().FullName()) + "/" + string(method.Name())
}

type callCodeKey struct{}

type callCode struct {
	mu   sync.Mutex
	code string
}

func (c *callCode) set(code string) {
	c.mu.Lock()
	c.code = code
	c.mu.Unlock()
}

func (c *callCode) get() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code
}

func refusedWith(ctx context.Context, status int) {
	if code, ok := ctx.Value(callCodeKey{}).(*callCode); ok {
		code.set(connectCode(status).String())
	}
}

func (s *Server) timed(method string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := &callCode{}
		start := time.Now()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callCodeKey{}, code)))
		ended := code.get()
		if ended == "" {
			ended = connect.CodeUnknown.String()
		}
		s.served.requests.Observe(time.Since(start).Seconds(), method, ended)
	})
}

func callCodes() connect.Option {
	return connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
			response, err := next(ctx, request)
			if code, ok := ctx.Value(callCodeKey{}).(*callCode); ok {
				ended := "ok"
				if err != nil {
					ended = connect.CodeOf(err).String()
				}
				code.set(ended)
			}
			return response, err
		}
	}))
}

func measurePool(meter metrics.Meter, pool *sql.DB) {
	if pool == nil {
		return
	}
	stats := func(read func(sql.DBStats) float64) func() float64 {
		return func() float64 { return read(pool.Stats()) }
	}
	meter.GaugeFunc("jidoka_db_connections_open", "Connections to the database this process has open, in use and idle.",
		stats(func(s sql.DBStats) float64 { return float64(s.OpenConnections) }))
	meter.GaugeFunc("jidoka_db_connections_in_use", "Connections to the database in use by this process.",
		stats(func(s sql.DBStats) float64 { return float64(s.InUse) }))
	meter.GaugeFunc("jidoka_db_connections_idle", "Idle connections to the database this process keeps.",
		stats(func(s sql.DBStats) float64 { return float64(s.Idle) }))
	meter.GaugeFunc("jidoka_db_connections_max", "The most connections to the database this process may open, 0 for no limit.",
		stats(func(s sql.DBStats) float64 { return float64(s.MaxOpenConnections) }))
	meter.CounterFunc("jidoka_db_connection_waits_total", "Times this process waited for a free connection to the database.",
		stats(func(s sql.DBStats) float64 { return float64(s.WaitCount) }))
	meter.CounterFunc("jidoka_db_connection_wait_seconds_total", "Seconds this process waited, in all, for a free connection to the database.",
		stats(func(s sql.DBStats) float64 { return s.WaitDuration.Seconds() }))
}
