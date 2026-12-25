package config

import (
	"math"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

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
