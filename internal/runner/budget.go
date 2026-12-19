package runner

import (
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// runSpend is what a run's steps have spent, which budget, what the job's
// budget left for the run, caps.
type runSpend struct {
	budget *runnerv1.Budget
	spent  runnerv1.Spend
}

// left is what step may spend: the smaller of its own budget and what the
// run's has left.
func (s *runSpend) left(step runnerv1.Step) *runnerv1.Budget {
	return runnerv1.Tighter(step.Budget, s.budget.Left(s.spent))
}

// add counts what step spent, as its entry says, and returns the cap it went
// past, or nil.
func (s *runSpend) add(step runnerv1.Step, entry *runnerv1.StageResult) *runnerv1.OverBudget {
	stepSpent := runnerv1.SpendOf(entry.Tokens, entry.Cost)
	s.spent = s.spent.Add(stepSpent)
	return overBudget(step, stepSpent, s.budget, s.spent)
}

// withBudget gives a step what it may spend in JIDOKA_BUDGET, when anything
// caps it.
func withBudget(environment []string, budget *runnerv1.Budget) ([]string, error) {
	if budget.IsZero() {
		return environment, nil
	}
	encoded, err := json.Marshal(budget)
	if err != nil {
		return nil, err
	}
	return append(environment, runnerv1.BudgetEnv+"="+string(encoded)), nil
}

// overBudget is the cap a step went past: its own budget, by what it spent,
// or the run's, by what the run has spent with it. Nil when it went past
// neither.
func overBudget(step runnerv1.Step, stepSpent runnerv1.Spend, run *runnerv1.Budget, runSpent runnerv1.Spend) *runnerv1.OverBudget {
	if unit, limit, used, passed := step.Budget.Passed(stepSpent); passed {
		return &runnerv1.OverBudget{Scope: runnerv1.ScopeStep, Unit: unit, Limit: limit, Spent: used, Step: step.Name}
	}
	if unit, limit, used, passed := run.Passed(runSpent); passed {
		return &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: unit, Limit: limit, Spent: used, Step: step.Name}
	}
	return nil
}

func overBudgetError(over runnerv1.OverBudget) string {
	whose := "the step's budget"
	if over.Scope == runnerv1.ScopeJob {
		whose = "what the job's budget had left for this run"
	}
	return fmt.Sprintf("over budget: spent %s of %s, %s", runnerv1.FormatAmount(over.Unit, over.Spent), runnerv1.FormatAmount(over.Unit, over.Limit), whose)
}
