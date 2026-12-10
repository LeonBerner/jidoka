package jobs

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// A job takes one of its project's places when a runner claims its run, and
// keeps it through every later run of the same work: its merge gate run and a
// resume after a gate. It gives the place back when it stops working or waiting,
// so the next run after a person sends it back to work takes a place again.
func TestAJobHoldsItsPlaceFromItsClaimedRunUntilItStopsWorking(t *testing.T) {
	steps := []struct {
		event Event
		state State
		holds bool
	}{
		{RunStarted{Run: "run_1"}, Working, true},
		{with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) { e.Run, e.PR, e.MergeGateHead = "run_1", openPR, "abc123" }), Working, true},
		{RunStarted{Run: "run_2"}, Working, true},
		{with(succeeded(runnerv1.OutcomePRReady, "Judged it."), func(e *RunEnded) { e.PR = openPR }), PRReady, false},
		{InputAdded{Input: Input{Kind: "comment", By: "ana", Body: "Also fix the docs."}}, Working, false},
		{RunStarted{Run: "run_3"}, Working, true},
		{RunEnded{Run: "run_3", Status: runs.Waiting, Gate: &Pause{Step: "approve", Timeout: time.Hour}}, Waiting, true},
		{GateApproved{By: "ana", NextStep: "implement", CheckpointRun: "run_3"}, Working, true},
		{Cancel{By: "ana"}, Cancelled, false},
	}
	job := Job{State: Working, UpdatedAt: t0}
	for _, step := range steps {
		next, _, err := Decide(job, step.event, now)
		if err != nil {
			t.Fatalf("%s: %v", step.event, err)
		}
		if next.State != step.state || next.HoldsPlace != step.holds {
			t.Fatalf("after %s the job is %s holding a place: %v, want %s and %v", step.event, next.State, next.HoldsPlace, step.state, step.holds)
		}
		job = next
	}
}
