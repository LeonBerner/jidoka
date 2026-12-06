// Package insights measures what Jidoka did: the figures the dashboard, the
// ledger and each job's page show. It owns no table. It reads facts about jobs
// from the jobs store and facts about runs from the runs store, each answering
// about its own tables only, and joins them here by job ID. So the jobs and the
// runs can change how they store things without this package knowing.
package insights

import (
	"time"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// Insights measures the jobs and runs in two stores.
type Insights struct {
	jobs *jobstore.Store
	runs *runstore.Store
	now  func() time.Time
}

// New returns the insights of the jobs in jobs and their runs in runs.
func New(jobs *jobstore.Store, runs *runstore.Store) *Insights {
	return &Insights{jobs: jobs, runs: runs, now: time.Now}
}

// SetClock replaces the clock that decides which days are the last days. Tests
// use it.
func (in *Insights) SetClock(now func() time.Time) { in.now = now }
