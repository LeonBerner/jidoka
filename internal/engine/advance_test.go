package engine

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestBackoffDoublesEachFailureUpToTheMost(t *testing.T) {
	for _, test := range []struct {
		wait     time.Duration
		failures int
		want     time.Duration
	}{
		{LeaseDuration, 0, LeaseDuration},
		{time.Second, 1, 2 * time.Second},
		{time.Second, 3, 8 * time.Second},
		{time.Minute, 4, maxPRBackoff},
		{time.Minute, 400, maxPRBackoff},
	} {
		if got := backoff(test.wait, test.failures); got != test.want {
			t.Errorf("backoff(%s, %d) = %s, want %s", test.wait, test.failures, got, test.want)
		}
	}
}

func TestAJobAwaitsWhatItsStateWaitsFor(t *testing.T) {
	for _, test := range []struct {
		state    jobs.State
		pr       int
		prState  jobs.PRState
		awaiting awaited
	}{
		{jobs.Working, 0, "", awaitRun},
		{jobs.Working, 7, jobs.PROpen, awaitRun},
		{jobs.Waiting, 0, "", awaitPerson},
		{jobs.PRReady, 7, jobs.PROpen, awaitPR},
		{jobs.PRReady, 7, "", awaitPR},
		{jobs.Failed, 7, jobs.PROpen, awaitPR},
		{jobs.Cancelled, 7, jobs.PROpen, awaitPR},
		{jobs.Failed, 0, "", awaitNothing},
		{jobs.Cancelled, 7, jobs.PRClosed, awaitNothing},
		{jobs.Done, 7, jobs.PRMerged, awaitNothing},
		{jobs.Done, 0, "", awaitNothing},
	} {
		job := jobstore.Job{Job: jobs.Job{State: test.state, PRNumber: test.pr, PRState: test.prState}}
		if got := awaiting(job); got != test.awaiting {
			t.Errorf("%s with pull request %d %q awaits %d, want %d", test.state, test.pr, test.prState, got, test.awaiting)
		}
	}
}

func TestTheRetryBackoffDoublesFromASecondToAnHour(t *testing.T) {
	want := map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 11: 1024 * time.Second, 12: 2048 * time.Second, 13: time.Hour, 40: time.Hour}
	for failures, wait := range want {
		if got := retryAfter(failures); got != wait {
			t.Errorf("retryAfter(%d) = %v, want %v", failures, got, wait)
		}
	}
}
