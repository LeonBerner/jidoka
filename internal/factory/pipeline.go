package factory

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
)

// A nil Default means the input is required. A non-nil Default (including empty
// string) makes it optional.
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

// Every job of a pipeline runs the same steps, in order, in one empty
// workspace.
type Pipeline struct {
	Name string
	// Description says in a sentence what a job on this pipeline does. The New
	// job form shows it under the pipeline picker.
	Description string
	// Extends is the pipeline's direct base, if any.
	Extends string
	// Timeout covers all steps together. Zero means the server's run deadline.
	Timeout time.Duration
	// QueueTimeout is how long a run may wait for a runner before it fails its
	// job. Zero means the server's queue_timeout.
	QueueTimeout time.Duration
	// Override applies to every agent invoked in this pipeline unless a step
	// sets its own.
	harness.Override
	// RunsOn names the runner labels a host must advertise to claim jobs of
	// this pipeline. Empty matches any runner.
	RunsOn []string
	// Isolation is the least isolation a runner must give to claim jobs of
	// this pipeline. IsolationNone matches any runner.
	Isolation runnerv1.Isolation
	// Inputs are the named parameters this pipeline accepts, injected into steps
	// as JIDOKA_INPUT_<UPPER(NAME)>.
	Inputs map[string]Input
	// OnMerge lists downstream pipelines started automatically once a job's pull
	// request merges.
	OnMerge   []TriggerSpec
	Retry     Retry
	PushGuard PushGuard
	// MergeGateRun names the step the merge gate run starts at, or is empty
	// when the pipeline has no merge gate run. See MergeGate.
	MergeGateRun string
	// Budget caps what a job may spend over its runs since it was created, or
	// since a person last replied or ran it again. Nil sets no cap.
	Budget *runnerv1.Budget
	Steps  []runnerv1.Step

	// inheritedNonEmpty records optional inputs on this pipeline that are
	// inherited (directly or across a chained trigger/on_merge graph) to
	// satisfy a downstream pipeline's required input. It maps each such input
	// to the downstream pipeline name that requires it. Such inputs may be omitted (using their
	// non-empty default) but cannot be given an empty string value.
	inheritedNonEmpty map[string]string
	nonEmptyComputed  bool
	// factory is the factory Factory.Pipeline read the pipeline from, whose
	// agents CheckOverride needs.
	factory *Factory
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

// ResolveVars validates provided, which leaves out the built-in repo, and
// applies defaults. Besides a missing required input it rejects an empty value
// for an optional input that satisfies a downstream trigger or on_merge
// required input. It returns nil when the pipeline declares no inputs.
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

// FitsInAToken reports the first step of the pipeline that could run longer
// than a step token lasts. A step runs for its own timeout or, without one, for
// the rest of the run: the pipeline's timeout, else runDeadline. Gate and
// trigger steps run nothing.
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
	return withStepOverride(step, harness.MergeOverride(p.Override, stepOverride(step)))
}

func stepOverride(step runnerv1.Step) harness.Override {
	return harness.Override{Harness: step.Harness, Model: step.Model, Effort: step.Effort, Advisor: step.Advisor}
}

func withStepOverride(step runnerv1.Step, override harness.Override) runnerv1.Step {
	step.Harness, step.Model, step.Effort, step.Advisor = override.Harness, override.Model, override.Effort, override.Advisor
	return step
}

// CheckOverride says why an agent of the pipeline cannot run with override,
// as a job would set it. The agent's harness has no such option, or not that
// level.
// It sees the agents StepAgents sees, and only in a pipeline that
// Factory.Pipeline returned. jidoka agent checks every agent again.
func (p Pipeline) CheckOverride(override harness.Override) error {
	if p.factory == nil {
		return nil
	}
	return p.factory.checkAgents(p.WithOverride(override))
}

// The merge gate run's steps keep what the factory says.
func (p Pipeline) WithOverride(override harness.Override) Pipeline {
	if override == (harness.Override{}) {
		return p
	}
	overridden := p
	// The code below materializes every step's effective override. So clear
	// the pipeline's own override. Then subsequent EffectiveStep calls do not
	// reapply a pipeline model onto a step whose model a harness switch cleared.
	overridden.Override = harness.Override{}
	overridden.OnMerge = cloneTriggerSpecs(p.OnMerge)
	if len(p.inheritedNonEmpty) > 0 {
		overridden.inheritedNonEmpty = maps.Clone(p.inheritedNonEmpty)
	}
	overridden.Steps = make([]runnerv1.Step, len(p.Steps))
	judged := p.mergeGateStart()
	for index, step := range p.Steps {
		effective := p.EffectiveStep(step)
		if effective.Gate == nil && effective.Trigger == nil && (judged < 0 || index < judged) {
			effective = withStepOverride(effective, harness.MergeOverride(stepOverride(effective), override))
		}
		overridden.Steps[index] = effective
	}
	return overridden
}
