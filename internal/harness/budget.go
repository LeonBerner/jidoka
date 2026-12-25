package harness

import (
	"context"
	"fmt"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func (a Agent) unpriced(spec spec) string {
	if a.Budget == nil || a.Budget.USD == nil || a.Budget.Tokens != nil || !spec.noCost {
		return ""
	}
	if _, ok := priceOf(a.Prices, a.Model); ok && a.Model != "" {
		return ""
	}
	model := a.Model
	if model == "" {
		model = "the model it leaves to " + contract.HarnessTitle(a.Harness)
	}
	return fmt.Sprintf("%s reports no cost and prices.yaml has no price for %s, so a budget in dollars cannot hold this agent. Add one, or set budget.tokens.", contract.HarnessTitle(a.Harness), model)
}

type budgetWatch struct {
	budget *runnerv1.Budget
	before contract.Spend
	prices []runnerv1.Price
	model  string
	stop   context.CancelFunc

	mu   sync.Mutex
	over string
}

func (a Agent) watchBudget(ctx context.Context, usagePath string) (context.Context, *budgetWatch) {
	ctx, stop := context.WithCancel(ctx)
	watch := &budgetWatch{budget: a.Budget, prices: a.Prices, model: a.Model, stop: stop}
	if usagePath != "" {
		earlier := readUsage(usagePath)
		watch.before = contract.Spend{Tokens: earlier.Tokens, USD: earlier.Cost}
	}
	return ctx, watch
}

func (w *budgetWatch) meter(usage Usage) {
	if w.budget.IsZero() {
		return
	}
	price(&usage, w.prices, []string{usage.Model, w.model})
	spent := w.before.Add(contract.Spend{Tokens: usage.Tokens, USD: usage.Cost})
	unit, limit, used, passed := contract.Passed(w.budget, spent)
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

func (w *budgetWatch) passed() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.over
}
