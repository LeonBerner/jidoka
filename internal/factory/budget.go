package factory

import (
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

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

func encodeBudget(where string, budget *runnerv1.Budget) (string, error) {
	if budget == nil {
		return "", nil
	}
	if budget.IsZero() {
		return "", fmt.Errorf("%s: give tokens, usd or both", where)
	}
	if err := budget.Validate(); err != nil {
		return "", fmt.Errorf("%s: %w", where, err)
	}
	body, err := json.Marshal(budget)
	return string(body), err
}

func decodeBudget(stored string) (*runnerv1.Budget, error) {
	if stored == "" {
		return nil, nil
	}
	var budget runnerv1.Budget
	if err := json.Unmarshal([]byte(stored), &budget); err != nil {
		return nil, fmt.Errorf("decode a budget: %w", err)
	}
	return &budget, nil
}
