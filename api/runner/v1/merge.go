package runnerv1

import (
	"regexp"
	"strconv"
	"strings"
)

// HandoffFDEnv names the file descriptor on which jidoka merge hands the pull
// request to the runner, as a JSON Ship. The runner opens it only for a merge
// step. So no other step can hand a pull request over, and nothing that an
// earlier step left running can either.
const HandoffFDEnv = "JIDOKA_HANDOFF_FD"

// MergePolicy is how a pipeline lets its pull request merge, read from its
// `jidoka merge` step.
type MergePolicy struct {
	// WithoutReview merges with no review verdict (--without-review).
	WithoutReview bool
	// RequireGate needs the merge gate's approval (--require-gate).
	RequireGate bool
	// Observe means the step runs with JIDOKA_AUTO_MERGE=false, so it
	// comments the gate's judgment and never merges.
	Observe bool
}

const (
	MergeGateApprove = "approve"
	MergeGateLowRisk = "low"
)

// MergeGateAllows reports whether a merge gate's verdict lets Jidoka merge without a person. Only
// these exact words do, so a verdict in any other spelling holds the pull request.
func MergeGateAllows(decision, risk string) bool {
	return decision == MergeGateApprove && risk == MergeGateLowRisk
}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// ParseMergeStep reads the policy of a step whose whole command is
// `jidoka merge`, after any variable assignments. Any other command, such as
// one that chains jidoka merge with something else, is not a merge step.
func ParseMergeStep(run string) (MergePolicy, bool) {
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
