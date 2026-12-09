package factory

import (
	"fmt"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// checkoutStep is the step that fills a run's empty workspace. A run that starts
// past a pipeline's first step, a resumed run or a merge gate run, runs it first.
const checkoutStep = "checkout"

// MergePolicy returns the policy of the pipeline's last `jidoka merge` step. A
// pipeline without one, or whose merge step is more than that one command, has
// none: its pull requests stay open for a person. The control plane takes it
// from the factory, never from a run, because every file a run writes is in
// reach of its agents.
func (p Pipeline) MergePolicy() (runnerv1.MergePolicy, bool) {
	for i := len(p.Steps) - 1; i >= 0; i-- {
		if policy, ok := runnerv1.ParseMergeStep(p.Steps[i].Run); ok {
			return policy, true
		}
	}
	return runnerv1.MergePolicy{}, false
}

// BeforeMergeGate is the pipeline as a job's runs carry it out until it has a
// pull request: every step before the merge gate run, or every step when the
// pipeline has none.
func (p Pipeline) BeforeMergeGate() Pipeline {
	start := p.mergeGateStart()
	if start < 0 {
		return p
	}
	part := p
	part.Steps = slices.Clone(p.Steps[:start])
	return part
}

// MergeGate is the pipeline as its merge gate run carries it out: the checkout
// step, then every step from MergeGateRun on. The merge gate run starts in a
// fresh workspace at the head of the pull request that the runs before it
// opened, with nothing they left behind, so what it judges and hands over is
// its own. It is false when the pipeline has no merge gate run.
func (p Pipeline) MergeGate() (Pipeline, bool) {
	start := p.mergeGateStart()
	if start < 0 {
		return Pipeline{}, false
	}
	part := p
	part.Steps = append([]runnerv1.Step{p.Steps[slices.IndexFunc(p.Steps, isCheckout)]}, p.Steps[start:]...)
	return part, true
}

// mergeGateStart is the index of the step the merge gate run starts at, or -1
// when the pipeline has none.
func (p Pipeline) mergeGateStart() int {
	if p.MergeGateRun == "" {
		return -1
	}
	return slices.IndexFunc(p.Steps, func(step runnerv1.Step) bool { return step.Name == p.MergeGateRun })
}

func isCheckout(step runnerv1.Step) bool { return step.Name == checkoutStep }

// validateMergeGateRun checks the merge gate run that starts at the step named
// start. The run fills its workspace with the checkout step, so that step comes
// before start. It holds no gate, and the step before it is no gate either,
// because an approval resumes the run that paused. A pipeline that merges does
// it in its merge gate run, so only a run that started fresh at the pull
// request's head ever hands one over.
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
		if _, merges := runnerv1.ParseMergeStep(step.Run); merges {
			return fmt.Errorf("step %s: a pipeline merges only in its merge gate run; set merge_gate_run to a step at or before %s", step.Name, step.Name)
		}
	}
	return nil
}
