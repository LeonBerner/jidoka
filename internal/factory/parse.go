package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/harness"
	"go.yaml.in/yaml/v3"
)

func parseDuration(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration such as 30m, not %q", field, value)
	}
	return duration, nil
}

// ValidateHarnessOverride checks that value is empty or a supported harness name.
func ValidateHarnessOverride(value string) error {
	if value == "" {
		return nil
	}
	if _, ok := harness.Find(value); !ok {
		return fmt.Errorf("harness must be one of %s, not %q", strings.Join(harness.Names(), ", "), value)
	}
	return nil
}

func validateHarnessOverride(value string) error { return ValidateHarnessOverride(value) }

func parsePipeline(name, body string, agents map[string]harness.Agent) (rawPipeline, error) {
	var settings struct {
		Description  string    `yaml:"description"`
		Extends      string    `yaml:"extends"`
		Timeout      string    `yaml:"timeout"`
		QueueTimeout string    `yaml:"queue_timeout"`
		Harness      string    `yaml:"harness"`
		Model        string    `yaml:"model"`
		RunsOn       *[]string `yaml:"runs_on"`
		Isolation    *string   `yaml:"isolation"`
		Inputs       map[string]struct {
			Description string  `yaml:"description"`
			Default     *string `yaml:"default"`
		} `yaml:"inputs"`
		OnMerge      yaml.Node `yaml:"on_merge"`
		Retry        retryYAML `yaml:"retry"`
		MergeGateRun string    `yaml:"merge_gate_run"`
		Steps        []struct {
			Name        string         `yaml:"name"`
			Before      string         `yaml:"before"`
			After       string         `yaml:"after"`
			Run         string         `yaml:"run"`
			Agent       string         `yaml:"agent"`
			Gate        rawGateYAML    `yaml:"gate"`
			Trigger     rawTriggerYAML `yaml:"trigger"`
			Timeout     string         `yaml:"timeout"`
			IdleTimeout string         `yaml:"idle_timeout"`
			Harness     string         `yaml:"harness"`
			Model       string         `yaml:"model"`
		} `yaml:"steps"`
	}
	if err := config.DecodeStrict(name, []byte(body), &settings); err != nil {
		return rawPipeline{}, err
	}
	timeout, err := parseDuration("timeout", settings.Timeout)
	if err != nil {
		return rawPipeline{}, err
	}
	queueTimeout, err := parseDuration("queue_timeout", settings.QueueTimeout)
	if err != nil {
		return rawPipeline{}, err
	}
	if err := validateHarnessOverride(settings.Harness); err != nil {
		return rawPipeline{}, err
	}
	if err := harness.ValidateModel(strings.TrimSpace(settings.Model)); err != nil {
		return rawPipeline{}, err
	}
	var runsOn []string
	hasRunsOn := settings.RunsOn != nil
	if hasRunsOn {
		runsOn, err = config.NormalizeLabels(*settings.RunsOn)
		if err != nil {
			return rawPipeline{}, fmt.Errorf("runs_on: %w", err)
		}
	}
	var isolation runnerv1.Isolation
	if settings.Isolation != nil {
		if isolation, err = runnerv1.ParseIsolation(*settings.Isolation); err != nil {
			return rawPipeline{}, err
		}
	}
	var inputs map[string]Input
	if len(settings.Inputs) > 0 {
		inputs = make(map[string]Input, len(settings.Inputs))
		for _, inputName := range slices.Sorted(maps.Keys(settings.Inputs)) {
			if inputName == ReservedInputRepo {
				return rawPipeline{}, fmt.Errorf("input %q is reserved", inputName)
			}
			if !validInputName.MatchString(inputName) {
				return rawPipeline{}, fmt.Errorf("input %q: invalid name (must match ^[a-z][a-z0-9_]*$)", inputName)
			}
			rawInput := settings.Inputs[inputName]
			in := Input{
				Description: strings.Join(strings.Fields(rawInput.Description), " "),
			}
			if rawInput.Default != nil {
				if err := ValidateInputValue(inputName, *rawInput.Default); err != nil {
					return rawPipeline{}, fmt.Errorf("input %s default: %w", inputName, err)
				}
				val := *rawInput.Default
				in.Default = &val
			}
			inputs[inputName] = in
		}
	}
	onMerge, hasOnMerge, err := parseOnMerge(&settings.OnMerge)
	if err != nil {
		return rawPipeline{}, err
	}
	retry, err := parseRetry(settings.Retry)
	if err != nil {
		return rawPipeline{}, err
	}
	pipeline := rawPipeline{
		name:         name,
		extends:      settings.Extends,
		description:  strings.Join(strings.Fields(settings.Description), " "),
		timeout:      timeout,
		queueTimeout: queueTimeout,
		harness:      settings.Harness,
		model:        strings.TrimSpace(settings.Model),
		runsOn:       runsOn,
		hasRunsOn:    hasRunsOn,
		isolation:    isolation,
		hasIsolation: settings.Isolation != nil,
		inputs:       inputs,
		onMerge:      onMerge,
		hasOnMerge:   hasOnMerge,
		retry:        retry,
		mergeGateRun: strings.TrimSpace(settings.MergeGateRun),
	}
	if pipeline.extends == "" && len(settings.Steps) == 0 {
		return rawPipeline{}, errors.New("a pipeline needs at least one step")
	}
	names := map[string]bool{}
	for index, step := range settings.Steps {
		if !validName.MatchString(step.Name) {
			return rawPipeline{}, fmt.Errorf("step %d: invalid name %q", index+1, step.Name)
		}
		if names[step.Name] {
			return rawPipeline{}, fmt.Errorf("step %s is listed twice", step.Name)
		}
		names[step.Name] = true
		if err := validateHarnessOverride(step.Harness); err != nil {
			return rawPipeline{}, fmt.Errorf("step %s: %w", step.Name, err)
		}
		if err := harness.ValidateModel(strings.TrimSpace(step.Model)); err != nil {
			return rawPipeline{}, fmt.Errorf("step %s: %w", step.Name, err)
		}
		if step.Before != "" && step.After != "" {
			return rawPipeline{}, fmt.Errorf("step %s: give it before or after, not both", step.Name)
		}
		if (step.Before != "" || step.After != "") && pipeline.extends == "" {
			return rawPipeline{}, fmt.Errorf("step %s: before and after are only allowed in pipelines using extends", step.Name)
		}
		run := step.Run
		hasCommand := false
		var gate *rawGate
		var trigger *rawTrigger
		if step.Gate.set && step.Trigger.set {
			return rawPipeline{}, fmt.Errorf("step %s: gate cannot be combined with trigger", step.Name)
		}
		if step.Gate.set {
			if step.Agent != "" || step.Run != "" {
				return rawPipeline{}, fmt.Errorf("step %s: gate cannot be combined with agent or run", step.Name)
			}
			if step.Timeout != "" {
				return rawPipeline{}, fmt.Errorf("step %s: put timeout inside gate:, not at step level", step.Name)
			}
			if step.IdleTimeout != "" {
				return rawPipeline{}, fmt.Errorf("step %s: gate steps cannot set idle_timeout", step.Name)
			}
			if step.Harness != "" || strings.TrimSpace(step.Model) != "" {
				return rawPipeline{}, fmt.Errorf("step %s: gate steps cannot set harness or model", step.Name)
			}
			gateTimeout, err := parseDuration("step "+step.Name+": gate.timeout", step.Gate.timeout)
			if err != nil {
				return rawPipeline{}, err
			}
			gate = &rawGate{
				message:       step.Gate.message,
				hasMessage:    step.Gate.hasMessage,
				timeoutMillis: gateTimeout.Milliseconds(),
				hasTimeout:    step.Gate.hasTimeout,
				details:       step.Gate.details,
				hasDetails:    step.Gate.hasDetails,
			}
		} else if step.Trigger.set {
			if step.Agent != "" || step.Run != "" {
				return rawPipeline{}, fmt.Errorf("step %s: trigger cannot be combined with agent, run, or gate", step.Name)
			}
			if step.Timeout != "" || step.IdleTimeout != "" {
				return rawPipeline{}, fmt.Errorf("step %s: trigger steps cannot set timeout or idle_timeout", step.Name)
			}
			if step.Harness != "" || strings.TrimSpace(step.Model) != "" {
				return rawPipeline{}, fmt.Errorf("step %s: trigger steps cannot set harness or model", step.Name)
			}
			trigger = &rawTrigger{
				pipeline:    strings.TrimSpace(step.Trigger.pipeline),
				hasPipeline: step.Trigger.hasPipeline,
				vars:        maps.Clone(step.Trigger.vars),
				hasVars:     step.Trigger.hasVars,
			}
		} else {
			switch {
			case step.Agent != "" && strings.TrimSpace(step.Run) != "":
				return rawPipeline{}, fmt.Errorf("step %s: give it agent or run, not both", step.Name)
			case step.Agent != "":
				if _, ok := agents[step.Agent]; !ok {
					return rawPipeline{}, fmt.Errorf("step %s: agent %q is not in agents/", step.Name, step.Agent)
				}
				run = "jidoka agent " + step.Agent
				hasCommand = true
			case strings.TrimSpace(step.Run) != "":
				hasCommand = true
			case pipeline.extends == "" || step.Run != "":
				return rawPipeline{}, fmt.Errorf("step %s: give it agent or run", step.Name)
			}
		}
		stepTimeout, err := parseDuration("step "+step.Name+": timeout", step.Timeout)
		if err != nil {
			return rawPipeline{}, err
		}
		idleTimeout, err := parseDuration("step "+step.Name+": idle_timeout", step.IdleTimeout)
		if err != nil {
			return rawPipeline{}, err
		}
		pipeline.steps = append(pipeline.steps, rawStep{
			name:              step.Name,
			before:            step.Before,
			after:             step.After,
			run:               run,
			hasCommand:        hasCommand,
			gate:              gate,
			trigger:           trigger,
			timeoutMillis:     stepTimeout.Milliseconds(),
			idleTimeoutMillis: idleTimeout.Milliseconds(),
			harness:           step.Harness,
			model:             strings.TrimSpace(step.Model),
		})
	}
	if pipeline.extends == "" && pipeline.description == "" {
		return rawPipeline{}, errors.New("add a description: one sentence on what a job on this pipeline does")
	}
	return pipeline, nil
}
