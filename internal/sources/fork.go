package sources

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

var ErrCannotFork = errors.New("the job cannot be forked")

// An empty Prompt, and each empty option, keeps what the job has.
type ForkRequest struct {
	Key    string
	JobID  string
	Prompt string
	contract.AgentOptions
	Origin  string
	ActsFor jobs.ActsFor
}

// StartCommit is the commit that a fork of the job starts from. It is empty
// when the job cannot be forked.
func (i *Intake) StartCommit(ctx context.Context, job jobstore.Job) (string, error) {
	if job.Eval {
		return "", nil
	}
	if job.BaseSHA != "" {
		return job.BaseSHA, nil
	}
	changes, err := i.Store.ChangesByJob(ctx, []string{job.ID})
	return changes[job.ID].FirstBaseSHA, err
}

// Fork starts a job that tries the work of another job another way, on its own
// branch from the same commit, with the live factory. The fork gets no issue,
// no parent and no later linked jobs, since those belong to the first job.
func (i *Intake) Fork(ctx context.Context, request ForkRequest, by string) (jobstore.Job, bool, error) {
	original, err := i.Access.Writable(ctx, request.JobID, request.ActsFor, "fork a job")
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if request.Key == "" || len(request.Key) > maxRequestIDBytes {
		return jobstore.Job{}, false, invalid("key is required and at most %d bytes", maxRequestIDBytes)
	}
	if original.Eval {
		return jobstore.Job{}, false, fmt.Errorf("%w: an eval job replays another job, so fork that one", ErrCannotFork)
	}
	base, err := i.StartCommit(ctx, original)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if base == "" {
		return jobstore.Job{}, false, fmt.Errorf("%w: no run of it ended with a checkout yet, so Jidoka does not know the commit that it started from", ErrCannotFork)
	}
	options := contract.MergeAgentOptions(original.AgentOptions, contract.TrimAgentOptions(request.AgentOptions))
	if err := contract.ValidateAgentOptions(options); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	return i.start(ctx, start{
		source:     "run",
		origin:     cmp.Or(request.Origin, jobstore.OriginAPI),
		key:        "fork:" + original.ID + ":" + request.Key,
		pipeline:   original.Agent,
		repo:       original.Repo,
		baseBranch: original.BaseBranch,
		vars:       original.Vars,
		prompt:     cmp.Or(strings.TrimSpace(request.Prompt), i.Store.Request(ctx, original)),
		title:      original.Title,
		options:    options,
		runsOn:     original.RunsOn,
		mergeSHA:   original.MergeSHA,
		by:         by,
		actsFor:    request.ActsFor,
		forkOf:     original.ID,
		baseSHA:    base,
		budget:     original.Budget,
	})
}
