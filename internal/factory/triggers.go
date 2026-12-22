package factory

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type TriggerSpec struct {
	Pipeline string            `json:"pipeline"`
	Vars     map[string]string `json:"vars,omitempty"`
	// Sample is nil when every merge starts the pipeline.
	Sample *float64 `json:"sample,omitempty"`
}

// Samples depends only on the parent job, the target pipeline and the rate. So a
// retry, or a reload that reorders on_merge, gives the same answer.
func (s TriggerSpec) Samples(parentJobID string) bool {
	if s.Sample == nil {
		return true
	}
	sum := sha256.Sum256([]byte(parentJobID + "\x00" + s.Pipeline))
	const bits = 53 // A float64 holds every whole number of this many bits.
	place := float64(binary.BigEndian.Uint64(sum[:8])>>(64-bits)) / (1 << bits)
	return place < *s.Sample
}

func cloneTriggerSpec(spec TriggerSpec) TriggerSpec {
	copied := TriggerSpec{Pipeline: spec.Pipeline}
	if spec.Sample != nil {
		copied.Sample = new(*spec.Sample)
	}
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
	linked    bool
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

// validateTriggers also sets inheritedNonEmpty on each pipeline, so ResolveVars
// refuses an empty value up front.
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
