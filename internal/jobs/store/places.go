package jobstore

import (
	"context"
	"strings"
)

// ProjectCaps is how many of each project's jobs may hold a place at once, by
// the project's name in lower case. A project it leaves out has no cap.
type ProjectCaps map[string]int

func (c ProjectCaps) Set(repo string, limit int) { c[strings.ToLower(repo)] = limit }

func (c ProjectCaps) Of(repo string) (int, bool) {
	limit, ok := c[strings.ToLower(repo)]
	return limit, ok
}

type PlaceWait struct {
	Repo string
	Cap  int
	Held int
}

func (s *Store) WaitsForPlace(ctx context.Context, job Job, caps ProjectCaps) (*PlaceWait, error) {
	return waitsForPlace(job, caps, func() (int64, error) { return s.pool.CountPlaces(ctx, job.Repo) })
}

// waitsForPlace is the one test of whether a job waits for a place, which a
// claim and WaitsForPlace share.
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

type projectFull struct{ job, repo string }

func (p projectFull) Error() string { return "every place of " + p.repo + " is held" }

// makeRoom takes the lock on the project's places first, which the claim holds
// until it commits, so two claims never both take the last place.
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
