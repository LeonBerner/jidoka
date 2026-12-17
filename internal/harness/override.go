package harness

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Override is what a pipeline, a step, a job or an automation sets in place of
// an agent file's own choice. An empty field leaves the choice as it is.
type Override struct {
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
	// Effort is how hard the model thinks, as one of the harness's levels.
	Effort string `json:"effort,omitempty"`
	// Advisor is a second model the agent may consult.
	Advisor string `json:"advisor,omitempty"`
}

// MergeOverride applies over on top of base. Switching to a different harness
// clears what over does not name itself, so a model, effort or advisor of the
// previous harness is not passed to the new one.
func MergeOverride(base, over Override) Override {
	if over.Harness != "" && over.Harness != base.Harness {
		return over
	}
	if over.Model != "" {
		base.Model = over.Model
	}
	if over.Effort != "" {
		base.Effort = over.Effort
	}
	if over.Advisor != "" {
		base.Advisor = over.Advisor
	}
	return base
}

// TrimOverride drops the spaces around each field.
func TrimOverride(over Override) Override {
	return Override{
		Harness: strings.TrimSpace(over.Harness),
		Model:   strings.TrimSpace(over.Model),
		Effort:  strings.TrimSpace(over.Effort),
		Advisor: strings.TrimSpace(over.Advisor),
	}
}

// ValidateOverride checks what over says by itself. An override cannot switch
// to acp, as it has no command to give. One that names no harness can be
// checked against a harness's options only once it meets an agent, which
// Agent.Override does.
func ValidateOverride(over Override) error {
	if over.Harness != "" {
		spec, known := specOf(over.Harness)
		if known && spec.CommandRequired {
			return fmt.Errorf("an override cannot switch to %s, as it has no command to give", over.Harness)
		}
		if !known {
			return fmt.Errorf("harness must be one of %s, not %q", strings.Join(Names(), ", "), over.Harness)
		}
		return validateOptions(over)
	}
	return validateForm(over)
}

// validateOptions checks a model, effort and advisor against the harness that
// is to run them.
func validateOptions(choice Override) error {
	if err := validateForm(choice); err != nil {
		return err
	}
	spec, _ := specOf(choice.Harness)
	switch {
	case choice.Effort == "" || spec.effortFromAgent:
	case len(spec.efforts) == 0:
		return fmt.Errorf("harness %s has no effort setting", choice.Harness)
	case !slices.Contains(spec.efforts, choice.Effort):
		return fmt.Errorf("effort on harness %s must be one of %s, not %q", choice.Harness, strings.Join(spec.efforts, ", "), choice.Effort)
	}
	if choice.Advisor != "" && !spec.advisor {
		return fmt.Errorf("harness %s has no advisor setting", choice.Harness)
	}
	return nil
}

// modelName is what a model may be called: letters, digits and . _ : / -, as
// in claude-opus-4.5 or openai/gpt-5:latest.
var modelName = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)

// validateModel checks that model, the value of key, is empty or a plain model
// name. A harness passes it as an argument of its own after a flag, so it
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

// effortName is what a level may be called. An acp agent names its own.
var effortName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// validateForm checks how choice is written, whatever harness runs it.
func validateForm(choice Override) error {
	if err := validateModel("model", choice.Model); err != nil {
		return err
	}
	if choice.Effort != "" && !effortName.MatchString(choice.Effort) {
		return fmt.Errorf("effort must be one word in lower case, such as low or high, not %q", choice.Effort)
	}
	return validateModel("advisor", choice.Advisor)
}

// Override returns a copy of the agent with over applied, when the harness it
// ends up on takes the options it ends up with. Switching to a different
// harness also clears the agent file's custom command.
func (a Agent) Override(over Override) (Agent, error) {
	if err := ValidateOverride(over); err != nil {
		return Agent{}, err
	}
	merged := MergeOverride(Override{Harness: a.Harness, Model: a.Model, Effort: a.Effort, Advisor: a.Advisor}, over)
	if err := validateOptions(merged); err != nil {
		return Agent{}, err
	}
	if merged.Harness != a.Harness {
		a.Program, a.Args = "", nil
	}
	a.Harness, a.Model, a.Effort, a.Advisor = merged.Harness, merged.Model, merged.Effort, merged.Advisor
	return a, nil
}
