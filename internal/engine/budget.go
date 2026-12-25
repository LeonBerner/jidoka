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
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func jobBudget(job jobstore.Job, pipeline factory.Pipeline) *runnerv1.Budget {
	return factory.OverrideBudget(pipeline.Budget, job.Budget)
}

// spentCap is the first cap that spent used up, tokens first, or false when
// some of each cap is left. A run under a budget that is spent never starts.
func spentCap(b *runnerv1.Budget, spent runs.Spend) (unit string, limit, used float64, ok bool) {
	switch {
	case b == nil:
	case b.Tokens != nil && spent.Tokens >= *b.Tokens:
		return runnerv1.UnitTokens, float64(*b.Tokens), float64(spent.Tokens), true
	case b.USD != nil && spent.USD >= *b.USD:
		return runnerv1.UnitUSD, *b.USD, spent.USD, true
	}
	return "", 0, 0, false
}

func spentBudget(scope string, budget *runnerv1.Budget, spent runs.Spend) *runnerv1.OverBudget {
	unit, limit, used, ok := spentCap(budget, spent)
	if !ok {
		return nil
	}
	return &runnerv1.OverBudget{Scope: scope, Unit: unit, Limit: limit, Spent: used}
}

const automationPrefix = "schedule:"

func (e *Engine) dailyBudgets(ctx context.Context, job jobstore.Job) (project, automation *runnerv1.Budget, err error) {
	of, err := e.project(ctx, job.Repo)
	if err != nil {
		return nil, nil, err
	}
	if name, scheduled := strings.CutPrefix(job.Source, automationPrefix); scheduled {
		automation, err = e.Live.Settings().AutomationBudget(ctx, e.Saved, name)
	}
	return of.DailyBudget, automation, err
}

// dailyOverBudget counts a UTC day, as Insights does. A run counts once it
// ends, so runs that go at once can pass a daily budget together.
func (e *Engine) dailyOverBudget(ctx context.Context, job jobstore.Job) (*runnerv1.OverBudget, error) {
	project, automation, err := e.dailyBudgets(ctx, job)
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
	var projectSpent, automationSpent runs.Spend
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

func (e *Engine) refuseOverBudget(ctx context.Context, runID string, over *runnerv1.OverBudget) error {
	ended := jobs.RunEnded{Refused: "Over budget.", OverBudget: over}
	job, moved, err := e.Store.CompleteRun(ctx, runstore.Completion{RunID: runID, Status: runs.Failed}, ended, nil, nil)
	if moved {
		e.changed(job.ID)
	}
	return err
}

// The runner sees only what was left of the job's budget for the run. So
// runOverBudget puts the cap back in terms of the whole budget.
func runOverBudget(completion runnerv1.Completion, budget *runnerv1.Budget, spent runs.Spend) (*runnerv1.OverBudget, error) {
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
	total := spent.Add(runs.Spend(contract.SpendOf(completion.Tokens, completion.Cost)))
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
