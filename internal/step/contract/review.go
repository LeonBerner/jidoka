package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

type Review struct {
	Verdict  string                   `json:"verdict"`
	Summary  string                   `json:"summary"`
	Findings []runnerv1.ReviewFinding `json:"findings"`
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
	case runnerv1.ReviewAccepted, runnerv1.ReviewRevisionNeeded, runnerv1.ReviewHumanDecisionNeeded:
		return review, nil
	case "":
		return review, errors.New("review.json has no verdict")
	default:
		return review, fmt.Errorf("review.json has an unknown verdict %q", review.Verdict)
	}
}

// SameReview reports whether two records are of one review, whatever each says was
// done about its findings.
func SameReview(one, other runnerv1.Review) bool {
	return one.Verdict == other.Verdict && one.Summary == other.Summary && one.FindingsDropped == other.FindingsDropped &&
		slices.EqualFunc(one.Findings, other.Findings, func(a, b runnerv1.ReviewFinding) bool {
			a.Addressed, a.Reason, b.Addressed, b.Reason = false, "", false, ""
			return a == b
		})
}

// ReviewsJSON is reviews as the review history holds them, indented so that an
// agent can read them a line at a time.
func ReviewsJSON(reviews []runnerv1.Review) ([]byte, error) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(reviews)
	return body.Bytes(), err
}

// FitReviews is the newest of reviews, oldest first, that stay within the
// limits of the protocol. When the newest alone is too large, it loses findings
// from its end.
func FitReviews(reviews []runnerv1.Review) []runnerv1.Review {
	reviews = slices.Clone(reviews[max(0, len(reviews)-runnerv1.MaxReviews):])
	for len(reviews) > 0 && runnerv1.ValidateReviewsSize(reviews) != nil {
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
