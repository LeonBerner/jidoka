package config

import (
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func CheckBudget(where string, budget *runnerv1.Budget) error {
	if budget == nil {
		return nil
	}
	if budget.IsZero() {
		return fmt.Errorf("%s: give tokens, usd or both, or leave it out", where)
	}
	if err := budget.Validate(); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	return nil
}
