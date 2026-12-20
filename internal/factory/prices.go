package factory

import (
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
)

// pricesFile is the factory's price table: what each model's tokens cost, in
// US dollars per million tokens. The table names each model as its harness
// reports it. A model left out has no price.
const pricesFile = "prices.yaml"

func parsePrices(body string) ([]runnerv1.Price, error) {
	var table struct {
		Prices []struct {
			Model       string   `yaml:"model"`
			Input       *float64 `yaml:"input"`
			CachedInput *float64 `yaml:"cached_input"`
			Output      *float64 `yaml:"output"`
		} `yaml:"prices"`
	}
	if err := config.DecodeStrict(pricesFile, []byte(body), &table); err != nil {
		return nil, err
	}
	prices := make([]runnerv1.Price, 0, len(table.Prices))
	var problems []error
	for _, row := range table.Prices {
		if row.Model != "" && (row.Input == nil || row.Output == nil) {
			problems = append(problems, fmt.Errorf("%s: give both input and output", row.Model))
			continue
		}
		price := runnerv1.Price{Model: row.Model, CachedInput: row.CachedInput}
		if row.Input != nil {
			price.Input = *row.Input
		}
		if row.Output != nil {
			price.Output = *row.Output
		}
		prices = append(prices, price)
	}
	problems = append(problems, runnerv1.ValidatePrices(prices))
	if err := errors.Join(problems...); err != nil {
		return nil, err
	}
	return prices, nil
}
