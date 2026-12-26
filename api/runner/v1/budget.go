package runnerv1

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Budget caps what a job, a run or a step may spend, in tokens, in US
// dollars or both. A nil unit sets no cap in that unit.
type Budget struct {
	Tokens *int64   `json:"tokens,omitempty"`
	USD    *float64 `json:"usd,omitempty"`
}

const (
	UnitTokens = "tokens"
	UnitUSD    = "usd"
)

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
		switch {
		case amount > 0 && amount < 0.0001:
			return "less than $0.0001"
		case amount > 0 && amount < 0.01, amount >= 1e15:
			return fmt.Sprintf("$%.3g", amount)
		}
		return fmt.Sprintf("$%.2f", amount)
	}
	return formatCount(amount) + " tokens"
}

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
