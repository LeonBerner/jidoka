package runnerv1

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	ReviewAccepted            = "accepted"
	ReviewRevisionNeeded      = "revision_needed"
	ReviewHumanDecisionNeeded = "human_decision_needed"
)

const (
	// MaxReviews caps the reviews one run reports, and the ones a later run of
	// its job gets.
	MaxReviews = 16
)

// Review is one review a run's agents wrote, and what was done about it. It is
// a claim for a later review to check: the steps that wrote it could write
// anything.
type Review struct {
	Step string `json:"step"`
	// Head is the commit it judged, or empty when the runner could not tell.
	Head     string          `json:"head,omitempty"`
	Verdict  string          `json:"verdict"`
	Summary  string          `json:"summary"`
	Findings []ReviewFinding `json:"findings,omitempty"`
	// FindingsDropped counts the findings left out to keep the reviews within
	// MaxControlFileBytes.
	FindingsDropped int `json:"findings_dropped,omitempty"`
}

type ReviewFinding struct {
	File        string `json:"file"`
	Line        int    `json:"line"`
	Unambiguous bool   `json:"unambiguous"`
	Text        string `json:"text"`
	// Addressed says the reviser reports it fixed, and Reason why the reviser
	// left it.
	Addressed bool   `json:"addressed"`
	Reason    string `json:"reason,omitempty"`
}

// ValidateReviewsSize reports reviews that do not fit in one control file.
func ValidateReviewsSize(reviews []Review) error {
	body, err := json.MarshalIndent(reviews, "", "  ")
	if err != nil {
		return err
	}
	if len(body) >= MaxControlFileBytes {
		return fmt.Errorf("the reviews are larger than %d bytes", MaxControlFileBytes)
	}
	return nil
}

// ValidateReviews reports reviews that no runner could read: too many or too
// large together. It also reports one with no step, an unknown verdict or a
// head that is no commit.
func ValidateReviews(reviews []Review) error {
	if len(reviews) > MaxReviews {
		return fmt.Errorf("more than %d reviews", MaxReviews)
	}
	for _, review := range reviews {
		if review.Step == "" {
			return errors.New("a review names no step")
		}
		switch review.Verdict {
		case ReviewAccepted, ReviewRevisionNeeded, ReviewHumanDecisionNeeded:
		default:
			return fmt.Errorf("a review has an unknown verdict %q", review.Verdict)
		}
		if review.Head != "" && !fullCommitSHA.MatchString(review.Head) {
			return fmt.Errorf("a review's head %q is not a full commit SHA", review.Head)
		}
		if review.FindingsDropped < 0 {
			return errors.New("a review dropped a negative number of findings")
		}
	}
	return ValidateReviewsSize(reviews)
}
