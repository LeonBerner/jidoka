package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// LeaseDuration is how long a run survives without a heartbeat. It is stored in
// the database, so runs outlive a control plane restart.
const LeaseDuration = 10 * time.Minute

// expireLeases ends each run whose lease ran out as one whose runner was lost.
func (e *Engine) expireLeases(ctx context.Context) error {
	expired, err := e.Runs.Expired(ctx)
	if err != nil {
		return err
	}
	var failures []error
	interrupted := 0
	for _, run := range expired {
		_, _, err := e.Store.ExpireLease(ctx, run.ID, jobs.RunEnded{})
		switch {
		case errors.Is(err, runstore.ErrNotActive):
			// The run ended, or its runner renewed the lease, since it was listed.
			continue
		case err != nil:
			failures = append(failures, fmt.Errorf("run %s: %w", run.ID, err))
			continue
		}
		interrupted++
		e.changed(run.JobID)
	}
	if interrupted > 0 {
		fmt.Fprintf(e.Log, "jidoka: %d runs lost their lease and were interrupted\n", interrupted)
	}
	return errors.Join(failures...)
}
