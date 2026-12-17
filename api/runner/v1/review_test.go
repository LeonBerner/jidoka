package runnerv1

import (
	"strings"
	"testing"
)

const reviewHead = "1111111111111111111111111111111111111111"

func reviewOf(summary string, findings int, text string) Review {
	review := Review{Step: "review", Head: reviewHead, Verdict: ReviewRevisionNeeded, Summary: summary}
	for range findings {
		review.Findings = append(review.Findings, ReviewFinding{File: "a.go", Line: 1, Text: text})
	}
	return review
}

func TestFitReviewsKeepsTheNewestThatFit(t *testing.T) {
	var many []Review
	for range MaxReviews {
		many = append(many, reviewOf("old", 0, ""))
	}
	many = append(many, reviewOf("newest", 0, ""))
	if got := FitReviews(many); len(got) != MaxReviews || got[len(got)-1].Summary != "newest" {
		t.Fatalf("kept %d reviews, newest %q", len(got), got[len(got)-1].Summary)
	}

	large := strings.Repeat("<", 2<<10)
	fitted := FitReviews([]Review{reviewOf("first", 3, large), reviewOf("second", 3, large)})
	if len(fitted) != 1 || fitted[0].Summary != "second" || len(fitted[0].Findings) != 3 {
		t.Fatalf("fitted = %d reviews", len(fitted))
	}

	whole := reviewOf("only", 100, large)
	cut := FitReviews([]Review{whole})
	if len(cut) != 1 || len(cut[0].Findings) == 0 || cut[0].FindingsDropped == 0 || len(cut[0].Findings)+cut[0].FindingsDropped != 100 {
		t.Fatalf("cut = %d reviews", len(cut))
	}
	if len(whole.Findings) != 100 || whole.FindingsDropped != 0 {
		t.Fatal("FitReviews changed the review it was given")
	}
	for _, reviews := range [][]Review{fitted, cut} {
		if err := ValidateReviews(reviews); err != nil {
			t.Errorf("what FitReviews keeps is refused: %v", err)
		}
		if body, err := ReviewsJSON(reviews); err != nil || len(body) > MaxControlFileBytes {
			t.Errorf("the history file has %d bytes, err = %v", len(body), err)
		}
	}
	if got := FitReviews(nil); len(got) != 0 {
		t.Fatalf("no reviews fit to %+v", got)
	}
}

func TestValidateReviewsRefusesWhatNoRunnerCouldReport(t *testing.T) {
	for name, change := range map[string]func(*Review){
		"no step":             func(r *Review) { r.Step = "" },
		"an unknown verdict":  func(r *Review) { r.Verdict = "approve" },
		"a head of no commit": func(r *Review) { r.Head = "main" },
		"too large":           func(r *Review) { r.Summary = strings.Repeat("x", MaxControlFileBytes) },
		"negative dropped":    func(r *Review) { r.FindingsDropped = -1 },
	} {
		review := reviewOf("s", 1, "t")
		change(&review)
		if ValidateReviews([]Review{review}) == nil {
			t.Errorf("a review with %s is accepted", name)
		}
	}
	if ValidateReviews(make([]Review, MaxReviews+1)) == nil {
		t.Error("too many reviews are accepted")
	}
	noHead := reviewOf("s", 1, "t")
	noHead.Head = ""
	if err := ValidateReviews([]Review{noHead}); err != nil {
		t.Errorf("a review whose head is not known is refused: %v", err)
	}
}
