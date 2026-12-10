package jobstore

import (
	"context"
	"strings"
)

// ProjectCaps is how many of each project's jobs may hold a place at once, by
// the project's name in lower case. A project it leaves out has no cap.
type ProjectCaps map[string]int

// Set gives repo, named in any case, a cap of limit.
func (c ProjectCaps) Set(repo string, limit int) { c[strings.ToLower(repo)] = limit }

// Of is the cap of repo, named in any case, and whether it has one.
func (c ProjectCaps) Of(repo string) (int, bool) {
	limit, ok := c[strings.ToLower(repo)]
	return limit, ok
}

// WaitsFor is the cap of job's project when the job waits for one of its
// places: it holds none, and the project's jobs hold as many as its cap. It is
// 0 when the job holds a place, or its project has no cap or a free place.
func (c ProjectCaps) WaitsFor(job Job, held Places) int {
	limit, capped := c.Of(job.Repo)
	if job.HoldsPlace || !capped || held[strings.ToLower(job.Repo)] < limit {
		return 0
	}
	return limit
}

// Places is how many jobs of each project hold one of its places, by the
// project's name in lower case.
type Places map[string]int

// Places reads how many jobs of each project hold one of its places.
func (s *Store) Places(ctx context.Context) (Places, error) {
	rows, err := s.pool.ListPlaces(ctx)
	if err != nil {
		return nil, err
	}
	held := make(Places, len(rows))
	for _, row := range rows {
		held[row.Repo] = int(row.Held)
	}
	return held, nil
}

// projectFull is a job whose project's jobs hold every place its cap allows,
// so a run of the job is not claimed.
type projectFull struct{ job, repo string }

func (p projectFull) Error() string { return "every place of " + p.repo + " is held" }

// makeRoom checks, inside a claim, that job may take one of its project's
// places, when it holds none and its project has a cap. It takes the lock on
// the project's places first, which the claim holds until it commits, so two
// claims never both take the last place. It returns projectFull when the
// project's jobs hold every place.
func makeRoom(ctx context.Context, tx transaction, job Job, caps ProjectCaps) error {
	limit, capped := caps.Of(job.Repo)
	if job.HoldsPlace || !capped {
		return nil
	}
	if err := tx.LockPlaces(ctx, job.Repo); err != nil {
		return err
	}
	held, err := tx.CountPlaces(ctx, job.Repo)
	if err != nil {
		return err
	}
	if held >= int64(limit) {
		return projectFull{job: job.ID, repo: job.Repo}
	}
	return nil
}
