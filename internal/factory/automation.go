package factory

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/step/contract"
	"github.com/LeonBerner/jidoka/internal/strictyaml"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

type Automation struct {
	Name                  string `yaml:"-"`
	Repo                  string `yaml:"repo"`
	BaseBranch            string `yaml:"base_branch"`
	Pipeline              string `yaml:"pipeline"`
	contract.AgentOptions `yaml:",inline"`
	RunsOn                []string          `yaml:"runs_on"`
	Vars                  map[string]string `yaml:"vars"`
	Prompt                string            `yaml:"-"`
	Schedule              string            `yaml:"schedule"`
	Timezone              string            `yaml:"timezone"`
	// Budget replaces the pipeline's budget unit by unit. DailyBudget caps all
	// the automation's runs in a UTC day.
	Budget      *runnerv1.Budget `yaml:"budget"`
	DailyBudget *runnerv1.Budget `yaml:"daily_budget"`
	Saved       bool             `yaml:"-"`
	// CreatedBy is the user the automation acts for. It is empty for one from a
	// file and for one saved with a token made on the host.
	CreatedBy string `yaml:"-"`
}

// Check returns the automation in the form that Jidoka keeps, and leaves what
// depends on the factory and the projects to CheckAutomation.
func (a Automation) Check() (Automation, error) {
	if !ValidName(a.Name) {
		return Automation{}, errors.New("name must start with a letter or digit and contain only letters, digits, hyphens and underscores")
	}
	a.Pipeline = strings.TrimSpace(a.Pipeline)
	if a.Repo == "" || a.Pipeline == "" {
		return Automation{}, errors.New("repo and pipeline are required")
	}
	if err := runnerv1.ValidateBaseBranch(a.BaseBranch); err != nil {
		return Automation{}, err
	}
	a.AgentOptions = contract.TrimAgentOptions(a.AgentOptions)
	if err := contract.ValidateAgentOptions(a.AgentOptions); err != nil {
		return Automation{}, err
	}
	var err error
	if a.RunsOn, err = runnerv1.NormalizeLabels(a.RunsOn); err != nil {
		return Automation{}, fmt.Errorf("runs_on: %w", err)
	}
	if len(a.Vars) == 0 {
		a.Vars = nil
	}
	if a.Prompt = strings.TrimSpace(a.Prompt); a.Prompt == "" {
		return Automation{}, errors.New("prompt is empty")
	}
	a.Schedule, a.Timezone = strings.TrimSpace(a.Schedule), strings.TrimSpace(a.Timezone)
	if a.Schedule != "" {
		cron, err := a.Cron()
		if err != nil {
			return Automation{}, err
		}
		a.Schedule = cron.Expression()
	} else if a.Timezone != "" {
		return Automation{}, errors.New("timezone requires schedule")
	}
	if err := config.CheckBudget("budget", a.Budget); err != nil {
		return Automation{}, err
	}
	if err := config.CheckBudget("daily_budget", a.DailyBudget); err != nil {
		return Automation{}, err
	}
	return a, nil
}

func (a Automation) Cron() (*triggers.Cron, error) {
	return triggers.ParseCron(a.Schedule, a.Timezone)
}

func (f *Factory) CheckAutomation(a Automation, repositories []string) error {
	return errors.Join(f.automationProblems(a, repositories)...)
}

func (f *Factory) automationProblems(a Automation, repositories []string) []error {
	var problems []error
	if !slices.ContainsFunc(repositories, func(listed string) bool { return strings.EqualFold(listed, a.Repo) }) {
		problems = append(problems, fmt.Errorf("repository %q is not connected. List it in config.yaml (github.repositories or forges), or add it in Settings for an automation that is saved in Jidoka", a.Repo))
	}
	pipeline, ok := f.Pipeline(a.Pipeline)
	if !ok {
		return append(problems, fmt.Errorf("pipeline %q does not exist", a.Pipeline))
	}
	if _, err := pipeline.ResolveVars(a.Vars); err != nil {
		problems = append(problems, err)
	}
	if err := pipeline.CheckAgentOptions(a.AgentOptions); err != nil {
		problems = append(problems, err)
	}
	return problems
}

const frontMatterFence = "---\n"

func parseAutomation(name, body string) (Automation, error) {
	if !strings.HasPrefix(body, frontMatterFence) {
		return Automation{}, errors.New("must start with --- YAML front matter")
	}
	front, prompt, found := strings.Cut(strings.TrimPrefix(body, frontMatterFence), "\n"+frontMatterFence)
	if !found {
		return Automation{}, errors.New("front matter is not closed with ---")
	}
	automation := Automation{Name: name, Prompt: prompt}
	if err := strictyaml.Decode(name, []byte(front), &automation); err != nil {
		return Automation{}, err
	}
	return automation.Check()
}
