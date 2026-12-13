package factory

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

type Automation struct {
	Name       string
	Repo       string
	BaseBranch string
	Pipeline   string
	Harness    string
	Model      string
	RunsOn     []string
	Vars       map[string]string
	Prompt     string
	Cron       *triggers.Cron
}

const frontMatterFence = "---\n"

func parseAutomation(name, body string) (Automation, error) {
	if strings.HasPrefix(body, "+++\n") {
		return Automation{}, errors.New("front matter is TOML between +++ lines, and Jidoka now reads YAML between --- lines")
	}
	if !strings.HasPrefix(body, frontMatterFence) {
		return Automation{}, errors.New("must start with --- YAML front matter")
	}
	front, prompt, found := strings.Cut(strings.TrimPrefix(body, frontMatterFence), "\n"+frontMatterFence)
	if !found {
		return Automation{}, errors.New("front matter is not closed with ---")
	}
	var settings struct {
		Schedule   string            `yaml:"schedule"`
		Timezone   string            `yaml:"timezone"`
		Repo       string            `yaml:"repo"`
		BaseBranch string            `yaml:"base_branch"`
		Pipeline   string            `yaml:"pipeline"`
		Harness    string            `yaml:"harness"`
		Model      string            `yaml:"model"`
		RunsOn     []string          `yaml:"runs_on"`
		Vars       map[string]string `yaml:"vars"`
	}
	if err := config.DecodeStrict(name, []byte(front), &settings); err != nil {
		return Automation{}, err
	}
	pipeline := strings.TrimSpace(settings.Pipeline)
	if settings.Repo == "" || pipeline == "" {
		return Automation{}, errors.New("repo and pipeline are required")
	}
	if err := runnerv1.ValidateBaseBranch(settings.BaseBranch); err != nil {
		return Automation{}, err
	}
	if err := harness.ValidateOverride(strings.TrimSpace(settings.Harness)); err != nil {
		return Automation{}, err
	}
	if err := harness.ValidateModel(strings.TrimSpace(settings.Model)); err != nil {
		return Automation{}, err
	}
	runsOn, err := config.NormalizeLabels(settings.RunsOn)
	if err != nil {
		return Automation{}, fmt.Errorf("runs_on: %w", err)
	}
	if strings.TrimSpace(prompt) == "" {
		return Automation{}, errors.New("prompt is empty")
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
		Name:       name,
		Repo:       settings.Repo,
		BaseBranch: settings.BaseBranch,
		Pipeline:   pipeline,
		Harness:    strings.TrimSpace(settings.Harness),
		Model:      strings.TrimSpace(settings.Model),
		RunsOn:     runsOn,
		Vars:       vars,
		Prompt:     strings.TrimSpace(prompt),
		Cron:       cron,
	}, nil
}
