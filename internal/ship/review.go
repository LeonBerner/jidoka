// Package ship holds the deterministic end of a job: reading the review's
// verdict and merging the pull request when the rules allow it. No agent
// decides whether a change merges.
package ship

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const (
	ReviewFile = "review.json"
	// FirstReviewFile is the review revise.sh set aside, with the reviser's
	// marks, before it had the change reviewed again.
	FirstReviewFile = "first-review.json"
)

const (
	Accepted            = runnerv1.ReviewAccepted
	RevisionNeeded      = runnerv1.ReviewRevisionNeeded
	HumanDecisionNeeded = runnerv1.ReviewHumanDecisionNeeded
)

type Finding = runnerv1.ReviewFinding

type Review struct {
	Verdict  string    `json:"verdict"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

var ErrNoReview = errors.New("the review step wrote no review.json")

func ReadReview(control string) (Review, error) {
	body, err := os.ReadFile(filepath.Join(control, ReviewFile))
	if errors.Is(err, os.ErrNotExist) {
		return Review{}, ErrNoReview
	}
	if err != nil {
		return Review{}, err
	}
	return ParseReview(body)
}

func ParseReview(body []byte) (Review, error) {
	var review Review
	if err := json.Unmarshal(body, &review); err != nil {
		return review, fmt.Errorf("review.json is not valid JSON: %w", err)
	}
	switch review.Verdict {
	case Accepted, RevisionNeeded, HumanDecisionNeeded:
		return review, nil
	case "":
		return review, errors.New("review.json has no verdict")
	default:
		return review, fmt.Errorf("review.json has an unknown verdict %q", review.Verdict)
	}
}

// mergeBlocker says why a review stops a merge, or "" when it allows one. A
// revision is re-reviewed before publish, so a verdict other than accepted
// means the change still needs work or a person.
func mergeBlocker(review Review) string {
	switch review.Verdict {
	case Accepted:
		return ""
	case RevisionNeeded:
		return "the review still asks for changes"
	default:
		if review.Summary != "" {
			return "the review needs a person's decision: " + review.Summary
		}
		return "the review needs a person's decision"
	}
}
