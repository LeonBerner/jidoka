package controlplane

import (
	"connectrpc.com/connect"
	"github.com/LeonBerner/jidoka/internal/factory"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func budgetFromAPI(where string, given *jidokav1.Budget) (*runnerv1.Budget, error) {
	budget := budgetOf(given)
	if err := factory.CheckBudget(where, budget); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return budget, nil
}

func budgetOf(given *jidokav1.Budget) *runnerv1.Budget {
	if given == nil {
		return nil
	}
	return &runnerv1.Budget{Tokens: given.Tokens, USD: given.Usd}
}

func budgetToAPI(budget *runnerv1.Budget) *jidokav1.Budget {
	if budget.IsZero() {
		return nil
	}
	return &jidokav1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
}
