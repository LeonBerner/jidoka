package runnerv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// BudgetEnv names the variable that tells a step what it may still spend, as
// a Budget in JSON. jidoka agent stops an agent that passes it. It is unset
// when nothing caps the step.
const BudgetEnv = "JIDOKA_BUDGET"

// Budget caps what a job, a run or a step may spend, in tokens, in US
// dollars or both. A nil unit sets no cap in that unit.
type Budget struct {
	Tokens *int64   `json:"tokens,omitempty"`
	USD    *float64 `json:"usd,omitempty"`
}

// The units a budget caps.
const (
	UnitTokens = "tokens"
	UnitUSD    = "usd"
)

// Spend is what was spent: every token, and the dollars of the agents whose
// cost is known. It never goes on the wire: each side adds it up from the
// stages' tokens and cost.
type Spend struct {
	Tokens int64
	USD    float64
}

// Add is s with more spent.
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

// Validate refuses a cap below zero, and dollars that are not a number.
func (b Budget) Validate() error {
	var problems []error
	if b.Tokens != nil && *b.Tokens < 0 {
		problems = append(problems, fmt.Errorf("tokens must be from 0 up, not %d", *b.Tokens))
	}
	if b.USD != nil && (*b.USD < 0 || math.IsNaN(*b.USD) || math.IsInf(*b.USD, 0)) {
		problems = append(problems, fmt.Errorf("usd must be a number of dollars from 0 up, not %v", *b.USD))
	}
	return errors.Join(problems...)
}

// IsZero reports a budget that caps nothing.
func (b *Budget) IsZero() bool { return b == nil || b.Tokens == nil && b.USD == nil }

// Left is what b leaves after spent, never below zero, in the units b caps.
func (b *Budget) Left(spent Spend) *Budget {
	if b.IsZero() {
		return nil
	}
	left := &Budget{}
	if b.Tokens != nil {
		left.Tokens = new(max(*b.Tokens-spent.Tokens, 0))
	}
	if b.USD != nil {
		left.USD = new(max(*b.USD-spent.USD, 0))
	}
	return left
}

// Tighter is the smaller cap of a and b in each unit.
func Tighter(a, b *Budget) *Budget {
	if a.IsZero() {
		return b
	}
	if b.IsZero() {
		return a
	}
	tighter := &Budget{Tokens: a.Tokens, USD: a.USD}
	if b.Tokens != nil && (tighter.Tokens == nil || *b.Tokens < *tighter.Tokens) {
		tighter.Tokens = b.Tokens
	}
	if b.USD != nil && (tighter.USD == nil || *b.USD < *tighter.USD) {
		tighter.USD = b.USD
	}
	return tighter
}

// Passed is the first cap that spent went past, tokens first, or false when
// spent is within b. Spending exactly the cap is within it.
func (b *Budget) Passed(spent Spend) (unit string, limit, used float64, passed bool) {
	switch {
	case b == nil:
	case b.Tokens != nil && spent.Tokens > *b.Tokens:
		return UnitTokens, float64(*b.Tokens), float64(spent.Tokens), true
	case b.USD != nil && spent.USD > *b.USD:
		return UnitUSD, *b.USD, spent.USD, true
	}
	return "", 0, 0, false
}

// Spent is the first cap that spent used up, tokens first, or false when
// some of each cap is left. A run under a budget that is spent never starts.
func (b *Budget) Spent(spent Spend) (unit string, limit, used float64, ok bool) {
	switch {
	case b == nil:
	case b.Tokens != nil && spent.Tokens >= *b.Tokens:
		return UnitTokens, float64(*b.Tokens), float64(spent.Tokens), true
	case b.USD != nil && spent.USD >= *b.USD:
		return UnitUSD, *b.USD, spent.USD, true
	}
	return "", 0, 0, false
}

