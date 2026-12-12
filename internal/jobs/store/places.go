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
	wait, _ := waitsForPlace(job, c, func() (int64, error) { return int64(held[strings.ToLower(job.Repo)]), nil })
	if wait == nil {
		return 0
	}
	return wait.Cap
}

// PlaceWait is a project cap a job waits for: the job holds none of its
// project's places, and the project's jobs hold Held of them, as many as its
// Cap or more.
type PlaceWait struct {
	Repo string
	Cap  int
	Held int
}

// WaitsForPlace is the project cap job waits for under caps, as a claim would
// count the places now. It is nil when the job holds a place, or its project
// has no cap or a free place.
func (s *Store) WaitsForPlace(ctx context.Context, job Job, caps ProjectCaps) (*PlaceWait, error) {
	return waitsForPlace(job, caps, func() (int64, error) { return s.pool.CountPlaces(ctx, job.Repo) })
}

// waitsForPlace is the one test of whether job waits for a place, which a claim
// and WaitsForPlace share. held counts the places its project's jobs hold, and
// is called only for a job that holds none of a project with a cap.
func waitsForPlace(job Job, caps ProjectCaps, held func() (int64, error)) (*PlaceWait, error) {
	limit, capped := caps.Of(job.Repo)
	if job.HoldsPlace || !capped {
		return nil, nil
	}
	count, err := held()
	if err != nil || count < int64(limit) {
		return nil, err
	}
	return &PlaceWait{Repo: job.Repo, Cap: limit, Held: int(count)}, nil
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
	wait, err := waitsForPlace(job, caps, func() (int64, error) {
		if err := tx.LockPlaces(ctx, job.Repo); err != nil {
			return 0, err
		}
		return tx.CountPlaces(ctx, job.Repo)
	})
	if err != nil {
		return err
	}
	if wait != nil {
		return projectFull{job: job.ID, repo: job.Repo}
	}
	return nil
}
