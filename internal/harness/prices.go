package harness

import runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"

func priceOf(prices []runnerv1.Price, model string) (runnerv1.Price, bool) {
	for _, price := range prices {
		if price.Model == model {
			return price, true
		}
	}
	return runnerv1.Price{}, false
}

// costAt is what input tokens, cached of them read from the cache, and output
// tokens cost at price p.
func costAt(p runnerv1.Price, input, cached, output int64) float64 {
	cachedPrice := p.Input
	if p.CachedInput != nil {
		cachedPrice = *p.CachedInput
	}
	cached = min(max(cached, 0), input)
	return (float64(input-cached)*p.Input + float64(cached)*cachedPrice + float64(output)*p.Output) / 1e6
}
