package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
	"github.com/LeonBerner/jidoka/internal/strictyaml"
	"go.yaml.in/yaml/v3"
)

func parseTimeout(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	return ParseTimeout(field, value)
}

// ParseTimeout refuses less than a second, because a run request carries whole
// milliseconds, where 0 means no timeout or no time left.
func ParseTimeout(field, value string) (time.Duration, error) {
	timeout, err := time.ParseDuration(value)
	if err != nil || timeout < time.Second {
		return 0, fmt.Errorf("%s must be a duration of 1s or more, such as 30m, not %q", field, value)
	}
	return timeout, nil
}

func parsePipeline(name, body string, agents map[string]contract.Agent) (rawPipeline, error) {
	var settings struct {
		Description  string    `yaml:"description"`
		Extends      string    `yaml:"extends"`
		Timeout      string    `yaml:"timeout"`
		QueueTimeout string    `yaml:"queue_timeout"`
		RunsOn       *[]string `yaml:"runs_on"`
		Isolation    *string   `yaml:"isolation"`
		Inputs       map[string]struct {
			Description string  `yaml:"description"`
			Default     *string `yaml:"default"`
		} `yaml:"inputs"`
		OnMerge      yaml.Node        `yaml:"on_merge"`
		Retry        retryYAML        `yaml:"retry"`
		PushGuard    pushGuardYAML    `yaml:"push_guard"`
		MergeGateRun string           `yaml:"merge_gate_run"`
		Budget       *runnerv1.Budget `yaml:"budget"`

		contract.AgentOptions `yaml:",inline"`

		Steps []struct {
			Name        string           `yaml:"name"`
			Before      string           `yaml:"before"`
			After       string           `yaml:"after"`
			Run         string           `yaml:"run"`
			Agent       string           `yaml:"agent"`
			Gate        rawGateYAML      `yaml:"gate"`
			Trigger     rawTriggerYAML   `yaml:"trigger"`
			Timeout     string           `yaml:"timeout"`
			IdleTimeout string           `yaml:"idle_timeout"`
			Budget      *runnerv1.Budget `yaml:"budget"`

			contract.AgentOptions `yaml:",inline"`
		} `yaml:"steps"`
	}
	if err := strictyaml.Decode(name, []byte(body), &settings); err != nil {
		return rawPipeline{}, err
	}
	timeout, err := parseTimeout("timeout", settings.Timeout)
	if err != nil {
		return rawPipeline{}, err
	}
	queueTimeout, err := parseTimeout("queue_timeout", settings.QueueTimeout)
	if err != nil {
		return rawPipeline{}, err
	}
	options, err := checkedOptions(settings.AgentOptions)
	if err != nil {
		return rawPipeline{}, err
	}
	var runsOn []string
	hasRunsOn := settings.RunsOn != nil
	if hasRunsOn {
		runsOn, err = runnerv1.NormalizeLabels(*settings.RunsOn)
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
	pushGuard, err := parsePushGuard(settings.PushGuard)
	if err != nil {
		return rawPipeline{}, err
	}
	if err := CheckBudget("budget", settings.Budget); err != nil {
		return rawPipeline{}, err
	}
	pipeline := rawPipeline{
		name:         name,
		extends:      settings.Extends,
		description:  strings.Join(strings.Fields(settings.Description), " "),
		timeout:      timeout,
		queueTimeout: queueTimeout,
		options:      options,
		runsOn:       runsOn,
		hasRunsOn:    hasRunsOn,
		isolation:    isolation,
		hasIsolation: settings.Isolation != nil,
		inputs:       inputs,
		onMerge:      onMerge,
		hasOnMerge:   hasOnMerge,
		retry:        retry,
		pushGuard:    pushGuard,
		mergeGateRun: strings.TrimSpace(settings.MergeGateRun),
		budget:       settings.Budget,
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
		options, err := checkedOptions(step.AgentOptions)
		if err != nil {
			return rawPipeline{}, fmt.Errorf("step %s: %w", step.Name, err)
		}
		if err := CheckBudget("step "+step.Name+": budget", step.Budget); err != nil {
			return rawPipeline{}, err
		}
		if step.Budget != nil && (step.Gate.set || step.Trigger.set) {
			return rawPipeline{}, fmt.Errorf("step %s: only a step that runs a command takes a budget", step.Name)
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
			if options != (contract.AgentOptions{}) {
				return rawPipeline{}, fmt.Errorf("step %s: gate steps cannot set %s", step.Name, contract.AgentOptionNames("or"))
			}
			gateTimeout, err := parseTimeout("step "+step.Name+": gate.timeout", step.Gate.timeout)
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
				sendBackTo:    step.Gate.sendBackTo,
				hasSendBackTo: step.Gate.hasSendBackTo,
			}
		} else if step.Trigger.set {
			if step.Agent != "" || step.Run != "" {
				return rawPipeline{}, fmt.Errorf("step %s: trigger cannot be combined with agent, run, or gate", step.Name)
			}
			if step.Timeout != "" || step.IdleTimeout != "" {
				return rawPipeline{}, fmt.Errorf("step %s: trigger steps cannot set timeout or idle_timeout", step.Name)
			}
			if options != (contract.AgentOptions{}) {
				return rawPipeline{}, fmt.Errorf("step %s: trigger steps cannot set %s", step.Name, contract.AgentOptionNames("or"))
			}
			if err := checkLinked(step.Trigger); err != nil {
				return rawPipeline{}, fmt.Errorf("step %s: %w", step.Name, err)
			}
			trigger = &rawTrigger{
				pipeline:    strings.TrimSpace(step.Trigger.pipeline),
				hasPipeline: step.Trigger.hasPipeline,
				vars:        maps.Clone(step.Trigger.vars),
				hasVars:     step.Trigger.hasVars,
				linked:      step.Trigger.linked,
			}
			trigger.linked.pipelines = slices.Clone(step.Trigger.linked.pipelines)
		} else {
			switch {
			case step.Agent != "" && strings.TrimSpace(step.Run) != "":
				return rawPipeline{}, fmt.Errorf("step %s: give it agent or run, not both", step.Name)
			case step.Agent != "":
				if _, ok := agents[step.Agent]; !ok {
					return rawPipeline{}, fmt.Errorf("step %s: agent %q is not in agents/", step.Name, step.Agent)
				}
				run = agentStep + step.Agent
				hasCommand = true
			case strings.TrimSpace(step.Run) != "":
				hasCommand = true
			case pipeline.extends == "" || step.Run != "":
				return rawPipeline{}, fmt.Errorf("step %s: give it agent or run", step.Name)
			}
		}
		stepTimeout, err := parseTimeout("step "+step.Name+": timeout", step.Timeout)
		if err != nil {
			return rawPipeline{}, err
		}
		idleTimeout, err := parseTimeout("step "+step.Name+": idle_timeout", step.IdleTimeout)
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
			options:           options,
			budget:            step.Budget,
		})
	}
	if pipeline.extends == "" && pipeline.description == "" {
		return rawPipeline{}, errors.New("add a description: one sentence on what a job on this pipeline does")
	}
	return pipeline, nil
}

const DefaultLinkedJobsMax = 10

func checkLinked(trigger rawTriggerYAML) error {
	linked := trigger.linked
	if linked.from == "" {
		if linked.set() {
			return errors.New("trigger pipelines and max need trigger from")
		}
		return nil
	}
	switch {
	case trigger.hasPipeline:
		return errors.New("give the trigger from or pipeline, not both")
	case trigger.hasVars:
		return errors.New("a trigger with from takes no vars: each entry of its file gives its own")
	case len(linked.pipelines) == 0:
		return errors.New("a trigger with from needs pipelines, the pipelines its entries may ask for")
	}
	return nil
}
