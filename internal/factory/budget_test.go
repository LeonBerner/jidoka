package factory

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func budgetOf(tokens int64, usd float64) *runnerv1.Budget {
	budget := &runnerv1.Budget{}
	if tokens > 0 {
		budget.Tokens = &tokens
	}
	if usd > 0 {
		budget.USD = &usd
	}
	return budget
}

func TestABudgetOnAPipelineAndAStepParses(t *testing.T) {
	files := validFactory()
	files["pipelines/default.yaml"] = `description: Build.
budget:
  tokens: 2000000
  usd: 5
steps:
  - name: build
    run: make
    budget:
      tokens: 500000
  - name: test
    run: make test
`
	loaded, err := FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	pipeline := loaded.Pipelines["default"]
	if !runnerv1.BudgetsEqual(pipeline.Budget, budgetOf(2000000, 5)) {
		t.Fatalf("pipeline budget = %v", pipeline.Budget)
	}
	if !runnerv1.BudgetsEqual(pipeline.Steps[0].Budget, budgetOf(500000, 0)) || pipeline.Steps[1].Budget != nil {
		t.Fatalf("step budgets = %v, %v", pipeline.Steps[0].Budget, pipeline.Steps[1].Budget)
	}
}

// A pipeline that extends another inherits its budgets unit by unit, and
// sets only the units it names.
func TestBudgetsInheritThroughExtends(t *testing.T) {
	files := validFactory()
	files["pipelines/default.yaml"] = `description: Build.
budget:
  tokens: 2000000
  usd: 5
steps:
  - name: build
    run: make
    budget:
      tokens: 500000
  - name: test
    run: make test
`
	files["pipelines/cheap.yaml"] = `extends: default
budget:
  usd: 1
steps:
  - name: build
    budget:
      usd: 0.5
`
	files["pipelines/same.yaml"] = "extends: default\n"
	loaded, err := FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	cheap := loaded.Pipelines["cheap"]
	if !runnerv1.BudgetsEqual(cheap.Budget, budgetOf(2000000, 1)) || !runnerv1.BudgetsEqual(cheap.Steps[0].Budget, budgetOf(500000, 0.5)) {
		t.Fatalf("budgets = %v, step %v", cheap.Budget, cheap.Steps[0].Budget)
	}
	if loaded.Pipelines["default"].Equal(cheap) {
		t.Fatal("a pipeline with another budget is equal")
	}
	same := loaded.Pipelines["same"]
	if !runnerv1.BudgetsEqual(same.Budget, budgetOf(2000000, 5)) || !runnerv1.BudgetsEqual(same.Steps[0].Budget, budgetOf(500000, 0)) {
		t.Fatalf("budgets = %v, step %v", same.Budget, same.Steps[0].Budget)
	}
}

func TestABudgetThatCapsNothingIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, pipeline, want string }{
		{"empty", "description: B.\nbudget: {}\nsteps:\n  - name: b\n    run: make\n", "budget: give tokens, usd or both"},
		{"negative", "description: B.\nbudget:\n  tokens: -1\nsteps:\n  - name: b\n    run: make\n", "tokens must be from 0 up"},
		{"negative dollars", "description: B.\nsteps:\n  - name: b\n    run: make\n    budget:\n      usd: -2\n", "step b: budget: usd must be"},
		{"unknown unit", "description: B.\nbudget:\n  eur: 3\nsteps:\n  - name: b\n    run: make\n", "unknown key eur"},
		{"on a gate", "description: B.\nsteps:\n  - name: checkout\n    run: x\n  - name: g\n    gate:\n      message: ok?\n    budget:\n      tokens: 1\n  - name: b\n    run: make\n", "only a step that runs a command takes a budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := validFactory()
			files["pipelines/default.yaml"] = tc.pipeline
			if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
