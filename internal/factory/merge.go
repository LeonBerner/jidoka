package factory

import (
	"regexp"
	"strconv"
	"strings"
)

// MergePolicy is how a pipeline lets its pull request merge, read from its
// `jidoka merge` step. The control plane takes it from the factory, never from
// a run, because every file a run writes is in reach of its agents.
type MergePolicy struct {
	// WithoutReview merges with no review verdict (--without-review).
	WithoutReview bool
	// RequireGate needs the merge gate's approval (--require-gate).
	RequireGate bool
	// Observe means the step runs with JIDOKA_AUTO_MERGE=false, so it
	// comments the gate's judgment and never merges.
	Observe bool
}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// MergePolicy returns the policy of the preset's last `jidoka merge` step. A
// preset without one, or whose merge step is more than that one command, has
// none: its pull requests stay open for a person.
func (p Preset) MergePolicy() (MergePolicy, bool) {
	for i := len(p.Steps) - 1; i >= 0; i-- {
		if policy, ok := parseMergeStep(p.Steps[i].Run); ok {
			return policy, true
		}
	}
	return MergePolicy{}, false
}

func parseMergeStep(run string) (MergePolicy, bool) {
	var policy MergePolicy
	words := strings.Fields(run)
	for len(words) > 0 && envAssignment.MatchString(words[0]) {
		name, value, _ := strings.Cut(words[0], "=")
		if name == "JIDOKA_AUTO_MERGE" && value != "true" {
			policy.Observe = true
		}
		words = words[1:]
	}
	if len(words) < 2 || words[0] != "jidoka" || words[1] != "merge" {
		return MergePolicy{}, false
	}
	for _, word := range words[2:] {
		name, value, hasValue := strings.Cut(word, "=")
		on := true
		if hasValue {
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return MergePolicy{}, false
			}
			on = parsed
		}
		switch name {
		case "--without-review":
			policy.WithoutReview = on
		case "--require-gate":
			policy.RequireGate = on
		default:
			return MergePolicy{}, false
		}
	}
	return policy, true
}
