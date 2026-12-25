package apicall

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

type Callers struct {
	People interface {
		ActsFor(ctx context.Context, maker identity.Maker) (string, error)
	}
	Access *access.Checker
	Jobs   interface {
		Job(ctx context.Context, id string) (jobstore.Job, error)
		Repos(ctx context.Context) ([]string, error)
	}
	Runs interface {
		Get(ctx context.Context, id string) (runstore.Run, error)
	}
}

func (c Callers) ActsFor(ctx context.Context) (jobs.ActsFor, error) {
	caller, ok := CallerFrom(ctx)
	if !ok || caller.Maker() == (identity.Maker{}) {
		return "", nil
	}
	user, err := c.People.ActsFor(ctx, caller.Maker())
	if err != nil {
		return "", err
	}
	if user == "" {
		return jobs.ActsForOperator, nil
	}
	return jobs.ActsForUser(user), nil
}

func (c Callers) Readable(ctx context.Context, repos []string) (jobs.Repos, error) {
	reader, err := c.ActsFor(ctx)
	if err != nil {
		return jobs.Repos{}, err
	}
	return c.Access.Readable(ctx, reader, repos)
}

func (c Callers) ReadableJobRepos(ctx context.Context, repo string) (jobs.Repos, error) {
	if repo != "" {
		return c.Readable(ctx, []string{repo})
	}
	repos, err := c.Jobs.Repos(ctx)
	if err != nil {
		return jobs.Repos{}, err
	}
	return c.Readable(ctx, repos)
}

func (c Callers) MayRead(ctx context.Context, repo string) (bool, error) {
	reader, err := c.ActsFor(ctx)
	if err != nil {
		return false, Error(err)
	}
	may, err := c.Access.MayRead(ctx, reader, repo)
	if err != nil {
		return false, connect.NewError(connect.CodeUnavailable, errors.New("the forge did not say whether you may read this; try again in a minute"))
	}
	return may, nil
}

// A job the caller may not read is not found, as a job that does not exist.
func (c Callers) ReadableJob(ctx context.Context, id string) (jobstore.Job, error) {
	job, err := c.Jobs.Job(ctx, id)
	if err != nil {
		return jobstore.Job{}, LookupError("job", id, err)
	}
	may, err := c.MayRead(ctx, job.Repo)
	if err != nil {
		return jobstore.Job{}, err
	}
	if !may {
		return jobstore.Job{}, LookupError("job", id, jobstore.ErrNotFound)
	}
	return job, nil
}

// A caller who may not read the repository gets ErrNotFound, as for a thing that
// does not exist. Only a caller who may read it is told why.
func (c Callers) CheckExisting(ctx context.Context, request access.Request) error {
	refusal := c.Access.Check(ctx, request)
	if refusal == nil {
		return nil
	}
	may, err := c.MayRead(ctx, request.Repo)
	if err != nil {
		return err
	}
	if !may {
		return jobstore.ErrNotFound
	}
	return refusal
}

// Call it before anything that depends on the job's state, which would tell that
// the job exists.
func (c Callers) WritableJob(ctx context.Context, id string, actsFor jobs.ActsFor, action string) (jobstore.Job, error) {
	job, err := c.Jobs.Job(ctx, id)
	if err != nil {
		return jobstore.Job{}, err
	}
	if err := c.CheckExisting(ctx, access.Request{ActsFor: actsFor, Repo: job.Repo, Action: action, Target: job.ID}); err != nil {
		return jobstore.Job{}, err
	}
	return job, nil
}

func (c Callers) ReadableRun(ctx context.Context, id string) (runstore.Run, error) {
	run, err := c.Runs.Get(ctx, id)
	if err != nil {
		return runstore.Run{}, LookupError("run", id, err)
	}
	if _, err := c.ReadableJob(ctx, run.JobID); connect.CodeOf(err) == connect.CodeNotFound {
		return runstore.Run{}, LookupError("run", id, runstore.ErrNotFound)
	} else if err != nil {
		return runstore.Run{}, err
	}
	return run, nil
}
