package factory

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

type TriggerSpec struct {
	Pipeline string            `json:"pipeline"`
	Vars     map[string]string `json:"vars,omitempty"`
}

func cloneTriggerSpec(spec TriggerSpec) TriggerSpec {
	copied := TriggerSpec{Pipeline: spec.Pipeline}
	if len(spec.Vars) > 0 {
		copied.Vars = maps.Clone(spec.Vars)
	}
	return copied
}

func cloneTriggerSpecs(specs []TriggerSpec) []TriggerSpec {
	if len(specs) == 0 {
		return nil
	}
	copied := make([]TriggerSpec, len(specs))
	for i, spec := range specs {
		copied[i] = cloneTriggerSpec(spec)
	}
	return copied
}

type triggerEdge struct {
	label     string
	varSource string
	target    string
	vars      map[string]string
	// linked means the target is one a trigger step's control file may ask
	// for. Each entry gives its own vars, so the control plane checks the
	// target's inputs when the step runs.
	linked bool
}

func pipelineTriggerEdges(p Pipeline) []triggerEdge {
	var edges []triggerEdge
	for _, step := range p.Steps {
		if step.Trigger == nil {
			continue
		}
		for _, target := range step.Trigger.Pipelines {
			edges = append(edges, triggerEdge{label: "step " + step.Name + ": trigger", varSource: "trigger", target: target, linked: true})
		}
		if step.Trigger.From != "" {
			continue
		}
		edges = append(edges, triggerEdge{
			label:     "step " + step.Name + ": trigger",
			varSource: "trigger",
			target:    step.Trigger.Pipeline,
			vars:      step.Trigger.Vars,
		})
	}
	for idx, spec := range p.OnMerge {
		label := "on_merge"
		if len(p.OnMerge) > 1 {
			label = fmt.Sprintf("on_merge[%d]", idx)
		}
		edges = append(edges, triggerEdge{
			label:     label,
			varSource: "on_merge",
			target:    spec.Pipeline,
			vars:      spec.Vars,
		})
	}
	return edges
}

