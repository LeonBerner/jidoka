package factory

import runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"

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
