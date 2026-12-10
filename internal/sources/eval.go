package sources

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// ErrInvalidEval means an eval cannot start as asked: a job it names cannot be
// replayed with its candidate factory.
var ErrInvalidEval = errors.New("invalid eval")

// maxEvalJobs caps the jobs one eval replays, since each one is a full run.
const maxEvalJobs = 100

// EvalRequest asks to replay past jobs with a candidate factory.
type EvalRequest struct {
	// Hash names the candidate's snapshot, and so the eval.
	Hash string
	// Snapshot stores the candidate with each eval job, which keeps it for every run.
	Snapshot jobstore.Snapshot
	// Factory is the candidate, loaded, whose pipelines the jobs must run.
	Factory *factory.Factory
	// JobIDs are the jobs to replay, each once.
	JobIDs []string
	// By is the person who asked.
	By string
}

// EvalPair is a job and the eval job that replays it.
type EvalPair struct {
	Original string
	Eval     string
}

// StartEval creates an eval job for each job request names: the same
// prompt, repository, pipeline, inputs, overrides and merge commit, run from the
// commit the job started from, with the candidate factory. It checks every job
// before it creates any. Starting the same eval again starts no second job for
// a job it already replays.
func (i *Intake) StartEval(ctx context.Context, request EvalRequest) ([]EvalPair, error) {
	if len(request.JobIDs) == 0 {
		return nil, fmt.Errorf("%w: name at least one job to replay", ErrInvalidEval)
	}
	if len(request.JobIDs) > maxEvalJobs {
		return nil, fmt.Errorf("%w: an eval replays at most %d jobs", ErrInvalidEval, maxEvalJobs)
	}
	changes, err := i.Runs.ChangesByJob(ctx, request.JobIDs)
	if err != nil {
		return nil, err
	}
	replays := make([]jobstore.NewJob, 0, len(request.JobIDs))
	seen := map[string]bool{}
	for _, id := range request.JobIDs {
		if seen[id] {
			return nil, fmt.Errorf("%w: job %s is named twice", ErrInvalidEval, id)
		}
		seen[id] = true
		original, err := i.Store.Job(ctx, id)
		if errors.Is(err, jobstore.ErrNotFound) {
			return nil, fmt.Errorf("%w: there is no job %s", ErrInvalidEval, id)
		}
		if err != nil {
			return nil, err
		}
		if original.Eval {
			return nil, fmt.Errorf("%w: job %s is an eval job; replay the job it replays", ErrInvalidEval, id)
		}
		tried, ok := request.Factory.Pipeline(original.Agent)
		if !ok {
			return nil, fmt.Errorf("%w: the candidate factory has no pipeline %q, which job %s ran", ErrInvalidEval, original.Agent, id)
		}
		if err := i.runsWhereItMay(original.Agent, tried); err != nil {
			return nil, fmt.Errorf("%w: job %s: %w", ErrInvalidEval, id, err)
		}
		base := changes[id].FirstBaseSHA
		if base == "" {
			return nil, fmt.Errorf("%w: job %s has no commit it started from, because none of its runs got as far as a checkout", ErrInvalidEval, id)
		}
		replays = append(replays, jobstore.NewJob{
			Source:     jobstore.OriginEval,
			Repo:       original.Repo,
			BaseBranch: original.BaseBranch,
			Title:      original.Title,
			Body:       i.Store.Request(ctx, original),
			Agent:      original.Agent,
			Harness:    original.Harness,
			Model:      original.Model,
			RunsOn:     original.RunsOn,
			Vars:       original.Vars,
			MergeSHA:   original.MergeSHA,
			CreatedBy:  request.By,
			SourceKey:  "eval:" + request.Hash + ":" + original.ID,
			Snapshot:   request.Snapshot,
			BaseSHA:    base,
			ReplayOf:   original.ID,
		})
	}
	pairs := make([]EvalPair, 0, len(replays))
	for _, replay := range replays {
		job, _, err := i.Orchestrator.Start(ctx, replay)
		if err != nil {
			return pairs, fmt.Errorf("replay job %s: %w", replay.ReplayOf, err)
		}
		pairs = append(pairs, EvalPair{Original: replay.ReplayOf, Eval: job.ID})
	}
	return pairs, nil
}

// runsWhereItMay is why the candidate's pipeline of that name could run where
// the current factory's may not, or nil. An eval tries other steps and prompts
// on the runners the current pipeline names, so the candidate's pipeline asks
// for at least the isolation and every runs_on label of the current one.
func (i *Intake) runsWhereItMay(name string, tried factory.Pipeline) error {
	_, pipelines := i.pipelineConfig()
	current, ok := factory.Pipeline{}, false
	if pipelines != nil {
		current, ok = pipelines(name)
	}
	if !ok {
		return fmt.Errorf("the current factory has no pipeline %q to say where it may run", name)
	}
	if !tried.Isolation.Covers(current.Isolation) {
		return fmt.Errorf("the candidate's pipeline %q asks for %s isolation, and the current one needs %s", name, tried.Isolation, current.Isolation)
	}
	for _, label := range current.RunsOn {
		if !slices.Contains(tried.RunsOn, label) {
			return fmt.Errorf("the candidate's pipeline %q leaves out the runs_on label %q of the current one", name, label)
		}
	}
	return nil
}
