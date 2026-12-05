package factory

import "github.com/LeonBerner/jidoka/internal/protocol"

// MergePolicy returns the policy of the preset's last `jidoka merge` step. A
// preset without one, or whose merge step is more than that one command, has
// none: its pull requests stay open for a person. The control plane takes it
// from the factory, never from a run, because every file a run writes is in
// reach of its agents.
func (p Preset) MergePolicy() (protocol.MergePolicy, bool) {
	for i := len(p.Steps) - 1; i >= 0; i-- {
		if policy, ok := protocol.ParseMergeStep(p.Steps[i].Run); ok {
			return policy, true
		}
	}
	return protocol.MergePolicy{}, false
}
