package runnerv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// PricesEnv names the variable that carries a run's Prices to its steps, as
// JSON. With it, jidoka agent can price what an agent spent when its harness
// reports no cost.
const PricesEnv = "JIDOKA_PRICES"

// Price is what one model's tokens cost, in US dollars per million tokens.
// Model is the model's name as the harness reports it. CachedInput is the
// price of an input token read from the provider's cache, and nil means
// Input's.
type Price struct {
	Model       string   `json:"model"`
	Input       float64  `json:"input"`
	CachedInput *float64 `json:"cached_input,omitempty"`
	Output      float64  `json:"output"`
}

// ValidatePrices refuses a price with no model, a price below zero or not a
// number, and a model priced twice.
func ValidatePrices(prices []Price) error {
	seen := map[string]bool{}
	var problems []error
	for _, price := range prices {
		if price.Model == "" {
			problems = append(problems, errors.New("a price names no model"))
			continue
		}
		if seen[price.Model] {
			problems = append(problems, fmt.Errorf("%s is priced twice: keep one", price.Model))
		}
		seen[price.Model] = true
		for _, field := range []struct {
			name  string
			value *float64
		}{{"input", &price.Input}, {"cached_input", price.CachedInput}, {"output", &price.Output}} {
			if field.value != nil && !validPrice(*field.value) {
				problems = append(problems, fmt.Errorf("%s: %s must be a number of dollars from 0 up, not %v", price.Model, field.name, *field.value))
			}
		}
	}
	return errors.Join(problems...)
}

func validPrice(value float64) bool {
	return value >= 0 && !math.IsInf(value, 0) && !math.IsNaN(value)
}

// PriceOf finds model's price.
func PriceOf(prices []Price, model string) (Price, bool) {
	for _, price := range prices {
		if price.Model == model {
			return price, true
		}
	}
	return Price{}, false
}

// Cost is what input tokens, cached of them read from the cache, and output
// tokens cost at this price.
func (p Price) Cost(input, cached, output int64) float64 {
	cachedPrice := p.Input
	if p.CachedInput != nil {
		cachedPrice = *p.CachedInput
	}
	cached = min(max(cached, 0), input)
	return (float64(input-cached)*p.Input + float64(cached)*cachedPrice + float64(output)*p.Output) / 1e6
}

// ParsePrices reads the prices PricesEnv carries. Empty is no prices.
func ParsePrices(value string) ([]Price, error) {
	if value == "" {
		return nil, nil
	}
	var prices []Price
	if err := json.Unmarshal([]byte(value), &prices); err != nil {
		return nil, fmt.Errorf("%s: %w", PricesEnv, err)
	}
	if err := ValidatePrices(prices); err != nil {
		return nil, fmt.Errorf("%s: %w", PricesEnv, err)
	}
	return prices, nil
}
