package factory

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// A nil Default makes the input required. Any other Default, "" too, makes it
// optional.
type Input struct {
	Description string  `json:"description,omitempty"`
	Default     *string `json:"default,omitempty"`
}

func (in Input) Required() bool { return in.Default == nil }

func cloneInput(in Input) Input {
	copied := Input{Description: in.Description}
	if in.Default != nil {
		value := *in.Default
		copied.Default = &value
	}
	return copied
}

func cloneInputs(inputs map[string]Input) map[string]Input {
	if len(inputs) == 0 {
		return nil
	}
	copied := make(map[string]Input, len(inputs))
	for name, in := range inputs {
		copied[name] = cloneInput(in)
	}
	return copied
}

type Pipeline struct {
	Name        string
	Description string
	Extends     string
	// Zero means the server's run deadline, not no limit.
	Timeout time.Duration
	// Zero means the server's queue_timeout.
	QueueTimeout time.Duration
	contract.Override
	// Empty matches any runner.
	RunsOn    []string
	Isolation runnerv1.Isolation
	// Steps get each input as JIDOKA_INPUT_<UPPER(NAME)>.
	Inputs       map[string]Input
	OnMerge      []TriggerSpec
	Retry        Retry
	PushGuard    PushGuard
	MergeGateRun string
	// SendBackTo is, for each gate step, the step before it where a job that a
	// person sends back resumes. A gate with no entry sends no job back.
	SendBackTo map[string]string
	// Budget starts again when a person replies to the job or runs it again.
	Budget *runnerv1.Budget
	Steps  []runnerv1.Step

	// inheritedNonEmpty maps each optional input that a downstream pipeline
	// requires to that pipeline. Such an input may be left out, but not empty.
	inheritedNonEmpty map[string]string
	nonEmptyComputed  bool
	factory           *Factory
}

