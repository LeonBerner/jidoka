package controlplane

import (
	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
)

func budgetFromAPI(where string, given *jidokav1.Budget) (*runnerv1.Budget, error) {
	if given == nil {
		return nil, nil
	}
	budget := &runnerv1.Budget{Tokens: given.Tokens, USD: given.Usd}
	if err := config.CheckBudget(where, budget); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return budget, nil
}

func budgetToAPI(budget *runnerv1.Budget) *jidokav1.Budget {
	if budget.IsZero() {
		return nil
	}
	return &jidokav1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
}
