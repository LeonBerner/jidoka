package controlplane

import (
	"fmt"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func budgetFromAPI(where string, given *jidokav1.Budget) (*runnerv1.Budget, error) {
	if given == nil {
		return nil, nil
	}
	budget := &runnerv1.Budget{Tokens: given.Tokens, USD: given.Usd}
	if budget.IsZero() {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s: give tokens, usd or both, or leave it unset", where))
	}
	if err := budget.Validate(); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s: %w", where, err))
	}
	return budget, nil
}

func budgetToAPI(budget *runnerv1.Budget) *jidokav1.Budget {
	if budget.IsZero() {
		return nil
	}
	return &jidokav1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
}
