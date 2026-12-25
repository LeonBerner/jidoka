package runnerv1

import (
	"errors"
	"fmt"
	"math"
)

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