// validateTriggers checks every trigger step and on_merge entry after extends
// resolution. It checks these things:
//   - Target pipelines exist.
//   - Trigger vars match declared child inputs (without repo) and satisfy value
//     limits.
//   - Every required child input is provided via non-empty trigger vars or a
//     same-named non-empty input on the parent pipeline. This includes chained
//     trigger/on_merge graphs.
//   - The combined trigger + on_merge graph is acyclic.
//
// It also records inherited
// non-empty input constraints on each pipeline so ResolveVars rejects empty
// overrides up front.
func validateTriggers(pipelines map[string]Pipeline, names []string) error {
	for _, name := range names {
		pipeline := pipelines[name]
		for _, edge := range pipelineTriggerEdges(pipeline) {
			target, ok := pipelines[edge.target]
			if !ok {
				return fmt.Errorf("%s: %s references unknown pipeline %q", pipeline.Name, edge.label, edge.target)
			}
			if edge.linked {
				continue
			}
			for _, varName := range slices.Sorted(maps.Keys(edge.vars)) {
				if varName == ReservedInputRepo {
					return fmt.Errorf("%s: %s var %q is reserved", pipeline.Name, edge.label, varName)
				}
				if _, declared := target.Inputs[varName]; !declared {
					return fmt.Errorf("%s: %s var %q is not an input of pipeline %q", pipeline.Name, edge.label, varName, target.Name)
				}
				if err := ValidateInputValue(varName, edge.vars[varName]); err != nil {
					return fmt.Errorf("%s: %s %w", pipeline.Name, edge.label, err)
				}
			}
			for _, req := range target.RequiredInputs() {
				if val, provided := edge.vars[req]; provided {
					if val == "" {
						return fmt.Errorf("%s: %s pipeline %q requires non-empty input %q", pipeline.Name, edge.label, target.Name, req)
					}
					continue
				}
				parentIn, inherited := pipeline.Inputs[req]
				if !inherited {
					return fmt.Errorf("%s: %s pipeline %q requires input %q, which is not provided in %s.vars or declared on pipeline %q", pipeline.Name, edge.label, target.Name, req, edge.varSource, pipeline.Name)
				}
				if parentIn.Default != nil && *parentIn.Default == "" {
					return fmt.Errorf("%s: %s pipeline %q requires non-empty input %q, but pipeline %q declares input %q with an empty default", pipeline.Name, edge.label, target.Name, req, pipeline.Name, req)
				}
			}
		}
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(pipelines))
	postOrder := make([]string, 0, len(names))
	var visit func(name string, path []string) error
	visit = func(name string, path []string) error {
		state[name] = visiting
		nextPath := append(path, name)
		for _, edge := range pipelineTriggerEdges(pipelines[name]) {
			switch state[edge.target] {
			case visiting:
				idx := slices.Index(nextPath, edge.target)
				cycle := strings.Join(append(append([]string(nil), nextPath[idx:]...), edge.target), " -> ")
				return fmt.Errorf("trigger cycle: %s", cycle)
			case unvisited:
				if err := visit(edge.target, nextPath); err != nil {
					return err
				}
			}
		}
		state[name] = visited
		postOrder = append(postOrder, name)
		return nil
	}
	for _, name := range names {
		if state[name] == unvisited {
			if err := visit(name, nil); err != nil {
				return err
			}
		}
	}

	// Propagate non-empty input constraints bottom-up along the acyclic trigger
	// graph. Then chained inheritance (A -> B -> C) rejects empty defaults or
	// empty vars overrides. It also marks optional parent inputs that cannot
	// accept "".
	nonEmpty := make(map[string]map[string]string, len(pipelines))
	for _, name := range postOrder {
		pipeline := pipelines[name]
		required := make(map[string]string)
		for _, req := range pipeline.RequiredInputs() {
			required[req] = pipeline.Name
		}
		var inheritedNonEmpty map[string]string
		for _, edge := range pipelineTriggerEdges(pipeline) {
			if edge.linked {
				continue
			}
			target := pipelines[edge.target]
			targetNonEmpty := nonEmpty[edge.target]
			for _, req := range slices.Sorted(maps.Keys(targetNonEmpty)) {
				downstream := targetNonEmpty[req]
				if val, provided := edge.vars[req]; provided {
					if val == "" {
						if downstream == target.Name {
							return fmt.Errorf("%s: %s pipeline %q requires non-empty input %q", pipeline.Name, edge.label, target.Name, req)
						}
						return fmt.Errorf("%s: %s pipeline %q requires non-empty input %q (inherited by downstream pipeline %q)", pipeline.Name, edge.label, target.Name, req, downstream)
					}
					continue
				}
				parentIn, inherited := pipeline.Inputs[req]
				if !inherited {
					continue
				}
				if parentIn.Default != nil && *parentIn.Default == "" {
					if downstream == target.Name {
						return fmt.Errorf("%s: %s pipeline %q requires non-empty input %q, but pipeline %q declares input %q with an empty default", pipeline.Name, edge.label, target.Name, req, pipeline.Name, req)
					}
					return fmt.Errorf("%s: %s pipeline %q requires non-empty input %q (inherited by downstream pipeline %q), but pipeline %q declares input %q with an empty default", pipeline.Name, edge.label, target.Name, req, downstream, pipeline.Name, req)
				}
				if _, exists := required[req]; !exists {
					required[req] = downstream
				}
				if !parentIn.Required() {
					if inheritedNonEmpty == nil {
						inheritedNonEmpty = make(map[string]string)
					}
					if _, exists := inheritedNonEmpty[req]; !exists {
						inheritedNonEmpty[req] = downstream
					}
				}
			}
		}
		nonEmpty[name] = required
		pipeline.inheritedNonEmpty = inheritedNonEmpty
		pipeline.nonEmptyComputed = true
		pipelines[name] = pipeline
	}
	return nil
}
