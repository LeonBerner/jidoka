package engine

import (
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestAReviewHistoryPutsAResumedRunsMarksOnTheReviewTheyAreAbout(t *testing.T) {
	firstHead, secondHead := strings.Repeat("1", 40), strings.Repeat("2", 40)
	reviewAt := func(head, verdict, text string) runnerv1.Review {
		return runnerv1.Review{Step: "review", Head: head, Verdict: verdict, Summary: "S", Findings: []runnerv1.ReviewFinding{{File: "a.go", Line: 1, Unambiguous: true, Text: text}}}
	}
	first, other := reviewAt(firstHead, runnerv1.ReviewRevisionNeeded, "Broken."), reviewAt(secondHead, runnerv1.ReviewAccepted, "Fine.")
	marked := reviewAt("", runnerv1.ReviewRevisionNeeded, "Broken.")
	marked.Findings[0].Reason = "The caller checks it."
	want := first
	want.Findings = marked.Findings
	if got := reviewHistory([][]runnerv1.Review{{first}, {marked, other}}); !reflect.DeepEqual(got, []runnerv1.Review{want, other}) {
		t.Fatalf("history = %+v", got)
	}
	large := strings.Repeat("x", 30<<10)
	old, recent := reviewAt(firstHead, runnerv1.ReviewAccepted, large), reviewAt(secondHead, runnerv1.ReviewAccepted, large)
	recent.Summary = "recent"
	history := reviewHistory([][]runnerv1.Review{{old}, {old}, {recent}})
	if err := runnerv1.ValidateReviews(history); err != nil || len(history) != 2 || history[1].Summary != "recent" {
		t.Fatalf("%d reviews, err = %v; want the newest that fit", len(history), err)
	}
}