func (p Pipeline) RequiredInputs() []string {
	var required []string
	for name, in := range p.Inputs {
		if in.Required() {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	return required
}

type emptyInheritedVar struct {
	name   string
	target string
}

func (p Pipeline) ResolveVars(provided map[string]string) (map[string]string, error) {
	var unknown []string
	for name := range provided {
		if _, ok := p.Inputs[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("unknown vars: %s", strings.Join(unknown, ", "))
	}
	for _, name := range slices.Sorted(maps.Keys(provided)) {
		if err := ValidateInputValue(name, provided[name]); err != nil {
			return nil, err
		}
	}
	if len(p.Inputs) == 0 {
		return nil, nil
	}
	var missing []string
	var emptyInherited []emptyInheritedVar
	resolved := make(map[string]string, len(p.Inputs))
	for _, name := range slices.Sorted(maps.Keys(p.Inputs)) {
		spec := p.Inputs[name]
		value, ok := provided[name]
		if ok {
			if spec.Required() && value == "" {
				missing = append(missing, name)
				continue
			}
			if value == "" {
				if target, nonEmpty := p.inheritedNonEmpty[name]; nonEmpty {
					emptyInherited = append(emptyInherited, emptyInheritedVar{name: name, target: target})
					continue
				}
			}
			resolved[name] = value
			continue
		}
		if spec.Required() {
			missing = append(missing, name)
			continue
		}
		def := *spec.Default
		if def == "" {
			if target, nonEmpty := p.inheritedNonEmpty[name]; nonEmpty {
				emptyInherited = append(emptyInherited, emptyInheritedVar{name: name, target: target})
				continue
			}
		}
		resolved[name] = def
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required vars: %s", strings.Join(missing, ", "))
	}
	if len(emptyInherited) > 0 {
		if len(emptyInherited) == 1 {
			e := emptyInherited[0]
			if e.target != "" {
				return nil, fmt.Errorf("var %q must not be empty (required by downstream pipeline %q)", e.name, e.target)
			}
			return nil, fmt.Errorf("var %q must not be empty", e.name)
		}
		parts := make([]string, len(emptyInherited))
		for i, e := range emptyInherited {
			if e.target != "" {
				parts[i] = fmt.Sprintf("%q (required by downstream pipeline %q)", e.name, e.target)
			} else {
				parts[i] = fmt.Sprintf("%q", e.name)
			}
		}
		return nil, fmt.Errorf("vars must not be empty: %s", strings.Join(parts, ", "))
	}
	return resolved, nil
}

func cloneGate(gate *runnerv1.Gate) *runnerv1.Gate {
	if gate == nil {
		return nil
	}
	copied := *gate
	return &copied
}

func cloneTrigger(trigger *runnerv1.Trigger) *runnerv1.Trigger {
	if trigger == nil {
		return nil
	}
	copied := runnerv1.Trigger{Pipeline: trigger.Pipeline, From: trigger.From, Pipelines: slices.Clone(trigger.Pipelines), Max: trigger.Max}
	if len(trigger.Vars) > 0 {
		copied.Vars = maps.Clone(trigger.Vars)
	}
	return &copied
}

func (p Pipeline) FitsInAToken(name string, runDeadline, lifetime time.Duration) error {
	run, source, fix := p.Timeout, "the pipeline's timeout", "set the pipeline's timeout"
	if run == 0 {
		run, source, fix = runDeadline, "run_timeout", "set run_timeout"
	}
	for _, step := range p.Steps {
		if step.Gate != nil || step.Trigger != nil {
			continue
		}
		limit, from, change := run, source, fix+" or the step's timeout"
		if own := time.Duration(step.TimeoutMillis) * time.Millisecond; own > 0 && own < run {
			limit, from, change = own, "its own timeout", "set its timeout"
		}
		if limit > lifetime {
			return fmt.Errorf("pipeline %q step %q may run %s (%s), but GitHub App tokens last %s; %s to %s or less", name, step.Name, limit, from, lifetime, change, lifetime)
		}
	}
	return nil
}

func (p Pipeline) EffectiveStep(step runnerv1.Step) runnerv1.Step {
	step.Gate = cloneGate(step.Gate)
	step.Trigger = cloneTrigger(step.Trigger)
	if step.Gate != nil || step.Trigger != nil {
		return step
	}
	return withStepOverride(step, contract.MergeOverride(p.Override, stepOverride(step)))
}

func stepOverride(step runnerv1.Step) contract.Override {
	return contract.Override{Harness: step.Harness, Model: step.Model, Effort: step.Effort, Advisor: step.Advisor}
}

func withStepOverride(step runnerv1.Step, override contract.Override) runnerv1.Step {
	step.Harness, step.Model, step.Effort, step.Advisor = override.Harness, override.Model, override.Effort, override.Advisor
	return step
}

// CheckOverride sees agents only in a pipeline that Factory.Pipeline returned.
func (p Pipeline) CheckOverride(override contract.Override) error {
	if p.factory == nil {
		return nil
	}
	return p.factory.checkAgents(p.WithOverride(override))
}

// The merge gate run's steps keep what the factory says.
func (p Pipeline) WithOverride(override contract.Override) Pipeline {
	if override == (contract.Override{}) {
		return p
	}
	overridden := p
	// Each step gets its effective override below, so the pipeline's own must
	// not apply again.
	overridden.Override = contract.Override{}
	overridden.OnMerge = cloneTriggerSpecs(p.OnMerge)
	if len(p.inheritedNonEmpty) > 0 {
		overridden.inheritedNonEmpty = maps.Clone(p.inheritedNonEmpty)
	}
	overridden.Steps = make([]runnerv1.Step, len(p.Steps))
	judged := p.mergeGateStart()
	for index, step := range p.Steps {
		effective := p.EffectiveStep(step)
		if effective.Gate == nil && effective.Trigger == nil && (judged < 0 || index < judged) {
			effective = withStepOverride(effective, contract.MergeOverride(stepOverride(effective), override))
		}
		overridden.Steps[index] = effective
	}
	return overridden
}
