package factory

import (
	"math"
	"slices"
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
	if !BudgetsEqual(pipeline.Budget, budgetOf(2000000, 5)) {
		t.Fatalf("pipeline budget = %v", pipeline.Budget)
	}
	if !BudgetsEqual(pipeline.Steps[0].Budget, budgetOf(500000, 0)) || pipeline.Steps[1].Budget != nil {
		t.Fatalf("step budgets = %v, %v", pipeline.Steps[0].Budget, pipeline.Steps[1].Budget)
	}
}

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
	if !BudgetsEqual(cheap.Budget, budgetOf(2000000, 1)) || !BudgetsEqual(cheap.Steps[0].Budget, budgetOf(500000, 0.5)) {
		t.Fatalf("budgets = %v, step %v", cheap.Budget, cheap.Steps[0].Budget)
	}
	if loaded.Pipelines["default"].Equal(cheap) {
		t.Fatal("a pipeline with another budget is equal")
	}
	same := loaded.Pipelines["same"]
	if !BudgetsEqual(same.Budget, budgetOf(2000000, 5)) || !BudgetsEqual(same.Steps[0].Budget, budgetOf(500000, 0)) {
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

func TestAnAutomationFileSetsABudgetAndADailyBudget(t *testing.T) {
	files := validFactory()
	files["automations/nightly.md"] = "---\nrepo: owner/repo\npipeline: default\nbudget:\n  tokens: 300000\ndaily_budget:\n  usd: 20\n---\nTidy up.\n"
	loaded, err := FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	automation := loaded.Automations[slices.IndexFunc(loaded.Automations, func(a Automation) bool { return a.Name == "nightly" })]
	if !BudgetsEqual(automation.Budget, budgetOf(300000, 0)) || !BudgetsEqual(automation.DailyBudget, budgetOf(0, 20)) {
		t.Fatalf("budget = %v, daily budget = %v", automation.Budget, automation.DailyBudget)
	}
	for body, want := range map[string]string{
		"budget: {}":              "budget: give tokens, usd or both",
		"daily_budget: {usd: -1}": "daily_budget: usd must be",
	} {
		files["automations/nightly.md"] = "---\nrepo: owner/repo\npipeline: default\n" + body + "\n---\nTidy up.\n"
		if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}

func TestSavedBudgetsAreKept(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()
	saved, err := store.CreateAutomation(ctx, Automation{Name: "nightly", Repo: "owner/app", Pipeline: "default", Prompt: "Tidy.", Budget: budgetOf(1000, 0), DailyBudget: budgetOf(0, 7.5)})
	if err != nil {
		t.Fatal(err)
	}
	if !BudgetsEqual(saved.Budget, budgetOf(1000, 0)) || !BudgetsEqual(saved.DailyBudget, budgetOf(0, 7.5)) {
		t.Fatalf("saved = %+v", saved)
	}
	if _, err := store.UpdateAutomation(ctx, Automation{Name: "nightly", Repo: "owner/app", Pipeline: "default", Prompt: "Tidy.", Budget: &runnerv1.Budget{}}); err == nil {
		t.Fatal("an automation whose budget caps nothing was saved")
	}

	if err := store.AddProject(ctx, "owner/web", "octo"); err != nil {
		t.Fatal(err)
	}
	if found, err := store.UpdateProject(ctx, "Owner/Web", setDailyBudget(budgetOf(0, 50)), anyProjects); err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	projects, err := store.Projects(ctx)
	if err != nil || len(projects) != 1 || !BudgetsEqual(projects[0].DailyBudget, budgetOf(0, 50)) {
		t.Fatalf("projects = %+v, err = %v", projects, err)
	}
	if found, err := store.UpdateProject(ctx, "owner/web", setDailyBudget(nil), anyProjects); err != nil || !found {
		t.Fatalf("clearing: found = %v, err = %v", found, err)
	}
	if projects, _ := store.Projects(ctx); projects[0].DailyBudget != nil {
		t.Fatalf("daily budget after clearing = %v", projects[0].DailyBudget)
	}
	if found, err := store.UpdateProject(ctx, "owner/other", setDailyBudget(budgetOf(0, 1)), anyProjects); err != nil || found {
		t.Fatalf("a repository the app did not add: found = %v, err = %v", found, err)
	}
}

func TestCheckBudgetTakesOnlyABudgetThatCapsSomething(t *testing.T) {
	for _, test := range []struct {
		name   string
		budget *runnerv1.Budget
		want   string
	}{
		{"left out", nil, ""},
		{"tokens", &runnerv1.Budget{Tokens: new(int64(1))}, ""},
		{"dollars", &runnerv1.Budget{USD: new(0.5)}, ""},
		{"both at zero", &runnerv1.Budget{Tokens: new(int64(0)), USD: new(0.0)}, ""},
		{"empty", &runnerv1.Budget{}, "daily_budget: give tokens, usd or both, or leave it out"},
		{"negative tokens", &runnerv1.Budget{Tokens: new(int64(-1))}, "daily_budget: tokens must be from 0 up"},
		{"dollars that are no number", &runnerv1.Budget{USD: new(math.NaN())}, "daily_budget: usd must be"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := CheckBudget("daily_budget", test.budget)
			if (err == nil) != (test.want == "") || (err != nil && !strings.HasPrefix(err.Error(), test.want)) {
				t.Fatalf("CheckBudget = %v, want %q", err, test.want)
			}
		})
	}
}
