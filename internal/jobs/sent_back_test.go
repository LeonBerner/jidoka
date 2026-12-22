package jobs

import (
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestAJobSentBackWorksOnItsOwnChangeWithAFreshTurn(t *testing.T) {
	waiting := Job{
		State: Waiting, Gate: &Gate{Step: "approve", Message: "Ship it?", WaitingSince: at(t0)}, RemainingTimeoutMillis: millis(1),
		Spent: runnerv1.Spend{Tokens: 900}, FixingCheck: &FixingCheck{Check: "test"}, Replied: true, UpdatedAt: t0,
	}
	event := GateSentBack{By: "ana", Message: "Use the helper.", ToStep: "implement", CheckpointRun: "run_1"}
	job, _ := decide(t, waiting, event, now)
	if job.State != Working || job.ResumeFromStep != "implement" || job.ResumeCheckpointRun != "run_1" {
		t.Fatalf("job = %+v, want it to resume at implement from the gate's checkpoint", job)
	}
	if job.Spent != (runnerv1.Spend{}) || job.RemainingTimeoutMillis != nil || job.FixingCheck != nil {
		t.Fatalf("job = %+v, want a fresh budget, a whole run timeout and no check to fix", job)
	}
	if job.Gate.Decision != SentBack || job.Gate.DecidedBy != "ana" || job.Gate.Reason != "Use the helper." || job.Gate.WaitingSince != nil {
		t.Fatalf("gate = %+v, want it sent back by ana", job.Gate)
	}
	if _, approved := job.ApprovedHead(); approved {
		t.Fatal("a job that was sent back counts as approved")
	}

	job, _ = decide(t, job, RunStarted{Run: "run_2"}, now)
	job, effects := decide(t, job, RunEnded{Run: "run_2", Status: runs.Waiting, Gate: &Pause{Step: "approve", Message: "Ship it?"}}, now)
	if job.State != Waiting || job.Replied || job.Gate.Step != "approve" || job.Gate.Decision != "" {
		t.Fatalf("job = %+v, effects = %v, want it to wait at the gate again", job, effects)
	}
}

func TestTheLogEntryOfAJobSentBackNamesEachLine(t *testing.T) {
	event := GateSentBack{Message: "Two things.", ToStep: "implement", Comments: []LineComment{
		{Commit: "1a2b3c4d5e6f7a8b9c0d", Path: "main.go", Line: 12, Code: "\treturn err", Body: "Wrap the error."},
		{Path: "util.go", Line: 3, Old: true, Code: "func old() {}", Body: "Keep this."},
	}}
	want := `Sent back gate "approve" to step "implement": Two things.

main.go, line 12, in commit 1a2b3c4d5e6f:
> 	return err
Wrap the error.

util.go, line 3 before the change, not committed:
> func old() {}
Keep this.`
	if got := event.Text("approve"); got != want {
		t.Fatalf("Text = %s\nwant %s", got, want)
	}
}
