package engine

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const (
	firstHead  = "1111111111111111111111111111111111111111"
	secondHead = "2222222222222222222222222222222222222222"
)

func reviewAt(head, verdict, text string) runnerv1.Review {
	return runnerv1.Review{Step: "review", Head: head, Verdict: verdict, Summary: "S", Findings: []runnerv1.ReviewFinding{{File: "a.go", Line: 1, Unambiguous: true, Text: text}}}
}

func historyOf(t *testing.T, request *runnerv1.RunRequest) []runnerv1.Review {
	t.Helper()
	body, ok := request.Files[runnerv1.ReviewHistoryFile]
	if !ok {
		return nil
	}
	var history []runnerv1.Review
	if err := json.Unmarshal([]byte(body), &history); err != nil {
		t.Fatal(err)
	}
	return history
}

func TestLaterRunsGetTheReviewsOfTheRunsBefore(t *testing.T) {
	e := newMergingEngine(t)
	judgedPull(e)
	job := newJob(t, e, jobstore.NewJob{})
	first := assignRun(t, e)
	if _, ok := first.Files[runnerv1.ReviewHistoryFile]; ok {
		t.Fatal("a job's first run gets a review history")
	}
	found, again := reviewAt(firstHead, ship.RevisionNeeded, "Broken."), reviewAt(secondHead, ship.Accepted, "Fine.")
	found.Findings[0].Addressed = true
	opening := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
	opening.Reviews = []runnerv1.Review{found, again}
	complete(t, e, first.RunID, opening)

	gate := assignRun(t, e)
	if got := historyOf(t, gate); gate.HeadSHA != "sha1" || !reflect.DeepEqual(got, opening.Reviews) {
		t.Fatalf("the merge gate run at %q gets %+v, want %+v", gate.HeadSHA, got, opening.Reviews)
	}
	final := reviewAt(secondHead, ship.HumanDecisionNeeded, "Pick one.")
	judged := succeed(runnerv1.OutcomeNoChange, "Left open.")
	judged.Reviews = []runnerv1.Review{final}
	complete(t, e, gate.RunID, judged)

	if _, err := e.Store.Reply(t.Context(), job.ID, "alice", "", []jobs.Comment{{Body: "Use the first"}}); err != nil {
		t.Fatal(err)
	}
	if got := historyOf(t, assignRun(t, e)); !reflect.DeepEqual(got, []runnerv1.Review{found, again, final}) {
		t.Fatalf("the run after a reply gets %+v, oldest first", got)
	}
	if len(e.Factory.Files) != 0 {
		t.Fatalf("the history leaked into the factory's files: %v", e.Factory.Files)
	}

	newJob(t, e, jobstore.NewJob{SourceKey: "api:other"})
	if got := historyOf(t, assignRun(t, e)); got != nil {
		t.Fatalf("another job gets %+v", got)
	}
}

// Reviews a run reports are claims for the next reviewer. What the merge reads
// is the verdict the merge gate run handed over.
func TestAReportedReviewCannotChangeTheVerdictTheMergeReads(t *testing.T) {
	for _, test := range []struct {
		name, reported, handed string
		blocked                bool
	}{
		{"a reported approval does not stand in for the verdict", ship.Accepted, ship.RevisionNeeded, true},
		{"nor for a missing review", ship.Accepted, "", true},
		{"a reported objection does not hold an accepted change", ship.RevisionNeeded, ship.Accepted, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newMergingEngine(t)
			e.AutoMerges = autoMerging(true)
			pull := judgedPull(e)
			job := newJob(t, e, jobstore.NewJob{})
			reports := []runnerv1.Review{reviewAt(firstHead, test.reported, "Told you.")}
			opening := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
			opening.Reviews = reports
			complete(t, e, assignRun(t, e).RunID, opening)
			judged := succeed(runnerv1.OutcomeNoChange, "Judged.")
			judged.Reviews, judged.Ship = reports, &runnerv1.Ship{Verdict: test.handed, Head: pull.PR.HeadSHA}
			complete(t, e, assignRun(t, e).RunID, judged)

			var watch ship.Watch
			if err := json.Unmarshal([]byte(jobOf(t, e, job.ID).Shipping), &watch); err != nil {
				t.Fatal(err)
			}
			if got := watch.Hold != ""; got != test.blocked {
				t.Fatalf("hold = %q, want blocked %t", watch.Hold, test.blocked)
			}
		})
	}
}

func TestACompletionWithReviewsNoRunnerCouldReportIsRefused(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	for _, reviews := range [][]runnerv1.Review{
		{reviewAt(firstHead, "approve", "x")},
		{reviewAt(firstHead, ship.Accepted, strings.Repeat("x", runnerv1.MaxControlFileBytes))},
	} {
		completion := succeed(runnerv1.OutcomeNoChange, "Done.")
		completion.Reviews = reviews
		if err := e.Complete(t.Context(), run.RunID, completion); !errors.Is(err, ErrInvalidCompletion) {
			t.Fatalf("err = %v, want ErrInvalidCompletion", err)
		}
	}
}

func TestAReviewHistoryPutsAResumedRunsMarksOnTheReviewTheyAreAbout(t *testing.T) {
	first, other := reviewAt(firstHead, ship.RevisionNeeded, "Broken."), reviewAt(secondHead, ship.Accepted, "Fine.")
	marked := reviewAt("", ship.RevisionNeeded, "Broken.")
	marked.Findings[0].Reason = "The caller checks it."
	want := first
	want.Findings = marked.Findings
	if got := reviewHistory([][]runnerv1.Review{{first}, {marked, other}}); !reflect.DeepEqual(got, []runnerv1.Review{want, other}) {
		t.Fatalf("history = %+v", got)
	}
	large := strings.Repeat("x", 30<<10)
	old, recent := reviewAt(firstHead, ship.Accepted, large), reviewAt(secondHead, ship.Accepted, large)
	recent.Summary = "recent"
	history := reviewHistory([][]runnerv1.Review{{old}, {old}, {recent}})
	if err := runnerv1.ValidateReviews(history); err != nil || len(history) != 2 || history[1].Summary != "recent" {
		t.Fatalf("%d reviews, err = %v; want the newest that fit", len(history), err)
	}
}
