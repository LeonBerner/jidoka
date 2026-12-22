// Package insights measures what Jidoka did. It owns no table, and joins the
// facts of the jobs store and the runs store by job ID.
package insights

import (
	"time"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

type Insights struct {
	jobs   *jobstore.Store
	runs   *runstore.Store
	scores *scorestore.Store
	now    func() time.Time
}

func New(jobs *jobstore.Store, runs *runstore.Store, scores *scorestore.Store) *Insights {
	return &Insights{jobs: jobs, runs: runs, scores: scores, now: time.Now}
}

func (in *Insights) SetClock(now func() time.Time) { in.now = now }
