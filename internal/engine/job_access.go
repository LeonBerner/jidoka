package engine

import (
	"context"
	"errors"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

var ErrReadUnanswered = errors.New("the forge did not say whether you may read this; try again in a minute")

type JobAccess struct {
	Jobs interface {
		Job(ctx context.Context, id string) (jobstore.Job, error)
	}
	Access interface {
		Check(ctx context.Context, request access.Request) error
		MayRead(ctx context.Context, reader jobs.ActsFor, repo string) (bool, error)
	}
}

// Call Writable before anything that depends on the job's state, which would tell
// that the job exists.
func (a JobAccess) Writable(ctx context.Context, id string, actsFor jobs.ActsFor, action string) (jobstore.Job, error) {
	job, err := a.Jobs.Job(ctx, id)
	if err != nil {
		return jobstore.Job{}, err
	}
	if refusal := a.Access.Check(ctx, access.Request{ActsFor: actsFor, Repo: job.Repo, Action: action, Target: job.ID}); refusal != nil {
		return jobstore.Job{}, a.Explain(ctx, actsFor, job.Repo, refusal)
	}
	return job, nil
}

// Explain gives a reader who may not read the repository ErrNotFound, as for a
// thing that does not exist. Only a reader who may read it is told why.
func (a JobAccess) Explain(ctx context.Context, reader jobs.ActsFor, repo string, refusal error) error {
	may, err := a.MayRead(ctx, reader, repo)
	if err != nil {
		return err
	}
	if !may {
		return jobstore.ErrNotFound
	}
	return refusal
}

func (a JobAccess) MayRead(ctx context.Context, reader jobs.ActsFor, repo string) (bool, error) {
	may, err := a.Access.MayRead(ctx, reader, repo)
	if err != nil {
		return false, ErrReadUnanswered
	}
	return may, nil
}
