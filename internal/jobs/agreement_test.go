package jobs

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

var (
	allows = MergeGate{Decision: "approve", Risk: "low"}
	holds  = MergeGate{Decision: "human_review", Risk: "high"}
)

func judged(t *testing.T, job Job, verdict MergeGate) Job {
	t.Helper()
	job, _ = decide(t, job, with(succeeded(runnerv1.OutcomeNoChange, "Judged it."), func(e *RunEnded) {
		e.PR, e.Handover = openPR, &Handover{Watch: "watch-1", MergeGate: &verdict}
	}), now)
	if job.State != PRReady || (job.MergeGateAt == nil) != job.Eval {
		t.Fatalf("after the merge gate run: job = %+v, want its verdict waiting for an answer unless it is an eval job", job)
	}
	return job
}

func merged(peopleCommits *int) func(Job) Event {
	return func(job Job) Event {
		return PRSeen{Listed: job.Generation(), Number: 7, State: PRMerged, At: now, PeopleCommits: peopleCommits}
	}
}

func TestWhatAPersonDoesWithAPullRequestSettlesItsVerdict(t *testing.T) {
	later := now.Add(time.Minute)
	agreed, tooLoose, tooStrict := Agreement{Agreed: 1}, Agreement{TooLoose: 1}, Agreement{TooStrict: 1}
	for _, test := range []struct {
		name          string
		event         func(Job) Event
		allowed, held Agreement
		waits         bool
	}{
		{"merged from Jidoka", func(Job) Event { return Merged{By: "ana", Number: 7, Head: "abc123"} }, agreed, tooStrict, false},
		{"merged with no person's commit", merged(new(0)), agreed, tooStrict, false},
		{"merged with a person's commit", merged(new(1)), tooLoose, agreed, false},
		{"merged, and nobody can tell who committed", merged(nil), Agreement{}, Agreement{}, false},
		{"replied to", func(Job) Event { return Reply{By: "ana"} }, tooLoose, agreed, false},
		{"run again", func(Job) Event { return RunAgain{By: "ana", Touch: TouchRerun} }, tooLoose, agreed, false},
		{"asked for changes on the pull request", func(job Job) Event {
			return PRComments{Listed: job.Generation(), CommentBatch: CommentBatch{Through: later, Act: PRFix, By: "ana"}}
		}, tooLoose, agreed, false},
		{"closed", func(job Job) Event {
			return PRSeen{Listed: job.Generation(), Number: 7, State: PRClosed, At: later}
		}, tooLoose, agreed, false},
		{"merged by Jidoka", func(job Job) Event {
			return ChecksSeen{Listed: job.Generation(), Merged: true, At: later}
		}, Agreement{}, Agreement{}, false},
		{"fixed by PR Steward", func(job Job) Event {
			return StewardRequeue{Listed: job.Generation(), Retry: RetryPolicy{Retries: 1}}
		}, Agreement{}, Agreement{}, false},
		{"fixed for a review bot", func(job Job) Event {
			return PRComments{Listed: job.Generation(), CommentBatch: CommentBatch{Through: later, Act: PRFix, By: "lint[bot]", Bot: true, Retry: RetryPolicy{Retries: 1}}}
		}, Agreement{}, Agreement{}, false},
		{"still open", func(job Job) Event {
			return PRSeen{Listed: job.Generation(), Number: 7, State: PROpen, At: later}
		}, Agreement{}, Agreement{}, true},
		{"cancelled", func(Job) Event { return Cancel{By: "ana"} }, Agreement{}, Agreement{}, true},
		{"a check failed", func(job Job) Event {
			return ChecksSeen{Listed: job.Generation(), Failed: true, At: later}
		}, Agreement{}, Agreement{}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for verdict, want := range map[MergeGate]Agreement{allows: test.allowed, holds: test.held} {
				job := judged(t, Job{State: Working, UpdatedAt: t0}, verdict)
				next, _ := decide(t, job, test.event(job), later)
				if next.Agreement != want || (next.MergeGateAt != nil) != test.waits {
					t.Errorf("verdict %s: agreement = %+v, waits = %v, want %+v and %v", verdict.Decision, next.Agreement, next.MergeGateAt != nil, want, test.waits)
				}

				eval := judged(t, Job{State: Working, Eval: true, UpdatedAt: t0}, verdict)
				if event := test.event(eval); eval.Shipping != "" || !needsShipping(event) {
					if next, _ := decide(t, eval, event, later); next.Agreement != (Agreement{}) {
						t.Errorf("verdict %s on an eval job: agreement = %+v, want none", verdict.Decision, next.Agreement)
					}
				}
			}
		})
	}
}

func needsShipping(event Event) bool {
	switch event.(type) {
	case ChecksSeen, StewardRequeue:
		return true
	}
	return false
}

func TestAMergeFromJidokaCountsOnce(t *testing.T) {
	job := judged(t, Job{State: Working, UpdatedAt: t0}, allows)
	job, _ = decide(t, job, Merged{By: "ana", Number: 7, Head: "abc123"}, now)
	job, _ = decide(t, job, merged(new(0))(job), now)
	if want := (Agreement{Agreed: 1}); job.State != Done || job.Agreement != want {
		t.Fatalf("job = %+v, want done with agreement %+v", job, want)
	}
}

func TestAJobCountsEveryVerdictAPersonAnswered(t *testing.T) {
	job := judged(t, Job{State: Working, UpdatedAt: t0}, allows)
	job, _ = decide(t, job, Reply{By: "ana", Comments: []Comment{{Body: "Rename it."}}}, now)
	job = judged(t, job, allows)
	job, _ = decide(t, job, merged(new(0))(job), now)
	if want := (Agreement{Agreed: 1, TooLoose: 1}); job.Agreement != want || job.MergeGateAt != nil {
		t.Fatalf("agreement = %+v, waiting since %v, want %+v and nothing waiting", job.Agreement, job.MergeGateAt, want)
	}
}

func TestAVerdictThatHoldsTheMergeCountsAsHeld(t *testing.T) {
	for _, verdict := range []MergeGate{
		{Decision: "approve", Risk: "medium"},
		{Decision: "Approve", Risk: "low"},
		{Decision: "approve", Risk: "LOW"},
		{Decision: "approve", Risk: " low"},
	} {
		job := judged(t, Job{State: Working, UpdatedAt: t0}, verdict)
		job, _ = decide(t, job, merged(new(0))(job), now)
		if want := (Agreement{TooStrict: 1}); job.Agreement != want {
			t.Errorf("verdict %+v: agreement = %+v, want %+v", verdict, job.Agreement, want)
		}
	}
}

func TestAVerdictOutlivesACancel(t *testing.T) {
	job := judged(t, Job{State: Working, UpdatedAt: t0}, holds)
	job, _ = decide(t, job, Cancel{By: "ana"}, now)
	job, _ = decide(t, job, merged(new(0))(job), now)
	if want := (Agreement{TooStrict: 1}); job.State != Cancelled || job.Agreement != want {
		t.Fatalf("job = %+v, want cancelled with agreement %+v", job, want)
	}
}
