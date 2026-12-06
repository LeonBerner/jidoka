package jobstore

import (
	"context"
	"maps"
	"slices"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// DefaultJobLimit is how many jobs a list returns when no limit is given.
// MaxJobLimit is the largest page size a caller can ask for.
// DefaultBoardDoneLimit is how many finished jobs the Board's Done column shows.
const (
	DefaultJobLimit       = 200
	MaxJobLimit           = 200
	DefaultBoardDoneLimit = 20
	maxListedJobs         = DefaultJobLimit
)

// JobFilter picks the jobs a list shows. An empty field matches all.
type JobFilter struct {
	State string
	// States, when non-empty, matches jobs in any of these states, including
	// "running" and "queued" which distinguish working jobs held by a runner.
	States []string
	Repo   string
	// Source is where the jobs came from, such as web or linear.
	Source string
	// Sort orders results: "" or "created" puts newest created first;
	// "updated" puts most recently updated first.
	Sort string
	// Limit caps one page. Zero uses DefaultJobLimit.
	Limit int
	// Offset skips the first Offset matching jobs.
	Offset int
}

// FilterCounts counts jobs in each UI quick filter within the current repo and source.
type FilterCounts struct {
	Queued      int `json:"queued"`
	Running     int `json:"running"`
	Waiting     int `json:"waiting"`
	Done        int `json:"done"`
	Failed      int `json:"failed"`
	NeedsPerson int `json:"needs_person"`
	Cancelled   int `json:"cancelled"`
}

// JobPage is one page of jobs, with the total matching count and
// whether more jobs follow this page.
type JobPage struct {
	Jobs      []Job        `json:"jobs"`
	Total     int          `json:"total"`
	Limit     int          `json:"limit"`
	Offset    int          `json:"offset"`
	HasMore   bool         `json:"has_more"`
	DoneTotal *int         `json:"done_total,omitempty"`
	DoneLimit *int         `json:"done_limit,omitempty"`
	Counts    FilterCounts `json:"counts"`
	Sources   []string     `json:"sources"`
}

// match is a JobFilter as the statements that filter jobs take it. The jobs
// that have a run running are not in the jobs' tables, so the runs store names
// them and the filter hands them to the statement.
type match struct {
	// states is a JSON array of the states a job may be in. It may include
	// "running" and "queued", the working jobs that do and do not have a run
	// running. An empty array matches every state.
	states string
	// running is a JSON array of the IDs of the jobs that have a run running.
	running string
	// repo and origin match all when empty.
	repo, origin string
}

func newMatch(filter JobFilter, running map[string]bool) match {
	states := make([]string, 0, len(filter.States)+1)
	if filter.State != "" {
		states = append(states, filter.State)
	}
	states = append(states, filter.States...)
	return match{
		states:  names(states),
		running: names(slices.Sorted(maps.Keys(running))),
		repo:    filter.Repo,
		origin:  filter.Source,
	}
}

// jobSummary counts the jobs of a repo and origin in each quick filter, and
// lists the origins jobs of the repo came from.
func jobSummary(ctx context.Context, q queries, m match) (FilterCounts, []string, error) {
	var counts FilterCounts
	states, err := q.CountJobsByState(ctx, sqlitedb.CountJobsByStateParams{Running: m.running, Repo: m.repo, Origin: m.origin})
	if err != nil {
		return counts, nil, err
	}
	for _, found := range states {
		n, running := int(found.Total), int(found.Running)
		switch jobs.State(found.State) {
		case jobs.Working:
			counts.Running += running
			counts.Queued += n - running
		case jobs.Waiting:
			counts.Waiting += n
			counts.NeedsPerson += n
		case jobs.PRReady:
			counts.Done += n
			counts.NeedsPerson += n
		case jobs.Done:
			counts.Done += n
		case jobs.Cancelled:
			counts.Cancelled += n
		default:
			counts.Failed += n
		}
	}

	sources, err := q.ListJobOrigins(ctx, m.repo)
	if err != nil {
		return counts, nil, err
	}
	if sources == nil {
		sources = []string{}
	}
	return counts, sources, nil
}

// ListJobsPage lists one page of jobs matching the filter, with total
// matching count, filter counts, and available sources.
func (s *Store) ListJobsPage(ctx context.Context, filter JobFilter) (JobPage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultJobLimit
	}
	if limit > MaxJobLimit {
		limit = MaxJobLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var page JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		// The runs are read in the same snapshot as the jobs, so the
		// totals, the page and the queued and running counts agree.
		running, err := s.runs.RunningJobIDsTx(ctx, tx.Tx)
		if err != nil {
			return err
		}
		m := newMatch(filter, running)
		total, err := tx.CountJobs(ctx, sqlitedb.CountJobsParams{States: m.states, Running: m.running, Repo: m.repo, Origin: m.origin})
		if err != nil {
			return err
		}

		var rows []jobRow
		if filter.Sort == "updated" {
			rows, err = tx.ListJobsLastUpdated(ctx, sqlitedb.ListJobsLastUpdatedParams{
				States: m.states, Running: m.running, Repo: m.repo, Origin: m.origin, PageLimit: int64(limit), PageOffset: int64(offset),
			})
		} else {
			rows, err = tx.ListJobsNewestCreated(ctx, sqlitedb.ListJobsNewestCreatedParams{
				States: m.states, Running: m.running, Repo: m.repo, Origin: m.origin, PageLimit: int64(limit), PageOffset: int64(offset),
			})
		}
		found, err := toJobs(rows, err)
		if err != nil {
			return err
		}

		counts, sources, err := jobSummary(ctx, tx, m)
		if err != nil {
			return err
		}
		page = JobPage{
			Jobs:    found,
			Total:   int(total),
			Limit:   limit,
			Offset:  offset,
			HasMore: offset+len(found) < int(total),
			Counts:  counts,
			Sources: sources,
		}
		return nil
	})
	if err != nil {
		return JobPage{}, err
	}
	return page, nil
}

