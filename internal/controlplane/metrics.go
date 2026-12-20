package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fleet"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/metrics"
	"github.com/LeonBerner/jidoka/internal/metrics/prometheus"
)

// defaultGaugeInterval is how often the leader reads the queue and the fleet
// for its gauges. A scrape reads what the last look found, so no number of
// scrapes can load the database.
const defaultGaugeInterval = 15 * time.Second

// newMeter is the registry the metrics listener serves, and nil with the
// meter that discards when telemetry.metrics_listen is empty.
func newMeter(telemetry config.Telemetry) (*prometheus.Registry, metrics.Meter) {
	if telemetry.MetricsListen == "" {
		return nil, metrics.Discard
	}
	registry := prometheus.New()
	registry.CollectRuntime()
	return registry, registry
}

// queueGauges are the figures about the whole database: only the leader
// reports them, or every scheduler replica would count them again.
type queueGauges struct {
	queued, running, oldest, online, slots, used metrics.Gauge
	undelivered, oldestDue                       metrics.Gauge
}

func newQueueGauges(meter metrics.Meter) queueGauges {
	return queueGauges{
		queued:  meter.Gauge("jidoka_runs_queued", "Runs waiting for a runner. Reported by the leader."),
		running: meter.Gauge("jidoka_runs_running", "Runs a runner holds. Reported by the leader."),
		oldest: meter.Gauge("jidoka_oldest_queued_run_age_seconds",
			"Seconds the oldest queued run has waited, 0 when none waits. Reported by the leader."),
		online: meter.Gauge("jidoka_runners_online",
			"Runners that made contact in the last 90 seconds, by their isolation. Reported by the leader.", "isolation"),
		slots: meter.Gauge("jidoka_runner_slots", "Runs the online runners can hold at once. Reported by the leader."),
		used:  meter.Gauge("jidoka_runner_slots_used", "Runs the online runners hold. Reported by the leader."),
		undelivered: meter.Gauge("jidoka_outbox_undelivered",
			"Outbox rows not yet delivered or dropped, by their kind. Reported by the leader.", "kind"),
		oldestDue: meter.Gauge("jidoka_outbox_oldest_due_seconds",
			"Seconds the outbox row of each kind that has waited longest for a worker has been due, 0 when none is due. Reported by the leader.", "kind"),
	}
}

func (g queueGauges) clear() {
	for _, gauge := range []metrics.Gauge{g.queued, g.running, g.oldest, g.online, g.slots, g.used, g.undelivered, g.oldestDue} {
		gauge.Clear()
	}
}

// runQueueGauges reports the queue and the fleet while ctx lasts, which is
// while this process holds the lease, and stops reporting them when it ends.
func (s *Server) runQueueGauges(ctx context.Context) {
	defer s.gauges.clear()
	if s.runs == nil || s.fleet == nil || s.store == nil {
		return
	}
	interval := s.gaugeInterval
	if interval <= 0 {
		interval = defaultGaugeInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.readQueueGauges(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(s.log, "jidoka: read the queue for metrics: %v\n", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// readQueueGauges sets every gauge from one look, or none of them.
func (s *Server) readQueueGauges(ctx context.Context) error {
	queue, err := s.runs.QueueStats(ctx)
	if err != nil {
		return err
	}
	running, err := s.runs.Running(ctx)
	if err != nil {
		return err
	}
	runners, err := s.fleet.Runners(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	backlog, err := s.store.OutboxBacklog(ctx, now)
	if err != nil {
		return err
	}
	online := fleet.Online(runners, now)
	byIsolation := map[runnerv1.Isolation]int{}
	onlineNames := map[string]bool{}
	slots := 0
	for _, runner := range online {
		byIsolation[runner.Isolation]++
		onlineNames[runner.Name] = true
		slots += runner.Slots
	}
	used := 0
	for _, run := range running {
		if onlineNames[run.Runner] {
			used++
		}
	}
	oldest := 0.0
	if queue.Oldest != nil {
		oldest = max(now.Sub(*queue.Oldest), 0).Seconds()
	}
	// Every level is reported, at 0 too, so its series never vanishes.
	var isolations []metrics.Value
	for level := runnerv1.IsolationNone; level <= runnerv1.IsolationMicroVM; level++ {
		isolations = append(isolations, metrics.Value{Labels: []string{level.String()}, Value: float64(byIsolation[level])})
	}
	// Every kind is reported too, at 0 when it has no row.
	undelivered, oldestDue := map[string]float64{}, map[string]float64{}
	for _, kind := range backlog {
		undelivered[kind.Kind] = float64(kind.Undelivered)
		if kind.OldestDue != nil {
			oldestDue[kind.Kind] = max(now.Sub(*kind.OldestDue), 0).Seconds()
		}
	}
	var undeliveredValues, oldestDueValues []metrics.Value
	for _, kind := range jobstore.DeliveryKinds {
		undeliveredValues = append(undeliveredValues, metrics.Value{Labels: []string{kind}, Value: undelivered[kind]})
		oldestDueValues = append(oldestDueValues, metrics.Value{Labels: []string{kind}, Value: oldestDue[kind]})
	}
	if ctx.Err() != nil {
		// The lease is gone, and with it the right to report.
		return ctx.Err()
	}
	s.gauges.queued.Set(metrics.Value{Value: float64(queue.Waiting)})
	s.gauges.running.Set(metrics.Value{Value: float64(len(running))})
	s.gauges.oldest.Set(metrics.Value{Value: oldest})
	s.gauges.online.Set(isolations...)
	s.gauges.slots.Set(metrics.Value{Value: float64(slots)})
	s.gauges.used.Set(metrics.Value{Value: float64(used)})
	s.gauges.undelivered.Set(undeliveredValues...)
	s.gauges.oldestDue.Set(oldestDueValues...)
	return nil
}

// serveMetrics serves GET /metrics on telemetry.metrics_listen, a listener of
// its own, until ctx ends. It returns at once when the address is empty.
func (s *Server) serveMetrics(ctx context.Context, telemetry config.Telemetry, onListening func(net.Addr)) (func() error, error) {
	if telemetry.MetricsListen == "" || s.metrics == nil {
		return func() error { return nil }, nil
	}
	listener, err := net.Listen("tcp", telemetry.MetricsListen)
	if err != nil {
		return nil, fmt.Errorf("listen on %s for metrics: %w", telemetry.MetricsListen, err)
	}
	if onListening != nil {
		onListening(listener.Addr())
	}
	if telemetry.MetricsToken == "" {
		fmt.Fprintf(s.log, "jidoka: warning: metrics on %s need no token: set %s, since anything that reaches the address can read them, agent steps on this machine included\n", listener.Addr(), config.MetricsTokenEnv)
	}
	server := &http.Server{
		Handler:           prometheus.Handler(s.metrics, telemetry.MetricsToken),
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpReadTimeout,
		IdleTimeout:       httpIdleTimeout,
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	stop := func() error {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownTimeout)
		defer cancel()
		err := errors.Join(server.Shutdown(shutdown), <-served)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
	return stop, nil
}
