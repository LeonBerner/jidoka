package contract

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Agent struct {
	Name    string
	Harness string
	Model   string
	Effort  string
	Advisor string
	// Program's key in the agent file is command.
	Program string
	Args    []string
	Prompt  string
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
	known, ok := lookupHarness(settings.Harness)
	if !ok {
		names := make([]string, 0, len(harnesses))
		for _, each := range harnesses {
			names = append(names, each.Name)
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
	if known.CommandRequired {
		command := strings.Fields(settings.Command)
		if len(command) == 0 {
			return Agent{}, fmt.Errorf("harness %s needs command:, the program that runs the agent and the arguments that make it speak ACP", known.Name)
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
