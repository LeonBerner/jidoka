package factory

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/strictyaml"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

type Automation struct {
	Name       string
	Repo       string
	BaseBranch string
	Pipeline   string
	harness.Override
	RunsOn []string
	Vars   map[string]string
	Prompt string
	Cron   *triggers.Cron
	// Budget replaces the pipeline's budget unit by unit. DailyBudget caps all
	// the automation's runs in a UTC day.
	Budget      *runnerv1.Budget
	DailyBudget *runnerv1.Budget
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
	var settings struct {
		Schedule    string            `yaml:"schedule"`
		Timezone    string            `yaml:"timezone"`
		Repo        string            `yaml:"repo"`
		BaseBranch  string            `yaml:"base_branch"`
		Pipeline    string            `yaml:"pipeline"`
		RunsOn      []string          `yaml:"runs_on"`
		Vars        map[string]string `yaml:"vars"`
		Budget      *runnerv1.Budget  `yaml:"budget"`
		DailyBudget *runnerv1.Budget  `yaml:"daily_budget"`

		overrideYAML `yaml:",inline"`
	}
	if err := strictyaml.Decode(name, []byte(front), &settings); err != nil {
		return Automation{}, err
	}
	pipeline := strings.TrimSpace(settings.Pipeline)
	if settings.Repo == "" || pipeline == "" {
		return Automation{}, errors.New("repo and pipeline are required")
	}
	if err := runnerv1.ValidateBaseBranch(settings.BaseBranch); err != nil {
		return Automation{}, err
	}
	override, err := parseOverride(settings.overrideYAML)
	if err != nil {
		return Automation{}, err
	}
	runsOn, err := runnerv1.NormalizeLabels(settings.RunsOn)
	if err != nil {
		return Automation{}, fmt.Errorf("runs_on: %w", err)
	}
	if strings.TrimSpace(prompt) == "" {
		return Automation{}, errors.New("prompt is empty")
	}
	if err := config.CheckBudget("budget", settings.Budget); err != nil {
		return Automation{}, err
	}
	if err := config.CheckBudget("daily_budget", settings.DailyBudget); err != nil {
		return Automation{}, err
	}
	var cron *triggers.Cron
	schedule := strings.TrimSpace(settings.Schedule)
	timezone := strings.TrimSpace(settings.Timezone)
	if schedule != "" {
		var err error
		cron, err = triggers.ParseCron(schedule, timezone)
		if err != nil {
			return Automation{}, err
		}
	} else if timezone != "" {
		return Automation{}, errors.New("timezone requires schedule")
	}
	var vars map[string]string
	if len(settings.Vars) > 0 {
		vars = maps.Clone(settings.Vars)
	}
	return Automation{
		Name:        name,
		Repo:        settings.Repo,
		BaseBranch:  settings.BaseBranch,
		Pipeline:    pipeline,
		Override:    override,
		RunsOn:      runsOn,
		Vars:        vars,
		Prompt:      strings.TrimSpace(prompt),
		Cron:        cron,
		Budget:      settings.Budget,
		DailyBudget: settings.DailyBudget,
	}, nil
}
