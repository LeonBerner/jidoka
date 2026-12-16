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

// Input is one declared variable on a pipeline. A nil Default means the input is
// required; a non-nil Default (including empty string) makes it optional.
type Input struct {
	Description string  `json:"description,omitempty"`
	Default     *string `json:"default,omitempty"`
}

// Required reports whether this input must be supplied by the caller.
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

// Pipeline is a straight list of steps. Every job of a pipeline runs the same
// steps, in order, in one empty workspace.
type Pipeline struct {
	Name string
	// Description says in a sentence what a job on this pipeline does. The New
	// job form shows it under the pipeline picker.
	Description string
	// Extends is the base pipeline this pipeline inherited from, if any.
	Extends string
	// Timeout covers all steps together. Zero means the server's run deadline.
	Timeout time.Duration
	// QueueTimeout is how long a run may wait for a runner before it fails its
	// job. Zero means the server's queue_timeout.
	QueueTimeout time.Duration
	// Harness and Model override every agent invoked in this pipeline unless a
	// step sets its own override.
	Harness string
	Model   string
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
	OnMerge []TriggerSpec
	// Retry is how the pipeline's jobs retry after a lost runner, a failed run
	// and a pull request whose checks failed.
	Retry Retry
	// PushGuard is what jidoka push checks the pipeline's changes against.
	PushGuard PushGuard
	// MergeGateRun names the step the merge gate run starts at, or is empty
	// when the pipeline has no merge gate run. See MergeGate.
	MergeGateRun string
	Steps        []runnerv1.Step

	// inheritedNonEmpty records optional inputs on this pipeline that are
	// inherited (directly or across a chained trigger/on_merge graph) to
	// satisfy a downstream pipeline's required input, mapped to the downstream
	// pipeline name that requires it. Such inputs may be omitted (using their
	// non-empty default) but cannot be given an empty string value.
	inheritedNonEmpty map[string]string
	nonEmptyComputed  bool
}

// RequiredInputs returns the sorted names of inputs that have no default.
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

// ResolveVars validates provided pipeline input vars (excluding built-in repo)
// against p.Inputs, checks value limits, rejects unknown or missing required
// inputs (as well as empty values for optional inputs inherited to satisfy a
// downstream trigger or on_merge required input), and applies defaults. It
// returns nil when the pipeline declares no inputs.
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
	copied := runnerv1.Trigger{Pipeline: trigger.Pipeline}
	if len(trigger.Vars) > 0 {
		copied.Vars = maps.Clone(trigger.Vars)
	}
	return &copied
}

// FitsInAToken reports the first step of the pipeline name that could run
// longer than a step token lasts. A step runs for its own timeout or, without
// one, for the rest of the run: the pipeline's timeout, else runDeadline. Gate
// and trigger steps run nothing.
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

// EffectiveStep returns step with pipeline-level harness and model overrides
// applied when the step does not override them itself.
func (p Pipeline) EffectiveStep(step runnerv1.Step) runnerv1.Step {
	step.Gate = cloneGate(step.Gate)
	step.Trigger = cloneTrigger(step.Trigger)
	if step.Gate != nil || step.Trigger != nil {
		return step
	}
	step.Harness, step.Model = harness.MergeOverride(p.Harness, p.Model, step.Harness, step.Model)
	return step
}

// WithOverride returns a copy of p with a job's harness and model overrides
// applied on top of the effective override of every step before the merge gate
// run. The merge gate run's steps keep what the factory says.
func (p Pipeline) WithOverride(harnessName, model string) Pipeline {
	if harnessName == "" && model == "" {
		return p
	}
	overridden := p
	// Every step's effective harness/model is materialized below; clear the
	// pipeline-level defaults so subsequent EffectiveStep calls do not reapply a
	// pipeline model onto a step whose model was cleared by a harness switch.
	overridden.Harness, overridden.Model = "", ""
	overridden.OnMerge = cloneTriggerSpecs(p.OnMerge)
	if len(p.inheritedNonEmpty) > 0 {
		overridden.inheritedNonEmpty = maps.Clone(p.inheritedNonEmpty)
	}
	overridden.Steps = make([]runnerv1.Step, len(p.Steps))
	judged := p.mergeGateStart()
	for index, step := range p.Steps {
		effective := p.EffectiveStep(step)
		if effective.Gate == nil && effective.Trigger == nil && (judged < 0 || index < judged) {
			effective.Harness, effective.Model = harness.MergeOverride(effective.Harness, effective.Model, harnessName, model)
		}
		overridden.Steps[index] = effective
	}
	return overridden
}
