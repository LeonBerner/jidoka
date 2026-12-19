package factory

import (
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const pricesYAML = `# US dollars per million tokens.
prices:
  - model: gpt-5.2-codex
    input: 1.25
    cached_input: 0.125
    output: 10
  - model: local-coder
    input: 0
    output: 0
`

// prices.yaml is a source of the factory, so a run's snapshot holds it and a
// reload never reprices a queued run.
func TestPricesLoadIntoTheFactoryAndItsSources(t *testing.T) {
	files := validFactory()
	files["prices.yaml"] = pricesYAML
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	want := []runnerv1.Price{
		{Model: "gpt-5.2-codex", Input: 1.25, CachedInput: new(0.125), Output: 10},
		{Model: "local-coder"},
	}
	if !reflect.DeepEqual(loaded.Prices, want) {
		t.Fatalf("prices = %+v", loaded.Prices)
	}
	if loaded.Sources["prices.yaml"] != pricesYAML {
		t.Fatalf("sources = %v", loaded.Sources)
	}
	if _, carried := loaded.Files["prices.yaml"]; carried {
		t.Fatal("prices.yaml is carried as a file every step reads")
	}
	rebuilt, err := FromSources(loaded.Sources)
	if err != nil || !reflect.DeepEqual(rebuilt.Prices, want) {
		t.Fatalf("rebuilt prices = %+v, err = %v", rebuilt.Prices, err)
	}
}

func TestAFactoryWithNoPricesLoads(t *testing.T) {
	loaded, err := Load(writeFiles(t, validFactory()))
	if err != nil || loaded.Prices != nil {
		t.Fatalf("prices = %+v, err = %v", loaded.Prices, err)
	}
}

func TestPricesThatCannotPriceAreRefused(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"negative", "prices:\n  - model: m\n    input: -1\n    output: 1\n", "prices.yaml: m: input must be a number of dollars from 0 up"},
		{"duplicate", "prices:\n  - model: m\n    input: 1\n    output: 1\n  - model: m\n    input: 2\n    output: 2\n", "m is priced twice"},
		{"no output", "prices:\n  - model: m\n    input: 1\n", "m: give both input and output"},
		{"no model", "prices:\n  - input: 1\n    output: 1\n", "a price names no model"},
		{"unknown key", "prices:\n  - model: m\n    input: 1\n    output: 1\n    currency: EUR\n", "unknown key currency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := validFactory()
			files["prices.yaml"] = tc.body
			for _, load := range []func() error{
				func() error { _, err := Load(writeFiles(t, files)); return err },
				func() error { _, err := FromSources(files); return err },
			} {
				if err := load(); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want %q", err, tc.want)
				}
			}
		})
	}
}
