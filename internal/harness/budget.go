package harness

import (
	"context"
	"fmt"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// unpriced refuses to start an agent that a budget only in dollars could not
// hold. Such an agent's harness reports no cost, and no price has its model.
// It returns "" for any other agent.
func (a Agent) unpriced(spec Spec) string {
	if a.Budget == nil || a.Budget.USD == nil || a.Budget.Tokens != nil || !spec.noCost {
		return ""
	}
	if _, ok := runnerv1.PriceOf(a.Prices, a.Model); ok && a.Model != "" {
		return ""
	}
	model := a.Model
	if model == "" {
		model = "the model it leaves to " + spec.Title
	}
	return fmt.Sprintf("%s reports no cost and prices.yaml has no price for %s, so a budget in dollars cannot hold this agent. Add one, or set budget.tokens.", spec.Title, model)
}

// budgetWatch stops an agent once what its step spent passes the step's
// budget. What the step spent is what earlier agents in the step spent, and
// what this one spent so far as its harness reports it.
type budgetWatch struct {
	budget *runnerv1.Budget
	before runnerv1.Spend
	prices []runnerv1.Price
	model  string
	stop   context.CancelFunc

	mu   sync.Mutex
	over string
}

// watchBudget is ctx, ended when the agent goes over its budget, and the
// watch that ends it. With no budget the watch never does.
func (a Agent) watchBudget(ctx context.Context, usagePath string) (context.Context, *budgetWatch) {
	ctx, stop := context.WithCancel(ctx)
	watch := &budgetWatch{budget: a.Budget, prices: a.Prices, model: a.Model, stop: stop}
	if usagePath != "" {
		earlier := readUsage(usagePath)
		watch.before = runnerv1.Spend{Tokens: earlier.Tokens, USD: earlier.Cost}
	}
	return ctx, watch
}

// meter is the Meter the agent's formatter calls with its running total.
func (w *budgetWatch) meter(usage Usage) {
	if w.budget.IsZero() {
		return
	}
	price(&usage, w.prices, []string{usage.Model, w.model})
	spent := w.before.Add(runnerv1.Spend{Tokens: usage.Tokens, USD: usage.Cost})
	unit, limit, used, passed := w.budget.Passed(spent)
	if !passed {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.over == "" {
		w.over = runnerv1.FormatAmount(unit, used) + " of " + runnerv1.FormatAmount(unit, limit)
		w.stop()
	}
}

// passed says what the agent spent of what, such as "2.1M tokens of 2M
// tokens", once it went over, or "".
func (w *budgetWatch) passed() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.over
}
