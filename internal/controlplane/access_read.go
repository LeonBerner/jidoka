package controlplane

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// readable is which of repos the caller may read.
func (s *Server) readable(ctx context.Context, repos []string) (jobs.Repos, error) {
	reader, err := s.actsFor(ctx)
	if err != nil {
		return jobs.Repos{}, err
	}
	return s.access.Readable(ctx, reader, repos)
}

// readableJobRepos is the repositories that have jobs the caller may read. With
// repo, it asks about that one alone.
func (s *Server) readableJobRepos(ctx context.Context, repo string) (jobs.Repos, error) {
	if repo != "" {
		return s.readable(ctx, []string{repo})
	}
	repos, err := s.store.Repos(ctx)
	if err != nil {
		return jobs.Repos{}, err
	}
	return s.readable(ctx, repos)
}

// mayRead is an error when the forge has not said.
func (s *Server) mayRead(ctx context.Context, repo string) (bool, error) {
	reader, err := s.actsFor(ctx)
	if err != nil {
		return false, apiError(err)
	}
	may, err := s.access.MayRead(ctx, reader, repo)
	if err != nil {
		return false, connect.NewError(connect.CodeUnavailable, errors.New("the forge did not say whether you may read this; try again in a minute"))
	}
	return may, nil
}

// readableJob is the job with that ID. One the caller may not read is not found,
// as one that does not exist.
func (s *Server) readableJob(ctx context.Context, id string) (jobstore.Job, error) {
	job, err := s.store.Job(ctx, id)
	if err != nil {
		return jobstore.Job{}, lookupError("job", id, err)
	}
	may, err := s.mayRead(ctx, job.Repo)
	if err != nil {
		return jobstore.Job{}, err
	}
	if !may {
		return jobstore.Job{}, lookupError("job", id, jobstore.ErrNotFound)
	}
	return job, nil
}

// checkExisting is access.Check for what already exists in a repository, such as
// a job. A caller who may not read the repository gets ErrNotFound, as for one
// that does not exist, and the audit log still has the refusal. Only one who may
// read it is told why.
func (s *Server) checkExisting(ctx context.Context, request access.Request) error {
	refusal := s.access.Check(ctx, request)
	if refusal == nil {
		return nil
	}
	may, err := s.mayRead(ctx, request.Repo)
	if err != nil {
		return err
	}
	if !may {
		return jobstore.ErrNotFound
	}
	return refusal
}

// writableJob is the job with that ID, when the forge lets the caller have Jidoka
// do action to it. It comes before anything that depends on the job's state,
// which would tell that the job exists.
func (s *Server) writableJob(ctx context.Context, id string, actsFor jobs.ActsFor, action string) (jobstore.Job, error) {
	job, err := s.store.Job(ctx, id)
	if err != nil {
		return jobstore.Job{}, err
	}
	if err := s.checkExisting(ctx, access.Request{ActsFor: actsFor, Repo: job.Repo, Action: action, Target: job.ID}); err != nil {
		return jobstore.Job{}, err
	}
	return job, nil
}

// readableRun is the run with that ID, when the caller may read its job.
func (s *Server) readableRun(ctx context.Context, id string) (runstore.Run, error) {
	run, err := s.runs.Get(ctx, id)
	if err != nil {
		return runstore.Run{}, lookupError("run", id, err)
	}
	if _, err := s.readableJob(ctx, run.JobID); connect.CodeOf(err) == connect.CodeNotFound {
		return runstore.Run{}, lookupError("run", id, runstore.ErrNotFound)
	} else if err != nil {
		return runstore.Run{}, err
	}
	return run, nil
}
