// Package insights measures what Jidoka did. It owns no table, and joins the
// facts of the jobs store by job ID.
package insights

import (
	"time"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type Insights struct {
	jobs *jobstore.Store
	runs *jobstore.Store
	now  func() time.Time
}

func New(jobs *jobstore.Store, runs *jobstore.Store) *Insights {
	return &Insights{jobs: jobs, runs: runs, now: time.Now}
}

func (in *Insights) SetClock(now func() time.Time) { in.now = now }
