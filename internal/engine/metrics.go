package engine

import (
	"time"

	"github.com/LeonBerner/jidoka/internal/metrics"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// claimBuckets reach from the claim objective in docs/slo.md, 2 s, to the
// hours a run can wait for a free slot.
var claimBuckets = []float64{0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 300, 900, 3600, 4 * 3600}

// measured is what the engine records as it works: the claims it commits and
// the runs whose lease ran out. Each process records only what it did itself.
type measured struct {
	claim metrics.Histogram
	lost  metrics.Counter
}

func measure(meter metrics.Meter) measured {
	if meter == nil {
		meter = metrics.Discard
	}
	return measured{
		claim: meter.Histogram("jidoka_run_claim_seconds",
			"Seconds from a run's queued_at to the commit of a runner's claim of it, waiting for a free slot included.", claimBuckets),
		lost: meter.Counter("jidoka_runs_lost_total",
			"Runs this process ended as lost, because their runner stopped renewing the lease."),
	}
}

func (m measured) claimed(run runstore.Run, now time.Time) {
	if run.QueuedAt == nil {
		return
	}
	m.claim.Observe(max(now.Sub(*run.QueuedAt), 0).Seconds())
}
