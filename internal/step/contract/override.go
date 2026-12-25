package contract

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// An empty field leaves the agent file's choice as it is.
type Override struct {
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Advisor string `json:"advisor,omitempty"`
}

// Switching to a different harness clears what over does not name itself. So a
// model, effort or advisor of the previous harness is not passed to the new one.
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

func TrimOverride(over Override) Override {
	return Override{
		Harness: strings.TrimSpace(over.Harness),
		Model:   strings.TrimSpace(over.Model),
		Effort:  strings.TrimSpace(over.Effort),
		Advisor: strings.TrimSpace(over.Advisor),
	}
}

// An override cannot switch to acp, as it has no command to give.
func ValidateOverride(over Override) error {
	if over.Harness != "" {
		known, ok := harnessOf(over.Harness)
		if ok && known.CommandRequired {
			return fmt.Errorf("an override cannot switch to %s, as it has no command to give", over.Harness)
		}
		if !ok {
			return fmt.Errorf("harness must be one of %s, not %q", strings.Join(HarnessNames(), ", "), over.Harness)
		}
		return validateOptions(over)
	}
	return validateForm(over)
}

func validateOptions(choice Override) error {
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

func validateForm(choice Override) error {
	if err := validateModel("model", choice.Model); err != nil {
		return err
	}
	if choice.Effort != "" && !effortName.MatchString(choice.Effort) {
		return fmt.Errorf("effort must be one word in lower case, such as low or high, not %q", choice.Effort)
	}
	return validateModel("advisor", choice.Advisor)
}

// Switching to a different harness also clears the agent file's custom command.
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
