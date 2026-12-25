package engine_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/step/contract"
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
	body, ok := request.Files[contract.ReviewHistoryFile]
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
	if _, ok := first.Files[contract.ReviewHistoryFile]; ok {
		t.Fatal("a job's first run gets a review history")
	}
	found, again := reviewAt(firstHead, runnerv1.ReviewRevisionNeeded, "Broken."), reviewAt(secondHead, runnerv1.ReviewAccepted, "Fine.")
	found.Findings[0].Addressed = true
	opening := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
	opening.Reviews = []runnerv1.Review{found, again}
	complete(t, e, first.RunID, opening)

	gate := assignRun(t, e)
	if got := historyOf(t, gate); gate.HeadSHA != "sha1" || !reflect.DeepEqual(got, opening.Reviews) {
		t.Fatalf("the merge gate run at %q gets %+v, want %+v", gate.HeadSHA, got, opening.Reviews)
	}
	final := reviewAt(secondHead, runnerv1.ReviewHumanDecisionNeeded, "Pick one.")
	judged := succeed(runnerv1.OutcomeNoChange, "Left open.")
	judged.Reviews = []runnerv1.Review{final}
	complete(t, e, gate.RunID, judged)

	if _, err := e.Store.Reply(t.Context(), job.ID, "alice", "", []jobs.Comment{{Body: "Use the first"}}); err != nil {
		t.Fatal(err)
	}
	if got := historyOf(t, assignRun(t, e)); !reflect.DeepEqual(got, []runnerv1.Review{found, again, final}) {
		t.Fatalf("the run after a reply gets %+v, oldest first", got)
	}
	if len(factoryOf(e).Files) != 0 {
		t.Fatalf("the history leaked into the factory's files: %v", factoryOf(e).Files)
	}

	newJob(t, e, jobstore.NewJob{SourceKey: "api:other"})
	if got := historyOf(t, assignRun(t, e)); got != nil {
		t.Fatalf("another job gets %+v", got)
	}
}

func TestAReportedReviewCannotChangeTheVerdictTheMergeReads(t *testing.T) {
	for _, test := range []struct {
		name, reported, handed string
		blocked                bool
	}{
		{"a reported approval does not stand in for the verdict", runnerv1.ReviewAccepted, runnerv1.ReviewRevisionNeeded, true},
		{"nor for a missing review", runnerv1.ReviewAccepted, "", true},
		{"a reported objection does not hold an accepted change", runnerv1.ReviewRevisionNeeded, runnerv1.ReviewAccepted, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newMergingEngine(t)
			setAutoMerge(e, "owner/repo", true)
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
		{reviewAt(firstHead, runnerv1.ReviewAccepted, strings.Repeat("x", runnerv1.MaxControlFileBytes))},
	} {
		completion := succeed(runnerv1.OutcomeNoChange, "Done.")
		completion.Reviews = reviews
		if err := e.Complete(t.Context(), run.RunID, completion); !errors.Is(err, engine.ErrInvalidCompletion) {
			t.Fatalf("err = %v, want ErrInvalidCompletion", err)
		}
	}
}
