package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// jobBudget is the budget that caps a job. It is its pipeline's budget. Each
// unit that its automation set, or a person set when they ran it again, takes
// the place of the pipeline's. Nil caps nothing.
func jobBudget(job jobstore.Job, pipeline factory.Pipeline) *runnerv1.Budget {
	return job.Budget.Over(pipeline.Budget)
}

// spentBudget is the cap of scope that spent used up, so a next run would have
// none to spend. It is nil while some is left.
func spentBudget(scope string, budget *runnerv1.Budget, spent runnerv1.Spend) *runnerv1.OverBudget {
	unit, limit, used, ok := budget.Spent(spent)
	if !ok {
		return nil
	}
	return &runnerv1.OverBudget{Scope: scope, Unit: unit, Limit: limit, Spent: used}
}

// automationPrefix starts the source of a job a scheduled automation started,
// which names the automation after it.
const automationPrefix = "schedule:"

// dailyOverBudget is the daily budget of job's project or automation that
// today's runs have spent, so the job's run would start past it, or nil. A day
// is a UTC day, as Insights counts it. A run counts once it ends, so runs that
// go at once can pass a daily budget together.
func (e *Engine) dailyOverBudget(ctx context.Context, job jobstore.Job) (*runnerv1.OverBudget, error) {
	if e.DailyBudgets == nil {
		return nil, nil
	}
	project, automation, err := e.DailyBudgets(ctx, job)
	if err != nil || (project.IsZero() && automation.IsZero()) {
		return nil, err
	}
	now := e.now().UTC()
	spent, err := e.Runs.SpendSince(ctx, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC))
	if err != nil {
		return nil, err
	}
	found, err := e.Store.JobsByID(ctx, slices.Collect(maps.Keys(spent)))
	if err != nil {
		return nil, err
	}
	byAutomation := strings.HasPrefix(job.Source, automationPrefix)
	var projectSpent, automationSpent runnerv1.Spend
	for _, other := range found {
		if strings.EqualFold(other.Repo, job.Repo) {
			projectSpent = projectSpent.Add(spent[other.ID])
		}
		if byAutomation && other.Source == job.Source {
			automationSpent = automationSpent.Add(spent[other.ID])
		}
	}
	if over := spentBudget(runnerv1.ScopeProject, project, projectSpent); over != nil {
		return over, nil
	}
	if !byAutomation {
		return nil, nil
	}
	return spentBudget(runnerv1.ScopeAutomation, automation, automationSpent), nil
}

// refusedForBudget refuses a claimed run and fails its job when a budget is
// spent. That is the job's budget, or the daily budget of its project or
// automation that today's runs spent. It reports whether it refused the run.
func (e *Engine) refusedForBudget(ctx context.Context, runID string, job jobstore.Job, budget *runnerv1.Budget) (bool, error) {
	if over := spentBudget(runnerv1.ScopeJob, budget, job.Spent); over != nil {
		return true, e.refuseOverBudget(ctx, runID, over)
	}
	over, err := e.dailyOverBudget(ctx, job)
	if err != nil {
		return true, e.refuse(ctx, runID, "Jidoka could not read what this job's project spent today.")
	}
	if over != nil {
		return true, e.refuseOverBudget(ctx, runID, over)
	}
	return false, nil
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
// sees it. The runner sees only what was left of the job's budget for the run.
// So this function puts a cap on the job back in terms of the whole budget and
// all the job spent. It returns nil when the run did not fail on a budget.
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
