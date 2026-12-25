package factory

import (
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
)

func encodeBudget(where string, budget *runnerv1.Budget) (string, error) {
	if budget == nil {
		return "", nil
	}
	if err := config.CheckBudget(where, budget); err != nil {
		return "", err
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
