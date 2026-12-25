package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type Agent struct {
	contract.Agent
	// No agent file sets Prices or Budget: jidoka agent takes them from the run.
	Prices []runnerv1.Price
	Budget *runnerv1.Budget
}

func (a Agent) Run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error)) (int, error) {
	return a.run(ctx, system, prompt, contextTokens, stdout, stderr, usagePath, lookPath, time.Now)
}

func (a Agent) run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error), now func() time.Time) (int, error) {
	if usagePath != "" {
		recordAgent(usagePath, runnerv1.Agent{Name: a.Name, Harness: a.Harness, Model: a.Model, Effort: a.Effort, Advisor: a.Advisor, ContextTokens: contextTokens}, now)
	}
	spec := specs[a.Harness]
	if refusal := a.unpriced(spec); refusal != "" {
		return 1, errors.New(refusal)
	}
	ctx, budget := a.watchBudget(ctx, usagePath)
	defer budget.stop()
	code, err := a.runTurn(ctx, spec, system, prompt, stdout, stderr, usagePath, lookPath, budget.meter, now)
	if over := budget.passed(); over != "" {
		// The stop is what ended the agent, so its exit says it failed and
		// nothing else needs saying.
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		if _, printErr := fmt.Fprintln(stdout, "Stopped: over budget ("+over+")"); printErr != nil && err == nil {
			err = printErr
		}
		return max(code, 1), err
	}
	return code, err
}

func (a Agent) runTurn(ctx context.Context, spec spec, system, prompt string, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error), meter Meter, now func() time.Time) (int, error) {
	if line := spec.effortOverridden(a.Effort, os.Getenv); line != "" {
		if _, err := fmt.Fprintln(stdout, line); err != nil {
			return 1, err
		}
	}
	turn := Request{System: system, Prompt: prompt, Model: a.Model, Effort: a.Effort, Advisor: a.Advisor}
	if program, ok := contract.ACPProgram(a.Harness); ok {
		adapter := acpAdapter{program: a.Program, args: a.Args, title: program + " (ACP)", harness: a.Harness, signIn: program}
		return runACP(ctx, adapter, a.Program, "", turn, stdout, stderr, usagePath, a.Prices, meter, now)
	}
	if adapter, ok := acpAdapters[a.Harness]; ok && a.Program == "" {
		if program, err := lookPath(adapter.program); err == nil {
			adapter.harness = a.Harness
			executable, _ := lookPath(a.Harness)
			return runACP(ctx, adapter, program, executable, turn, stdout, stderr, usagePath, a.Prices, meter, now)
		}
	}
	args, stdin, env := a.command(turn)
	return run(ctx, spec.line.Format, args, env, strings.NewReader(stdin), stdout, stderr, usagePath, a.Prices, meter, now)
}

func (a Agent) command(turn Request) ([]string, string, []string) {
	spec := specs[a.Harness]
	args, stdin := spec.line.Command(turn)
	if a.Program != "" {
		args[0] = a.Program
	}
	return args, stdin, spec.env
}
