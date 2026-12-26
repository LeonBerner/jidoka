package controlplane

import (
	"connectrpc.com/connect"
	"github.com/LeonBerner/tsune/internal/factory"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

func budgetFromAPI(where string, given *tsunev1.Budget) (*runnerv1.Budget, error) {
	budget := budgetOf(given)
	if err := factory.CheckBudget(where, budget); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return budget, nil
}

func budgetOf(given *tsunev1.Budget) *runnerv1.Budget {
	if given == nil {
		return nil
	}
	return &runnerv1.Budget{Tokens: given.Tokens, USD: given.Usd}
}

func budgetToAPI(budget *runnerv1.Budget) *tsunev1.Budget {
	if budget.IsZero() {
		return nil
	}
	return &tsunev1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
}
