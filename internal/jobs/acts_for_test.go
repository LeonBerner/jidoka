package jobs

import (
	"testing"
	"time"
)

func TestActsForNamesOneKind(t *testing.T) {
	for _, test := range []struct {
		who                     ActsFor
		user, host, app, source string
	}{
		{who: ActsForUser("u_1"), user: "u_1"},
		{who: ActsForApp("git.example.com", "77"), host: "git.example.com", app: "77"},
		{who: ActsForTracker("linear"), source: "linear"},
		{who: ActsForOperator},
		{who: ""},
		{who: ActsForUser("")},
		{who: ActsForApp("", "77")},
		{who: "user"},
	} {
		user, isUser := test.who.User()
		host, app, isApp := test.who.App()
		source, isTracker := test.who.Tracker()
		if isUser != (test.user != "") || user != test.user {
			t.Errorf("%q.User() = %q, %v", test.who, user, isUser)
		}
		if isApp != (test.app != "") || (host != test.host || app != test.app) {
			t.Errorf("%q.App() = %q, %q, %v", test.who, host, app, isApp)
		}
		if isTracker != (test.source != "") || source != test.source {
			t.Errorf("%q.Tracker() = %q, %v", test.who, source, isTracker)
		}
	}
}

// Whoever runs a job again is who it acts for from then on. A reply that a run
// is there to read, an approval and Jidoka's own events leave that as it is.
func TestAJobActsForWhoeverLastRanIt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ann, ben := ActsForUser("ann"), ActsForUser("ben")
	for _, test := range []struct {
		name  string
		job   Job
		event Event
		want  ActsFor
	}{
		{"run again", Job{State: Failed}, RunAgain{By: "ben", ActsFor: ben}, ben},
		{"a reply to a job that ended", Job{State: Done}, Reply{By: "ben", ActsFor: ben}, ben},
		{"a reply during a run", Job{State: Working}, Reply{By: "ben", ActsFor: ben}, ann},
		{"a reply at a gate", Job{State: Waiting}, Reply{By: "ben", ActsFor: ben}, ann},
		{"an approval", Job{State: Waiting}, GateApproved{By: "ben", NextStep: "push", CheckpointRun: "r"}, ann},
		{"a command on the pull request", Job{State: Failed, PRNumber: 1}, PRComments{Listed: Generation{State: Failed}, Through: now, Act: PRRetry, By: "ben", ActsFor: ben}, ben},
		{"a review on the pull request", Job{State: PRReady, PRNumber: 1}, PRComments{Listed: Generation{State: PRReady}, Through: now, Act: PRFix, By: "ben", ActsFor: ben}, ben},
		{"a review bot", Job{State: PRReady, PRNumber: 1}, PRComments{Listed: Generation{State: PRReady}, Through: now, Act: PRFix, By: "lint[bot]", Bot: true, Retry: RetryPolicy{Retries: 1}}, ann},
		{"PR Steward", Job{State: PRReady, Shipping: "{}"}, StewardRequeue{Listed: Generation{State: PRReady}, Retry: RetryPolicy{Retries: 1}}, ann},
	} {
		test.job.ActsFor = ann
		next, _, err := Decide(test.job, test.event, now)
		if err != nil || next.ActsFor != test.want {
			t.Errorf("%s: acts for %q, %v; want %q", test.name, next.ActsFor, err, test.want)
		}
	}
}

// The run an approval starts needs the branch to be where it was. A retry of
// that run, and any other run, does not.
func TestOnlyTheRunAnApprovalStartsNeedsTheApprovedHead(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	approved, _, err := Decide(Job{State: Waiting, Gate: &Gate{Step: "approve"}}, GateApproved{By: "ann", NextStep: "push", CheckpointRun: "r", Head: "abc"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if head, ok := approved.ApprovedHead(); !ok || head != "abc" {
		t.Fatalf("ApprovedHead = %q, %v; want abc", head, ok)
	}
	retried := approved
	retried.Retried[RunnerLost] = 1
	if _, ok := retried.ApprovedHead(); ok {
		t.Error("a retry needs the approved head")
	}
	failed := approved
	failed.State = Failed
	again, _, err := Decide(failed, RunAgain{By: "ann", FromStep: "push", CheckpointRun: "r"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.ApprovedHead(); ok {
		t.Error("a run a person resumed needs the approved head")
	}
	// No branch when the gate was approved is a head too: one that appears
	// later was pushed after it.
	approved.Gate.Head = ""
	if head, ok := approved.ApprovedHead(); !ok || head != "" {
		t.Errorf("ApprovedHead = %q, %v; want none, and true", head, ok)
	}
}
