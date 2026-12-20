package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"go.yaml.in/yaml/v3"
)

// Agent is one agent file, factory/agents/<name>.md: YAML front matter that
// picks the harness, model, effort and advisor, then the agent's prompt.
//
//	---
//	harness: codex
//	model: gpt-5-codex
//	effort: high
//	---
//	Review the change on this branch...
type Agent struct {
	Name    string
	Harness string
	// Model is the model to ask for. Empty means the harness's default.
	Model string
	// Effort is how hard the model thinks, as one of the harness's levels,
	// and Advisor a second model the agent may consult. Empty leaves each to
	// the harness.
	Effort  string
	Advisor string
	// Program replaces the harness's program, such as a full path. The
	// arguments stay the harness's own. Its key in the file is command.
	// An acp agent's command is its program, then Args, split on spaces
	// with no shell, and its Harness is acp:<the program's base name>.
	Program string
	Args    []string
	Prompt  string
	// Prices price what the agent spent when its harness reports no cost,
	// and Budget is what the step it runs in may still spend. No agent file
	// sets them: jidoka agent takes them from the run.
	Prices []runnerv1.Price
	Budget *runnerv1.Budget
}

const fence = "---\n"

func ParseAgent(name, body string) (Agent, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if !strings.HasPrefix(body, fence) {
		return Agent{}, errors.New("must start with --- YAML front matter that names its harness")
	}
	front, prompt, found := strings.Cut(strings.TrimPrefix(body, fence), "\n"+fence)
	if !found {
		front, found = strings.CutSuffix(strings.TrimPrefix(body, fence), "\n---")
		if !found {
			return Agent{}, errors.New("front matter is not closed with ---")
		}
		prompt = ""
	}
	var settings struct {
		Harness string `yaml:"harness"`
		Model   string `yaml:"model"`
		Effort  string `yaml:"effort"`
		Advisor string `yaml:"advisor"`
		Command string `yaml:"command"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(front)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&settings); err != nil && !errors.Is(err, io.EOF) {
		return Agent{}, fmt.Errorf("front matter: %w", err)
	}
	spec, ok := lookup(settings.Harness)
	if !ok {
		names := make([]string, 0, len(specs))
		for _, spec := range specs {
			names = append(names, spec.Name)
		}
		return Agent{}, fmt.Errorf("harness must be one of %s, not %q", strings.Join(names, ", "), settings.Harness)
	}
	if err := validateOptions(Override{Harness: settings.Harness, Model: settings.Model, Effort: settings.Effort, Advisor: settings.Advisor}); err != nil {
		return Agent{}, err
	}
	if strings.TrimSpace(prompt) == "" {
		return Agent{}, errors.New("the prompt after the front matter is empty")
	}
	agent := Agent{Name: name, Harness: settings.Harness, Model: settings.Model, Effort: settings.Effort, Advisor: settings.Advisor, Program: settings.Command, Prompt: strings.TrimSpace(prompt)}
	if spec.CommandRequired {
		command := strings.Fields(settings.Command)
		if len(command) == 0 {
			return Agent{}, fmt.Errorf("harness %s needs command:, the program that runs the agent and the arguments that make it speak ACP", spec.Name)
		}
		agent.Harness, agent.Program = ACPHarness(filepath.Base(command[0])), command[0]
		if len(command) > 1 {
			agent.Args = command[1:]
		}
		if err := ValidateRunnerHarness(agent.Harness); err != nil {
			return Agent{}, fmt.Errorf("command: %w", err)
		}
	}
	return agent, nil
}

// Run runs the agent for one turn on system, its instructions, and prompt,
// the task, and returns its exit code. An acp agent's program runs through
// the ACP client.
//
// A harness with an ACP adapter runs through it when lookPath finds the
// adapter and the agent file names no command. Otherwise the harness's
// command line runs, with its output formatted. When usagePath is set, Run
// records the agent in the step's usage file before it starts. The
// record holds contextTokens, the caller's estimate of what it put into the
// agent's context. When the agent ends, Run adds what the agent reported.
func (a Agent) Run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error)) (int, error) {
	return a.run(ctx, system, prompt, contextTokens, stdout, stderr, usagePath, lookPath, time.Now)
}

func (a Agent) run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error), now func() time.Time) (int, error) {
	if usagePath != "" {
		recordAgent(usagePath, runnerv1.Agent{Name: a.Name, Harness: a.Harness, Model: a.Model, Effort: a.Effort, Advisor: a.Advisor, ContextTokens: contextTokens}, now)
	}
	spec, _ := specOf(a.Harness)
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

func (a Agent) runTurn(ctx context.Context, spec Spec, system, prompt string, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error), meter Meter, now func() time.Time) (int, error) {
	if line := spec.effortOverridden(a.Effort, os.Getenv); line != "" {
		if _, err := fmt.Fprintln(stdout, line); err != nil {
			return 1, err
		}
	}
	turn := Request{System: system, Prompt: prompt, Model: a.Model, Effort: a.Effort, Advisor: a.Advisor}
	if program, ok := ACPProgram(a.Harness); ok {
		adapter := acpAdapter{program: a.Program, args: a.Args, title: program + " (ACP)", harness: a.Harness, signIn: program}
		return runACP(ctx, adapter, a.Program, "", turn, stdout, stderr, usagePath, a.Prices, meter, now)
	}
	if adapter, ok := acpAdapters[a.Harness]; ok && a.Program == "" {
		if program, err := lookPath(adapter.program); err == nil {
			adapter.harness = a.Harness
			// A harness's program has the harness's name.
			executable, _ := lookPath(a.Harness)
			return runACP(ctx, adapter, program, executable, turn, stdout, stderr, usagePath, a.Prices, meter, now)
		}
	}
	args, stdin, env := a.command(turn)
	return run(ctx, spec.line.Format, args, env, strings.NewReader(stdin), stdout, stderr, usagePath, a.Prices, meter, now)
}

// command is the agent's argv, stdin and the environment it adds, for one
// turn on its harness's own command line.
func (a Agent) command(turn Request) ([]string, string, []string) {
	spec, _ := lookup(a.Harness)
	args, stdin := spec.line.Command(turn)
	if a.Program != "" {
		args[0] = a.Program
	}
	return args, stdin, spec.env
}
