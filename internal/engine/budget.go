package engine

import (
	"context"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// jobBudget is the budget that caps a job: its pipeline's, with each unit a
// person set when they ran it again in place of the pipeline's. Nil caps
// nothing.
func jobBudget(job jobstore.Job, pipeline factory.Pipeline) *runnerv1.Budget {
	return job.Budget.Over(pipeline.Budget)
}

// spentBudget is the cap a job's runs have spent all of, so its next run would
// have none to spend, or nil while some is left.
func spentBudget(budget *runnerv1.Budget, spent runnerv1.Spend) *runnerv1.OverBudget {
	unit, limit, used, ok := budget.Spent(spent)
	if !ok {
		return nil
	}
	return &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: unit, Limit: limit, Spent: used}
}

// refuseOverBudget ends a claimed run before it starts, failing its job as
// over budget.
func (e *Engine) refuseOverBudget(ctx context.Context, runID string, over *runnerv1.OverBudget) error {
	ended := jobs.RunEnded{Refused: "Over budget.", OverBudget: over}
	job, moved, err := e.Store.CompleteRun(ctx, runstore.Completion{RunID: runID, Status: runs.Failed}, ended, nil, nil)
	if moved {
		e.changed(job.ID)
	}
	return err
}

// runOverBudget is what a run that went over its budget failed on, as the job
// sees it. The runner sees only what the job's budget had left for the run, so
// a cap on the job is put back in terms of the whole budget and all the job
// spent. It returns nil when the run did not fail on a budget.
func runOverBudget(completion runnerv1.Completion, budget *runnerv1.Budget, spent runnerv1.Spend) (*runnerv1.OverBudget, error) {
	over := completion.OverBudget
	if over == nil || runs.State(completion.State) != runs.Failed {
		return nil, nil
	}
	if err := over.Validate(); err != nil {
		return nil, err
	}
	whole := *over
	if over.Scope != runnerv1.ScopeJob || budget.IsZero() {
		return &whole, nil
	}
	total := spent.Add(runnerv1.SpendOf(completion.Tokens, completion.Cost))
	switch {
	case over.Unit == runnerv1.UnitTokens && budget.Tokens != nil:
		whole.Limit, whole.Spent = float64(*budget.Tokens), float64(total.Tokens)
	case over.Unit == runnerv1.UnitUSD && budget.USD != nil:
		whole.Limit, whole.Spent = *budget.USD, total.USD
	default:
		return nil, fmt.Errorf("the job's budget has no %s to go over", over.Unit)
	}
	return &whole, nil
}
