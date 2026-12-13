package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"go.yaml.in/yaml/v3"
)

// Agent is one agent file, factory/agents/<name>.md: YAML front matter that
// picks the harness and model, then the agent's prompt.
//
//	---
//	harness: codex
//	model: gpt-5-codex
//	---
//	Review the change on this branch...
type Agent struct {
	Name    string
	Harness string
	// Model is the model to ask for. Empty means the harness's default.
	Model string
	// Program replaces the harness's program, such as a full path. The
	// arguments stay the harness's own. Its key in the file is command.
	// An acp agent's command is its program, then Args, split on spaces
	// with no shell, and its Harness is acp:<the program's base name>.
	Program string
	Args    []string
	Prompt  string
}

const fence = "---\n"

// ParseAgent reads an agent file.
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
	if err := ValidateModel(settings.Model); err != nil {
		return Agent{}, err
	}
	if strings.TrimSpace(prompt) == "" {
		return Agent{}, errors.New("the prompt after the front matter is empty")
	}
	agent := Agent{Name: name, Harness: settings.Harness, Model: settings.Model, Program: settings.Command, Prompt: strings.TrimSpace(prompt)}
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

// modelName is what a model may be called: letters, digits and . _ : / -, as
// in claude-opus-4.5 or openai/gpt-5:latest.
var modelName = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)

// ValidateModel checks that model is empty or a plain model name. A harness
// passes the model as its own argument after --model, so a model never starts
// with - and never holds spaces or shell characters.
func ValidateModel(model string) error {
	if model == "" {
		return nil
	}
	if !modelName.MatchString(model) || strings.HasPrefix(model, "-") {
		return fmt.Errorf("model must be letters, digits and . _ : / - and must not start with -, not %q", model)
	}
	return nil
}

// MergeOverride applies an override harness and/or model on top of a base
// harness and model. Switching to a different harness without naming a model
// clears the base model so a model from the previous harness is not passed to
// the new one.
func MergeOverride(baseHarness, baseModel, overHarness, overModel string) (string, string) {
	h, m := baseHarness, baseModel
	if overHarness != "" && overHarness != h {
		h = overHarness
		m = ""
	}
	if overModel != "" {
		m = overModel
	}
	return h, m
}

// Override returns a copy of the agent with harness and/or model replaced.
// When harnessName is non-empty it must pass ValidateOverride; switching to a
// different harness clears the agent file's model and custom command unless
// model is also given.
func (a Agent) Override(harnessName, model string) (Agent, error) {
	if err := ValidateOverride(harnessName); err != nil {
		return Agent{}, err
	}
	if harnessName != "" && harnessName != a.Harness {
		a.Harness = harnessName
		a.Model = ""
		a.Program, a.Args = "", nil
	}
	if model != "" {
		a.Model = model
	}
	return a, nil
}

// Run runs the agent for one turn on system, its instructions, and prompt,
// the task, and returns its exit code. An acp agent's program runs through
// the ACP client. A harness with an ACP adapter runs through it when lookPath
// finds the adapter and the agent file names no command; otherwise the
// harness's command line runs, with its output formatted. When usagePath is
// set, Run records the agent in the step's usage file before it starts, with
// contextTokens, the caller's estimate of what it put into the agent's
// context, and adds what the agent reported when it ends.
func (a Agent) Run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error)) (int, error) {
	return a.run(ctx, system, prompt, contextTokens, stdout, stderr, usagePath, lookPath, time.Now)
}

func (a Agent) run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error), now func() time.Time) (int, error) {
	if usagePath != "" {
		recordAgent(usagePath, runnerv1.Agent{Name: a.Name, Harness: a.Harness, Model: a.Model, ContextTokens: contextTokens}, now)
	}
	turn := Request{System: system, Prompt: prompt, Model: a.Model}
	if program, ok := ACPProgram(a.Harness); ok {
		adapter := acpAdapter{program: a.Program, args: a.Args, title: program + " (ACP)", signIn: program}
		return runACP(ctx, adapter, a.Program, "", turn, stdout, stderr, usagePath, now)
	}
	spec, _ := lookup(a.Harness)
	if adapter, ok := acpAdapters[a.Harness]; ok && a.Program == "" {
		if program, err := lookPath(adapter.program); err == nil {
			// A harness's program has the harness's name.
			executable, _ := lookPath(a.Harness)
			adapter.env = spec.env
			return runACP(ctx, adapter, program, executable, turn, stdout, stderr, usagePath, now)
		}
	}
	args, stdin, env := a.command(turn)
	return run(ctx, spec.line.Format, args, env, strings.NewReader(stdin), stdout, stderr, usagePath, now)
}

// command is the agent's argv, stdin and the environment it adds, as
// KEY=value, for one turn on its harness's own command line.
func (a Agent) command(turn Request) (args []string, stdin string, env []string) {
	spec, _ := lookup(a.Harness)
	args, stdin = spec.line.Command(turn)
	if a.Program != "" {
		args[0] = a.Program
	}
	return args, stdin, spec.env
}
