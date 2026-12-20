package sources

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

var ErrInvalidEval = errors.New("invalid eval")

var ErrNothingToReplay = errors.New("there is no job to replay")

const (
	maxEvalJobs     = 100
	defaultEvalJobs = 20
	maxEvalTrials   = 5
)

type EvalRequest struct {
	Hash     string
	Snapshot jobstore.Snapshot
	Factory  *factory.Factory
	JobIDs   []string
	Touched  []string
	Count    int
	Trials   int
	By       string
	ActsFor  jobs.ActsFor
}

// Trial counts from 1.
type EvalPair struct {
	Original string
	Eval     string
	Trial    int
}

// StartEval checks every job before it creates any. Starting the same eval again starts no second
// eval job for a trial.
func (i *Intake) StartEval(ctx context.Context, request EvalRequest) ([]EvalPair, error) {
	if request.Count < 0 || request.Count > maxEvalJobs {
		return nil, fmt.Errorf("%w: count must be 1 to %d, or 0 for %d", ErrInvalidEval, maxEvalJobs, defaultEvalJobs)
	}
	if request.Trials < 0 || request.Trials > maxEvalTrials {
		return nil, fmt.Errorf("%w: trials must be 1 to %d, or 0 for 1", ErrInvalidEval, maxEvalTrials)
	}
	trials := cmp.Or(request.Trials, 1)
	ids := request.JobIDs
	if len(ids) == 0 {
		count := cmp.Or(request.Count, defaultEvalJobs)
		if count*trials > maxEvalJobs {
			return nil, fmt.Errorf("%w: %d jobs of %d trials each make more than %d eval jobs", ErrInvalidEval, count, trials, maxEvalJobs)
		}
		var err error
		if ids, err = i.pickEvalJobs(ctx, request.Touched, count); err != nil {
			return nil, err
		}
	}
	if len(ids)*trials > maxEvalJobs {
		return nil, fmt.Errorf("%w: %d jobs of %d trials each make more than %d eval jobs", ErrInvalidEval, len(ids), trials, maxEvalJobs)
	}
	changes, err := i.Runs.ChangesByJob(ctx, ids)
	if err != nil {
		return nil, err
	}
	replays := make([]jobstore.NewJob, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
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
		if err := tried.CheckOverride(original.Override); err != nil {
			return nil, fmt.Errorf("%w: job %s: %w", ErrInvalidEval, id, err)
		}
		base := changes[id].FirstBaseSHA
		if base == "" {
			return nil, fmt.Errorf("%w: job %s has no commit it started from, because none of its runs got as far as a checkout", ErrInvalidEval, id)
		}
		body := i.Store.Request(ctx, original)
		for trial := 1; trial <= trials; trial++ {
			replays = append(replays, jobstore.NewJob{
				Source:     jobstore.OriginEval,
				Repo:       original.Repo,
				BaseBranch: original.BaseBranch,
				Title:      original.Title,
				Body:       body,
				Agent:      original.Agent,
				Override:   original.Override,
				RunsOn:     original.RunsOn,
				Vars:       original.Vars,
				MergeSHA:   original.MergeSHA,
				CreatedBy:  request.By,
				ActsFor:    request.ActsFor,
				SourceKey:  fmt.Sprintf("eval:%s:%s:%d", request.Hash, original.ID, trial),
				Snapshot:   request.Snapshot,
				BaseSHA:    base,
				ReplayOf:   original.ID,
				Trial:      trial,
			})
		}
	}
	pairs := make([]EvalPair, 0, len(replays))
	for _, replay := range replays {
		job, _, err := i.Orchestrator.Start(ctx, replay)
		if err != nil {
			return pairs, fmt.Errorf("replay job %s, trial %d: %w", replay.ReplayOf, replay.Trial, err)
		}
		pairs = append(pairs, EvalPair{Original: replay.ReplayOf, Eval: job.ID, Trial: replay.Trial})
	}
	return pairs, nil
}

func (i *Intake) pickEvalJobs(ctx context.Context, pipelines []string, count int) ([]string, error) {
	if len(pipelines) == 0 {
		return nil, fmt.Errorf("%w: the candidate factory changes no pipeline, so no job would run differently", ErrNothingToReplay)
	}
	var picked []string
	for skip := 0; len(picked) < count; skip += maxEvalJobs {
		page, err := i.Store.FinishedJobsOf(ctx, pipelines, skip, maxEvalJobs)
		if err != nil {
			return nil, err
		}
		changes, err := i.Runs.ChangesByJob(ctx, page)
		if err != nil {
			return nil, err
		}
		for _, id := range page {
			// A job that finished while the pages were read moves the rest down one, so one may come again.
			if changes[id].FirstBaseSHA != "" && !slices.Contains(picked, id) && len(picked) < count {
				picked = append(picked, id)
			}
		}
		if len(page) < maxEvalJobs {
			break
		}
	}
	if len(picked) == 0 {
		return nil, fmt.Errorf("%w: no job of the pipelines the candidate factory changes (%s) has finished after it got as far as a checkout", ErrNothingToReplay, strings.Join(pipelines, ", "))
	}
	return picked, nil
}

// An eval tries other steps and prompts, never other runners. So the candidate's pipeline must ask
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
