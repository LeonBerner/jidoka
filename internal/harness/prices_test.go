package harness

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

var codexPrice = runnerv1.Price{Model: "gpt-5.2-codex", Input: 2, CachedInput: new(0.5), Output: 10}

// A Codex agent reports no cost, so the factory's price for its model gives
// it one, with its cached tokens at their own rate.
func TestAPricedCodexAgentGetsACost(t *testing.T) {
	program := filepath.Join(t.TempDir(), "codex")
	stream := `{"type":"turn.completed","usage":{"input_tokens":1000000,"cached_input_tokens":600000,"output_tokens":100000}}`
	if err := os.WriteFile(program, []byte("#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '"+stream+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	usagePath := filepath.Join(t.TempDir(), UsageFile)
	agent := Agent{Name: "implement", Harness: "codex", Model: "gpt-5.2-codex", Program: program, Prices: []runnerv1.Price{codexPrice}}
	noACP := func(string) (string, error) { return "", errors.New("not found") }
	if code, err := agent.Run(t.Context(), "system", "task", 0, io.Discard, io.Discard, usagePath, noACP); err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	usage := readUsage(usagePath)
	// 400,000 input at $2, 600,000 cached at $0.50 and 100,000 output at $10.
	if math.Abs(usage.Cost-(0.8+0.3+1)) > 1e-9 || usage.CostUnknown {
		t.Fatalf("usage = %+v", usage)
	}
	if cached := usage.Agents[0].CachedInputTokens; cached == nil || *cached != 600000 {
		t.Fatalf("agent = %+v", usage.Agents[0])
	}
}

func TestPriceKeepsWhatItCannotPrice(t *testing.T) {
	prices := []runnerv1.Price{codexPrice, {Model: "claude-opus-5-5", Input: 5, Output: 25}}
	for _, tc := range []struct {
		name   string
		usage  Usage
		models []string
		cost   float64
		known  bool
	}{
		{"the harness's own cost stands", Usage{Cost: 0.1, Input: tokens(1000000), Output: tokens(0)}, []string{"claude-opus-5-5"}, 0.1, true},
		{"a model with no price stays unknown", Usage{CostUnknown: true, Input: tokens(1000000), Output: tokens(0)}, []string{"local-model"}, 0, false},
		{"no split of the tokens stays unknown", Usage{CostUnknown: true, Tokens: 1000000}, []string{"gpt-5.2-codex"}, 0, false},
		{"the model the harness reported comes first", Usage{CostUnknown: true, Input: tokens(1000000), Output: tokens(0)}, []string{"claude-opus-5-5", "gpt-5.2-codex"}, 5, true},
		{"then the model the agent asked for", Usage{CostUnknown: true, Input: tokens(1000000), Output: tokens(0)}, []string{"", "gpt-5.2-codex"}, 2, true},
		{"cached input defaults to the input price", Usage{CostUnknown: true, Input: tokens(1000000), CachedInput: tokens(1000000), Output: tokens(0)}, []string{"claude-opus-5-5"}, 5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage := tc.usage
			price(&usage, prices, tc.models)
			if math.Abs(usage.Cost-tc.cost) > 1e-9 || usage.CostUnknown == tc.known {
				t.Fatalf("usage = %+v, want cost %v, known %v", usage, tc.cost, tc.known)
			}
		})
	}
}
