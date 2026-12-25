package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const LeaseDuration = 10 * time.Minute

// ExpireLeases ends the runs whose runners were lost.
func (e *Engine) ExpireLeases(ctx context.Context) error {
	expired, err := e.Store.ExpiredRuns(ctx)
	if err != nil {
		return err
	}
	var failures []error
	interrupted := 0
	for _, run := range expired {
		job, err := e.Store.Job(ctx, run.JobID)
		if err != nil {
			failures = append(failures, fmt.Errorf("run %s: %w", run.ID, err))
			continue
		}
		ended := jobs.RunEnded{Retry: e.retryPolicies(e.configForRun(ctx, run).factory, job.Agent)}
		_, _, err = e.Store.ExpireLease(ctx, run.ID, ended)
		switch {
		case errors.Is(err, jobstore.ErrNotActive):
			// The run ended, or its runner renewed the lease, since it was listed.
			continue
		case err != nil:
			failures = append(failures, fmt.Errorf("run %s: %w", run.ID, err))
			continue
		}
		interrupted++
		e.measured.lost.Inc()
		e.changed(job.ID)
	}
	if interrupted > 0 {
		fmt.Fprintf(e.Log, "jidoka: %d runs lost their lease and were interrupted\n", interrupted)
	}
	return errors.Join(failures...)
}
