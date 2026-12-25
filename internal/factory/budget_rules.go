package factory

import runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"

// OverrideBudget is base with each cap that over sets in place of base's.
func OverrideBudget(base, over *runnerv1.Budget) *runnerv1.Budget {
	if over.IsZero() {
		return base
	}
	if base.IsZero() {
		return over
	}
	merged := &runnerv1.Budget{Tokens: base.Tokens, USD: base.USD}
	if over.Tokens != nil {
		merged.Tokens = over.Tokens
	}
	if over.USD != nil {
		merged.USD = over.USD
	}
	return merged
}

func BudgetsEqual(a, b *runnerv1.Budget) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() == b.IsZero()
	}
	same := func(x, y *float64) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	sameTokens := a.Tokens == nil && b.Tokens == nil || a.Tokens != nil && b.Tokens != nil && *a.Tokens == *b.Tokens
	return sameTokens && same(a.USD, b.USD)
}
