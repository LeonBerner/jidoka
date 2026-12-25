package contract

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func reviewOf(summary string, findings int, text string) runnerv1.Review {
	review := runnerv1.Review{Step: "review", Verdict: runnerv1.ReviewRevisionNeeded, Summary: summary}
	for range findings {
		review.Findings = append(review.Findings, runnerv1.ReviewFinding{File: "a.go", Line: 1, Text: text})
	}
	return review
}

func TestFitReviewsKeepsTheNewestThatFit(t *testing.T) {
	var many []runnerv1.Review
	for range runnerv1.MaxReviews {
		many = append(many, reviewOf("old", 0, ""))
	}
	many = append(many, reviewOf("newest", 0, ""))
	if got := FitReviews(many); len(got) != runnerv1.MaxReviews || got[len(got)-1].Summary != "newest" {
		t.Fatalf("kept %d reviews, newest %q", len(got), got[len(got)-1].Summary)
	}

	large := strings.Repeat("<", 2<<10)
	fitted := FitReviews([]runnerv1.Review{reviewOf("first", 3, large), reviewOf("second", 3, large)})
	if len(fitted) != 1 || fitted[0].Summary != "second" || len(fitted[0].Findings) != 3 {
		t.Fatalf("fitted = %d reviews", len(fitted))
	}

	whole := reviewOf("only", 100, large)
	cut := FitReviews([]runnerv1.Review{whole})
	if len(cut) != 1 || len(cut[0].Findings) == 0 || cut[0].FindingsDropped == 0 || len(cut[0].Findings)+cut[0].FindingsDropped != 100 {
		t.Fatalf("cut = %d reviews", len(cut))
	}
	if len(whole.Findings) != 100 || whole.FindingsDropped != 0 {
		t.Fatal("FitReviews changed the review it was given")
	}
	for _, reviews := range [][]runnerv1.Review{fitted, cut} {
		if err := runnerv1.ValidateReviews(reviews); err != nil {
			t.Errorf("what FitReviews keeps is refused: %v", err)
		}
		if body, err := ReviewsJSON(reviews); err != nil || len(body) > runnerv1.MaxControlFileBytes {
			t.Errorf("the history file has %d bytes, err = %v", len(body), err)
		}
	}
	if got := FitReviews(nil); len(got) != 0 {
		t.Fatalf("no reviews fit to %+v", got)
	}
}
