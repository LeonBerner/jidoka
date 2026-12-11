package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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
	Program string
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
	if _, ok := Find(settings.Harness); !ok {
		return Agent{}, fmt.Errorf("harness must be one of %s, not %q", strings.Join(Names(), ", "), settings.Harness)
	}
	if err := ValidateModel(settings.Model); err != nil {
		return Agent{}, err
	}
	if strings.TrimSpace(prompt) == "" {
		return Agent{}, errors.New("the prompt after the front matter is empty")
	}
	return Agent{Name: name, Harness: settings.Harness, Model: settings.Model, Program: settings.Command, Prompt: strings.TrimSpace(prompt)}, nil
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
// When harnessName is non-empty it must name a known harness; switching to a
// different harness clears the agent file's model and custom command unless
// model is also given.
func (a Agent) Override(harnessName, model string) (Agent, error) {
	if harnessName != "" {
		if _, ok := Find(harnessName); !ok {
			return Agent{}, fmt.Errorf("harness must be one of %s, not %q", strings.Join(Names(), ", "), harnessName)
		}
		if harnessName != a.Harness {
			a.Harness = harnessName
			a.Model = ""
			a.Program = ""
		}
	}
	if model != "" {
		a.Model = model
	}
	return a, nil
}

// Run runs the agent for one turn on system, its instructions, and prompt,
// the task, and returns its exit code. A harness with an ACP adapter runs
// through it when lookPath finds the adapter and the agent file names no
// command; otherwise the harness's command line runs, with its output
// formatted. When usagePath is set, Run records the agent in the step's usage
// file before it starts, with contextTokens, the caller's estimate of what it
// put into the agent's context, and adds what the agent reported when it ends.
func (a Agent) Run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error)) (int, error) {
	return a.run(ctx, system, prompt, contextTokens, stdout, stderr, usagePath, lookPath, time.Now)
}

func (a Agent) run(ctx context.Context, system, prompt string, contextTokens int64, stdout, stderr io.Writer, usagePath string, lookPath func(string) (string, error), now func() time.Time) (int, error) {
	if usagePath != "" {
		recordAgent(usagePath, runnerv1.Agent{Name: a.Name, Harness: a.Harness, Model: a.Model, ContextTokens: contextTokens}, now)
	}
	turn := Request{System: system, Prompt: prompt, Model: a.Model}
	if adapter, ok := acpAdapters[a.Harness]; ok && a.Program == "" {
		if program, err := lookPath(adapter.program); err == nil {
			// A harness's program has the harness's name.
			executable, _ := lookPath(a.Harness)
			return runACP(ctx, adapter, program, executable, turn, stdout, stderr, usagePath, now)
		}
	}
	found, _ := Find(a.Harness)
	args, stdin := a.command(turn)
	return run(ctx, found.Format, args, strings.NewReader(stdin), stdout, stderr, usagePath, now)
}

// command is the agent's argv and stdin for one turn on its harness's own
// command line.
func (a Agent) command(turn Request) ([]string, string) {
	found, _ := Find(a.Harness)
	args, stdin := found.Command(turn)
	if a.Program != "" {
		args[0] = a.Program
	}
	return args, stdin
}
