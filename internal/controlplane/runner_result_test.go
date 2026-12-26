package controlplane_test

import (
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/runs"
)

func TestARunnerCanTellThatItsRunAlreadyEnded(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	result := runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	runner.Complete(t, run.RunID, result)
	if ack := runner.Report(t, run.RunID, result); ack.Error != "run is not active" || ack.Retry {
		t.Errorf("the answer to the second result = %+v, want \"run is not active\" and no retry", ack)
	}
}