// ListBoardJobs returns every matching active (queued, running, waiting, or
// in-review) job uncapped, plus at most doneLimit of the most recently
// updated finished jobs.
func (s *Store) ListBoardJobs(ctx context.Context, filter JobFilter, doneLimit int) (JobPage, error) {
	if doneLimit <= 0 {
		doneLimit = DefaultBoardDoneLimit
	}
	if doneLimit > MaxJobLimit {
		doneLimit = MaxJobLimit
	}

	var page JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		running, err := s.runs.RunningJobIDsTx(ctx, tx.Tx)
		if err != nil {
			return err
		}
		m := newMatch(filter, running)
		active, err := toJobs(tx.ListActiveJobs(ctx, sqlitedb.ListActiveJobsParams{States: m.states, Running: m.running, Repo: m.repo, Origin: m.origin}))
		if err != nil {
			return err
		}

		doneTotal, err := tx.CountFinishedJobs(ctx, sqlitedb.CountFinishedJobsParams{States: m.states, Running: m.running, Repo: m.repo, Origin: m.origin})
		if err != nil {
			return err
		}
		done, err := toJobs(tx.ListFinishedJobs(ctx, sqlitedb.ListFinishedJobsParams{
			States: m.states, Running: m.running, Repo: m.repo, Origin: m.origin, PageLimit: int64(doneLimit),
		}))
		if err != nil {
			return err
		}

		counts, sources, err := jobSummary(ctx, tx, m)
		if err != nil {
			return err
		}

		combined := make([]Job, 0, len(active)+len(done))
		combined = append(combined, active...)
		combined = append(combined, done...)
		finished := int(doneTotal)
		page = JobPage{
			Jobs:      combined,
			Total:     len(active) + finished,
			Limit:     doneLimit,
			Offset:    0,
			HasMore:   finished > len(done),
			DoneTotal: &finished,
			DoneLimit: &doneLimit,
			Counts:    counts,
			Sources:   sources,
		}
		return nil
	})
	if err != nil {
		return JobPage{}, err
	}
	return page, nil
}

// ListJobs lists the newest jobs that match the filter, newest first.
func (s *Store) ListJobs(ctx context.Context, filter JobFilter) ([]Job, error) {
	page, err := s.ListJobsPage(ctx, filter)
	if err != nil {
		return nil, err
	}
	return page.Jobs, nil
}