// String says what b caps, such as "2M tokens and $5.00".
func (b *Budget) String() string {
	if b.IsZero() {
		return "no budget"
	}
	var parts []string
	if b.Tokens != nil {
		parts = append(parts, FormatAmount(UnitTokens, float64(*b.Tokens)))
	}
	if b.USD != nil {
		parts = append(parts, FormatAmount(UnitUSD, *b.USD))
	}
	return strings.Join(parts, " and ")
}

// ParseBudget reads the budget BudgetEnv carries. Empty is no budget.
func ParseBudget(value string) (*Budget, error) {
	if value == "" {
		return nil, nil
	}
	var budget Budget
	if err := json.Unmarshal([]byte(value), &budget); err != nil {
		return nil, fmt.Errorf("%s: %w", BudgetEnv, err)
	}
	if err := budget.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", BudgetEnv, err)
	}
	if budget.IsZero() {
		return nil, nil
	}
	return &budget, nil
}

// The scopes of a budget a run can go over.
const (
	// ScopeStep is a step's own budget, for one run.
	ScopeStep = "step"
	// ScopeJob is the job's budget, over its runs since a person last
	// replied or ran it again.
	ScopeJob = "job"
	// ScopeProject and ScopeAutomation are the daily budgets of the job's
	// project and of the automation that started it, over a UTC day. Only the
	// control plane holds a run to them, before it starts, so no runner
	// reports them.
	ScopeProject    = "project"
	ScopeAutomation = "automation"
)

// OverBudget is a cap that a run went past, or that was spent before it
// started. Limit and Spent are in Unit: tokens, or US dollars. Step names the
// step that went past it, and is empty when the run never started.
type OverBudget struct {
	Scope string  `json:"scope"`
	Unit  string  `json:"unit"`
	Limit float64 `json:"limit"`
	Spent float64 `json:"spent"`
	Step  string  `json:"step,omitempty"`
}

// Validate refuses a scope or unit a runner cannot report, and amounts below
// zero.
func (o OverBudget) Validate() error {
	if o.Scope != ScopeStep && o.Scope != ScopeJob {
		return fmt.Errorf("over budget: unknown scope %q", o.Scope)
	}
	if o.Unit != UnitTokens && o.Unit != UnitUSD {
		return fmt.Errorf("over budget: unknown unit %q", o.Unit)
	}
	if o.Limit < 0 || o.Spent < 0 || math.IsNaN(o.Limit) || math.IsNaN(o.Spent) {
		return errors.New("over budget: amounts must be from 0 up")
	}
	return nil
}

// FormatAmount writes an amount of unit for people: "2.1M tokens", "$12.40".
func FormatAmount(unit string, amount float64) string {
	if unit == UnitUSD {
		return fmt.Sprintf("$%.2f", amount)
	}
	return formatCount(amount) + " tokens"
}

// formatCount writes a count of tokens with a k or M suffix and at most one
// decimal, as in 2.1M or 850k.
func formatCount(count float64) string {
	switch {
	case count >= 1e6:
		return trimDecimal(count/1e6) + "M"
	case count >= 1e3:
		return trimDecimal(count/1e3) + "k"
	}
	return strconv.FormatFloat(count, 'f', 0, 64)
}

func trimDecimal(value float64) string {
	return strings.TrimSuffix(strconv.FormatFloat(math.Round(value*10)/10, 'f', 1, 64), ".0")
}

// BudgetsEqual reports whether a and b cap the same amounts.
func BudgetsEqual(a, b *Budget) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() == b.IsZero()
	}
	same := func(x, y *float64) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	sameTokens := a.Tokens == nil && b.Tokens == nil || a.Tokens != nil && b.Tokens != nil && *a.Tokens == *b.Tokens
	return sameTokens && same(a.USD, b.USD)
}

// Over is base with each cap b sets in place of base's.
func (b *Budget) Over(base *Budget) *Budget {
	if b.IsZero() {
		return base
	}
	if base.IsZero() {
		return b
	}
	merged := &Budget{Tokens: base.Tokens, USD: base.USD}
	if b.Tokens != nil {
		merged.Tokens = b.Tokens
	}
	if b.USD != nil {
		merged.USD = b.USD
	}
	return merged
}
