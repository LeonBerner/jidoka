package contract

import runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"

// Spend is what was spent: every token, and the dollars of the agents whose
// cost is known.
type Spend struct {
	Tokens int64
	USD    float64
}

func (s Spend) Add(more Spend) Spend {
	return Spend{Tokens: s.Tokens + more.Tokens, USD: s.USD + more.USD}
}

// SpendOf is what a stage, a run or a step's usage reported spending.
func SpendOf(tokens *int64, cost *float64) Spend {
	var spend Spend
	if tokens != nil {
		spend.Tokens = *tokens
	}
	if cost != nil {
		spend.USD = *cost
	}
	return spend
}

// Left is what b leaves after spent, never below zero, in the units b caps.
func Left(b *runnerv1.Budget, spent Spend) *runnerv1.Budget {
	if b.IsZero() {
		return nil
	}
	left := &runnerv1.Budget{}
	if b.Tokens != nil {
		left.Tokens = new(max(*b.Tokens-spent.Tokens, 0))
	}
	if b.USD != nil {
		left.USD = new(max(*b.USD-spent.USD, 0))
	}
	return left
}

// Passed is the first cap that spent went past, tokens first, or false when
// spent is within b. Spending exactly the cap is within it.
func Passed(b *runnerv1.Budget, spent Spend) (unit string, limit, used float64, passed bool) {
	switch {
	case b == nil:
	case b.Tokens != nil && spent.Tokens > *b.Tokens:
		return runnerv1.UnitTokens, float64(*b.Tokens), float64(spent.Tokens), true
	case b.USD != nil && spent.USD > *b.USD:
		return runnerv1.UnitUSD, *b.USD, spent.USD, true
	}
	return "", 0, 0, false
}
