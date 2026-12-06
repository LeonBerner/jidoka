package e2e

import (
	"fmt"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// deadlineGrace is how long before the test binary's deadline a wait gives up,
// so the test fails with its own message rather than the binary's panic.
const deadlineGrace = 10 * time.Second

// waitDeadline is when a wait gives up: just before the test binary must end,
// as go test -timeout sets it. A loaded machine runs the same steps slower, so
// a fixed wait fails runs that are still making progress.
func waitDeadline(t *testing.T) time.Time {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return deadline.Add(-deadlineGrace)
	}
	return time.Now().Add(10 * time.Minute)
}

// stateReached says whether a ticket in state has reached want. It returns an
// error when the ticket has ended in another final state, since it will not
// move again without a person.
func stateReached(state, want jobs.State) (bool, error) {
	if state == want {
		return true, nil
	}
	switch state {
	case jobs.Done, jobs.Failed, jobs.Cancelled:
		return false, fmt.Errorf("ticket ended %s, want %s", state, want)
	}
	return false, nil
}

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := waitDeadline(t)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStateReachedWaitsOnlyWhileTheTicketCanStillMove(t *testing.T) {
	for _, test := range []struct {
		state, want jobs.State
		reached     bool
		ended       bool
	}{
		{jobs.Done, jobs.Done, true, false},
		{jobs.Working, jobs.Done, false, false},
		{jobs.PRReady, jobs.Done, false, false},
		{jobs.Failed, jobs.Done, false, true},
		{jobs.Cancelled, jobs.Done, false, true},
		{jobs.Done, jobs.Failed, false, true},
		{jobs.Failed, jobs.Failed, true, false},
	} {
		reached, err := stateReached(test.state, test.want)
		if reached != test.reached || (err != nil) != test.ended {
			t.Errorf("stateReached(%s, %s) = %v, %v", test.state, test.want, reached, err)
		}
	}
}
