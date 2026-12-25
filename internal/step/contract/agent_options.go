package contract

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

type AgentOptions = runnerv1.AgentOptions

// AgentOptionChanges says what a person changes about saved options. A nil option keeps the saved
// one, and an empty option clears it.
type AgentOptionChanges struct {
	Harness, Model, Effort, Advisor *string
}

// Apply puts the changes on top of base. The model, the effort and the advisor belong to their
// harness, so another harness clears them.
func (c AgentOptionChanges) Apply(base AgentOptions) AgentOptions {
	if c.Harness != nil && *c.Harness != base.Harness {
		base = AgentOptions{Harness: *c.Harness}
	}
	replace(&base.Model, c.Model)
	replace(&base.Effort, c.Effort)
	replace(&base.Advisor, c.Advisor)
	return base
}

func replace(value, with *string) {
	if with != nil {
		*value = *with
	}
}

// MergeAgentOptions puts over on top of base. An empty option of over keeps that of base.
func MergeAgentOptions(base, over AgentOptions) AgentOptions {
	return AgentOptionChanges{
		Harness: nonEmpty(over.Harness), Model: nonEmpty(over.Model), Effort: nonEmpty(over.Effort), Advisor: nonEmpty(over.Advisor),
	}.Apply(base)
}

func nonEmpty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func TrimAgentOptions(options AgentOptions) AgentOptions {
	for _, option := range options.EachOption() {
		*option.Value = strings.TrimSpace(*option.Value)
	}
	return options
}

// An agent file is one flat struct with no name, because the error for an unknown key prints its type.
type agentFile = struct {
	Harness string `yaml:"harness"`
	Model   string `yaml:"model"`
	Effort  string `yaml:"effort"`
	Advisor string `yaml:"advisor"`
	Command string `yaml:"command"`
}

func agentFileOptions(file agentFile) AgentOptions {
	return AgentOptions{Harness: file.Harness, Model: file.Model, Effort: file.Effort, Advisor: file.Advisor}
}

// AgentOptionNames lists the options for a message, such as "harness, model, effort or advisor".
func AgentOptionNames(conjunction string) string {
	return listOptions(conjunction, func(name string) string { return name })
}

func AgentOptionVariables(conjunction string) string { return listOptions(conjunction, optionVariable) }

func listOptions(conjunction string, word func(name string) string) string {
	var words []string
	for _, option := range new(AgentOptions).EachOption() {
		words = append(words, word(option.Name))
	}
	last := len(words) - 1
	return strings.Join(words[:last], ", ") + " " + conjunction + " " + words[last]
}

func optionVariable(name string) string { return VariablePrefix + strings.ToUpper(name) }

// EncodeAgentOptions writes the options as a column of a database keeps them. No options are "".
func EncodeAgentOptions(options AgentOptions) (string, error) {
	if options == (AgentOptions{}) {
		return "", nil
	}
	encoded, err := json.Marshal(options)
	return string(encoded), err
}

func DecodeAgentOptions(column string) (AgentOptions, error) {
	var options AgentOptions
	if column == "" {
		return options, nil
	}
	if err := json.Unmarshal([]byte(column), &options); err != nil {
		return AgentOptions{}, fmt.Errorf("decode the agent options: %w", err)
	}
	return options, nil
}

type Variable struct{ Name, Value string }

// AgentOptionEnvironment returns the variable of every option, such as JIDOKA_HARNESS. An empty one
// is there too, so that a step does not inherit the runner's own.
func AgentOptionEnvironment(options AgentOptions) []Variable {
	var environment []Variable
	for _, option := range options.EachOption() {
		environment = append(environment, Variable{optionVariable(option.Name), *option.Value})
	}
	return environment
}

func AgentOptionsFrom(getenv func(string) string) AgentOptions {
	var options AgentOptions
	for _, option := range options.EachOption() {
		*option.Value = strings.TrimSpace(getenv(optionVariable(option.Name)))
	}
	return options
}

// An override cannot switch to acp, as it has no command to give.
func ValidateAgentOptions(over AgentOptions) error {
	if over.Harness != "" {
		known, ok := harnessOf(over.Harness)
		if ok && known.CommandRequired {
			return fmt.Errorf("an override cannot switch to %s, as it has no command to give", over.Harness)
		}
		if !ok {
			return fmt.Errorf("harness must be one of %s, not %q", strings.Join(HarnessNames(), ", "), over.Harness)
		}
		return validateForHarness(over)
	}
	return validateForm(over)
}
func validateForHarness(choice AgentOptions) error {
	if err := validateForm(choice); err != nil {
		return err
	}
	known, _ := harnessOf(choice.Harness)
	switch {
	case choice.Effort == "" || known.effortFromAgent:
	case len(known.Efforts) == 0:
		return fmt.Errorf("harness %s has no effort setting", choice.Harness)
	case !slices.Contains(known.Efforts, choice.Effort):
		return fmt.Errorf("effort on harness %s must be one of %s, not %q", choice.Harness, strings.Join(known.Efforts, ", "), choice.Effort)
	}
	if choice.Advisor != "" && !known.Advisor {
		return fmt.Errorf("harness %s has no advisor setting", choice.Harness)
	}
	return nil
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)

// A harness passes the model as an argument of its own after a flag. So it
// never starts with - and never holds spaces or shell characters.
func validateModel(key, model string) error {
	if model == "" {
		return nil
	}
	if !modelName.MatchString(model) || strings.HasPrefix(model, "-") {
		return fmt.Errorf("%s must be letters, digits and . _ : / - and must not start with -, not %q", key, model)
	}
	return nil
}

var effortName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func validateForm(choice AgentOptions) error {
	if err := validateModel("model", choice.Model); err != nil {
		return err
	}
	if choice.Effort != "" && !effortName.MatchString(choice.Effort) {
		return fmt.Errorf("effort must be one word in lower case, such as low or high, not %q", choice.Effort)
	}
	return validateModel("advisor", choice.Advisor)
}

// Switching to a different harness also clears the agent file's custom command.
func (a Agent) WithOptions(over AgentOptions) (Agent, error) {
	if err := ValidateAgentOptions(over); err != nil {
		return Agent{}, err
	}
	merged := MergeAgentOptions(a.AgentOptions, over)
	if err := validateForHarness(merged); err != nil {
		return Agent{}, err
	}
	if merged.Harness != a.Harness {
		a.Program, a.Args = "", nil
	}
	a.AgentOptions = merged
	return a, nil
}
