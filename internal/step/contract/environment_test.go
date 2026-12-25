package contract

import (
	"strings"
	"testing"
)

func TestParsePricesReadsWhatTheRunnerSets(t *testing.T) {
	prices, err := ParsePrices(`[{"model":"m","input":2,"cached_input":0.5,"output":10}]`)
	if err != nil || len(prices) != 1 || prices[0].Model != "m" || prices[0].Input != 2 || prices[0].CachedInput == nil || *prices[0].CachedInput != 0.5 || prices[0].Output != 10 {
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
