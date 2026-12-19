package factory

import (
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// budgetYAML is the budget: block of a pipeline or a step: what a job, or a
// step in one run, may spend, in tokens, in US dollars or both.
type budgetYAML struct {
	Tokens *int64   `yaml:"tokens"`
	USD    *float64 `yaml:"usd"`
}

func parseBudget(where string, raw *budgetYAML) (*runnerv1.Budget, error) {
	if raw == nil {
		return nil, nil
	}
	budget := runnerv1.Budget{Tokens: raw.Tokens, USD: raw.USD}
	if budget.IsZero() {
		return nil, fmt.Errorf("%s: give tokens, usd or both", where)
	}
	if err := budget.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	return &budget, nil
}
