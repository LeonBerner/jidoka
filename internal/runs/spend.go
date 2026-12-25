package runs

// Spend is what was spent: every token, and the dollars of the agents whose
// cost is known.
type Spend struct {
	Tokens int64
	USD    float64
}

func (s Spend) Add(more Spend) Spend {
	return Spend{Tokens: s.Tokens + more.Tokens, USD: s.USD + more.USD}
}
