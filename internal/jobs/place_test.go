package jobs

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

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
		{Reply{By: "ana", Comments: []Comment{{Body: "Also fix the docs."}}}, Working, false},
		{RunStarted{Run: "run_3"}, Working, true},
		{RunEnded{Run: "run_3", Status: runs.Waiting, Ending: Ending{Gate: &Pause{Step: "approve", Timeout: time.Hour}}}, Waiting, true},
		{GateApproved{By: "ana", NextStep: "implement", CheckpointRun: "run_3"}, Working, true},
		{RunStarted{Run: "run_4"}, Working, true},
		{RunEnded{Run: "run_4", Status: runs.Waiting, Ending: Ending{Gate: &Pause{Step: "approve", Timeout: time.Hour}}}, Waiting, true},
		{GateSentBack{By: "ana", Message: "Use the helper.", ToStep: "implement", CheckpointRun: "run_4"}, Working, true},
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
