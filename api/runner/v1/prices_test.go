package runnerv1

import (
	"math"
	"strings"
	"testing"
)

func TestValidatePricesRefusesWhatCannotPrice(t *testing.T) {
	for _, tc := range []struct {
		prices []Price
		want   string
	}{
		{[]Price{{Input: 1, Output: 1}}, "names no model"},
		{[]Price{{Model: "m", Input: -1, Output: 1}}, "m: input must be"},
		{[]Price{{Model: "m", Input: 1, CachedInput: new(math.NaN()), Output: 1}}, "m: cached_input must be"},
		{[]Price{{Model: "m", Input: 1, Output: math.Inf(1)}}, "m: output must be"},
		{[]Price{{Model: "m", Input: 1, Output: 1}, {Model: "m", Input: 2, Output: 2}}, "m is priced twice"},
	} {
		if err := ValidatePrices(tc.prices); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidatePrices(%+v) = %v, want %q", tc.prices, err, tc.want)
		}
	}
	if err := ValidatePrices([]Price{{Model: "m", Input: 0, Output: 0}}); err != nil {
		t.Errorf("a free model: %v", err)
	}
}

func TestParsePricesReadsWhatTheRunnerSets(t *testing.T) {
	prices, err := ParsePrices(`[{"model":"m","input":2,"cached_input":0.5,"output":10}]`)
	if err != nil || len(prices) != 1 || prices[0].Cost(1e6, 5e5, 1e5) != 1+0.25+1 {
		t.Fatalf("prices = %+v, err = %v", prices, err)
	}
	if prices, err := ParsePrices(""); err != nil || prices != nil {
		t.Fatalf("empty: prices = %+v, err = %v", prices, err)
	}
	for _, bad := range []string{"not json", `[{"model":"m","input":-1,"output":1}]`} {
		if _, err := ParsePrices(bad); err == nil || !strings.Contains(err.Error(), PricesEnv) {
			t.Errorf("ParsePrices(%q) = %v", bad, err)
		}
	}
}
