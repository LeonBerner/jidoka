package runner

import (
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type runSpend struct {
	budget *runnerv1.Budget
	spent  contract.Spend
}

func (s *runSpend) left(step runnerv1.Step) *runnerv1.Budget {
	return tighterBudget(step.Budget, contract.Left(s.budget, s.spent))
}

func (s *runSpend) add(step runnerv1.Step, entry *runnerv1.StageResult) *runnerv1.OverBudget {
	stepSpent := contract.SpendOf(entry.Tokens, entry.Cost)
	s.spent = s.spent.Add(stepSpent)
	return overBudget(step, stepSpent, s.budget, s.spent)
}

func withBudget(environment []string, budget *runnerv1.Budget) ([]string, error) {
	if budget.IsZero() {
		return environment, nil
	}
	encoded, err := json.Marshal(budget)
	if err != nil {
		return nil, err
	}
	return append(environment, contract.BudgetEnv+"="+string(encoded)), nil
}

func overBudget(step runnerv1.Step, stepSpent contract.Spend, run *runnerv1.Budget, runSpent contract.Spend) *runnerv1.OverBudget {
	if unit, limit, used, passed := contract.Passed(step.Budget, stepSpent); passed {
		return &runnerv1.OverBudget{Scope: runnerv1.ScopeStep, Unit: unit, Limit: limit, Spent: used, Step: step.Name}
	}
	if unit, limit, used, passed := contract.Passed(run, runSpent); passed {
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

// tighterBudget is the smaller cap of a and b in each unit.
func tighterBudget(a, b *runnerv1.Budget) *runnerv1.Budget {
	if a.IsZero() {
		return b
	}
	if b.IsZero() {
		return a
	}
	tighter := &runnerv1.Budget{Tokens: a.Tokens, USD: a.USD}
	if b.Tokens != nil && (tighter.Tokens == nil || *b.Tokens < *tighter.Tokens) {
		tighter.Tokens = b.Tokens
	}
	if b.USD != nil && (tighter.USD == nil || *b.USD < *tighter.USD) {
		tighter.USD = b.USD
	}
	return tighter
}
