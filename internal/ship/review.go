// Package ship holds the deterministic end of a job: reading the review's
// verdict and merging the pull request when the rules allow it. No agent
// decides whether a change merges.
package ship

import (
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// A revision is re-reviewed before publish, so a verdict other than accepted
// means the change still needs work or a person.
func mergeBlocker(review contract.Review) string {
	switch review.Verdict {
	case runnerv1.ReviewAccepted:
		return ""
	case runnerv1.ReviewRevisionNeeded:
		return "the review still asks for changes"
	default:
		if review.Summary != "" {
			return "the review needs a person's decision: " + review.Summary
		}
		return "the review needs a person's decision"
	}
}
