package factory

import (
	"fmt"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const checkoutStep = "checkout"

// The control plane takes the MergePolicy from the factory, never from a run,
// because every file a run writes is in reach of its agents.
func (p Pipeline) MergePolicy() (contract.MergePolicy, bool) {
	for i := len(p.Steps) - 1; i >= 0; i-- {
		if policy, ok := contract.ParseMergeStep(p.Steps[i].Run); ok {
			return policy, true
		}
	}
	return contract.MergePolicy{}, false
}

func (p Pipeline) BeforeMergeGate() Pipeline {
	start := p.mergeGateStart()
	if start < 0 {
		return p
	}
	part := p
	part.Steps = slices.Clone(p.Steps[:start])
	return part
}

// MergeGate starts in a fresh workspace at the pull request's head, so what it
// judges and hands over is its own.
func (p Pipeline) MergeGate() (Pipeline, bool) {
	start := p.mergeGateStart()
	if start < 0 {
		return Pipeline{}, false
	}
	part := p
	part.Steps = append([]runnerv1.Step{p.Steps[slices.IndexFunc(p.Steps, isCheckout)]}, p.Steps[start:]...)
	return part, true
}

func (p Pipeline) mergeGateStart() int {
	if p.MergeGateRun == "" {
		return -1
	}
	return slices.IndexFunc(p.Steps, func(step runnerv1.Step) bool { return step.Name == p.MergeGateRun })
}

func isCheckout(step runnerv1.Step) bool { return step.Name == checkoutStep }

// validateMergeGateRun refuses a gate just before start, because an approval
// resumes the run that paused. A pipeline that merges must merge in its merge
// gate run. So only a run that started fresh at the pull request's head hands
// one over.
func validateMergeGateRun(steps []runnerv1.Step, start string) error {
	first := len(steps)
	if start != "" {
		first = slices.IndexFunc(steps, func(step runnerv1.Step) bool { return step.Name == start })
		if first < 0 {
			return fmt.Errorf("merge_gate_run: no step is named %q", start)
		}
		if checkout := slices.IndexFunc(steps, isCheckout); checkout < 0 || checkout >= first {
			return fmt.Errorf("merge_gate_run: the merge gate run starts with the %s step, so one must come before %s", checkoutStep, start)
		}
		if before := steps[first-1]; before.Gate != nil {
			return fmt.Errorf("step %s: a gate cannot be the last step before the merge gate run", before.Name)
		}
		for _, step := range steps[first:] {
			if step.Gate != nil {
				return fmt.Errorf("step %s: a gate cannot be in the merge gate run", step.Name)
			}
		}
	}
	for _, step := range steps[:first] {
		if _, merges := contract.ParseMergeStep(step.Run); merges {
			return fmt.Errorf("step %s: a pipeline merges only in its merge gate run; set merge_gate_run to a step at or before %s", step.Name, step.Name)
		}
	}
	return nil
}
