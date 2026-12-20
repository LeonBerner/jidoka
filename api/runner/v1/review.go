package runnerv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// ReviewHistoryFile is where a run finds the reviews that the runs of its
	// job before it reported, among its Files. It is prompts/, which no step of
	// a sandboxed run can change. Nothing that decides a merge reads it.
	ReviewHistoryFile = "prompts/review-history.json"
)

// Review is one review a run's agents wrote, and what was done about it. It is
// a claim for a later review to check: the steps that wrote it could write
// anything.
type Review struct {
	// Step is the step that left it.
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

// Same reports whether two records are of one review, whatever each says was
// done about its findings.
func (r Review) Same(other Review) bool {
	return r.Verdict == other.Verdict && r.Summary == other.Summary && r.FindingsDropped == other.FindingsDropped &&
		slices.EqualFunc(r.Findings, other.Findings, func(a, b ReviewFinding) bool {
			a.Addressed, a.Reason, b.Addressed, b.Reason = false, "", false, ""
			return a == b
		})
}

// ReviewsJSON is reviews as the review history holds them, indented so that an
// agent can read them a line at a time.
func ReviewsJSON(reviews []Review) ([]byte, error) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(reviews)
	return body.Bytes(), err
}

// FitReviews is the newest of reviews, oldest first, that stay within
// MaxReviews and MaxControlFileBytes. When the newest alone is too large, it
// loses findings from its end.
func FitReviews(reviews []Review) []Review {
	reviews = slices.Clone(reviews[max(0, len(reviews)-MaxReviews):])
	for len(reviews) > 0 && validateReviewsSize(reviews) != nil {
		newest := &reviews[len(reviews)-1]
		switch {
		case len(reviews) > 1:
			reviews = reviews[1:]
		case len(newest.Findings) > 0:
			newest.Findings = newest.Findings[:len(newest.Findings)-1]
			newest.FindingsDropped++
		default:
			return nil
		}
	}
	return reviews
}

func validateReviewsSize(reviews []Review) error {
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
	return validateReviewsSize(reviews)
}
