package jobs

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/runs"
)

func pausedBy(run, step string) RunEnded {
	return RunEnded{Run: run, Status: runs.Waiting, Ending: Ending{Gate: &Pause{Step: step, Timeout: time.Hour}}}
}

var decisions = map[string]func(readRun string) Event{
	"approval": func(readRun string) Event {
		return GateApproved{By: "ana", NextStep: "deploy", CheckpointRun: "run_2", ReadRun: readRun}
	},
	"denial": func(readRun string) Event { return GateDenied{By: "ana", ReadRun: readRun} },
}

func atItsSecondGate(t *testing.T, second string) Job {
	t.Helper()
	job, _ := decide(t, Job{State: Working, UpdatedAt: t0}, pausedBy("run_1", "approve-spec"), t0)
	if second == "approve-spec" {
		job, _ = decide(t, job, GateSentBack{By: "ana", Message: "Shorter.", ToStep: "spec", CheckpointRun: "run_1"}, t0)
	} else {
		job, _ = decide(t, job, GateApproved{By: "ana", NextStep: "implement", CheckpointRun: "run_1"}, t0)
	}
	job, _ = decide(t, job, pausedBy("run_2", second), t0)
	return job
}

func TestADecisionCountsOnlyForTheGateOfTheRunThatThePersonRead(t *testing.T) {
	for name, decision := range decisions {
		for gate, second := range map[string]string{"the next gate": "approve-prod", "the same gate again": "approve-spec"} {
			job := atItsSecondGate(t, second)
			for _, read := range []string{"run_1", "run_of_another_job", "not an ID", " ", "run_2 ", "RUN_2"} {
				next, effects, err := Decide(job, decision(read), now)
				var illegal *IllegalError
				if !errors.As(err, &illegal) || !errors.Is(err, ErrStale) {
					t.Errorf("%s at %s by someone who read %q: err = %v, want %v", name, gate, read, err, ErrStale)
				}
				if !reflect.DeepEqual(next, job) || effects != nil {
					t.Errorf("%s at %s by someone who read %q left the job %s with effects %v, want no change", name, gate, read, next.State, effects)
				}
			}
			if next, _, err := Decide(job, decision("run_2"), now); err != nil || next.State == Waiting {
				t.Errorf("%s at %s by someone who read it = %s, %v, want it to count", name, gate, next.State, err)
			}
		}
	}
}

func TestADecisionThatNamesNoRunIsAboutTheGateWhereTheJobWaits(t *testing.T) {
	for name, decision := range decisions {
		if next, _, err := Decide(atItsSecondGate(t, "approve-prod"), decision(""), now); err != nil || next.State == Waiting {
			t.Errorf("%s = %s, %v, want it to count", name, next.State, err)
		}
	}
}

func TestADecisionThatNamesARunIsRefusedAtAGateWithNoKnownRun(t *testing.T) {
	job := Job{State: Waiting, Gate: &Gate{Step: "approve", WaitingSince: at(t0)}, UpdatedAt: t0}
	for name, decision := range decisions {
		if _, _, err := Decide(job, decision("run_2"), now); !errors.Is(err, ErrStale) {
			t.Errorf("%s = %v, want %v", name, err, ErrStale)
		}
	}
}

func TestADecisionOnAJobThatDoesNotWaitSaysSoWhateverRunItNames(t *testing.T) {
	for name, decision := range decisions {
		for _, state := range []State{Working, PRReady, Done, Failed, Cancelled} {
			for _, read := range []string{"", "run_1", "run_2"} {
				if _, _, err := Decide(Job{State: state, UpdatedAt: t0}, decision(read), now); !errors.Is(err, ErrNotWaiting) {
					t.Errorf("%s of a %s job by someone who read %q = %v, want %v", name, state, read, err, ErrNotWaiting)
				}
			}
		}
	}
}

func TestAGateNamesItsRunOnlyWhileTheJobWaits(t *testing.T) {
	job := atItsSecondGate(t, "approve-prod")
	if job.Gate.Run != "run_2" {
		t.Fatalf("the second gate names the run %q, want run_2", job.Gate.Run)
	}
	for name, event := range map[string]Event{
		"an approval": decisions["approval"](""), "a denial": decisions["denial"](""), "a timeout": GateTimedOut{}, "a cancel": Cancel{By: "ana"},
		"a send back": GateSentBack{By: "ana", Message: "Shorter.", ToStep: "implement", CheckpointRun: "run_2"},
	} {
		next, _ := decide(t, job, event, now)
		if next.Gate != nil && next.Gate.Run != "" {
			t.Errorf("after %s the gate still names the run %q", name, next.Gate.Run)
		}
	}
	replied, _ := decide(t, job, Reply{By: "ana", Comments: []Comment{{Body: "Hurry."}}}, now)
	if replied.Gate.Run != "run_2" {
		t.Errorf("after a reply the gate names the run %q, want run_2 still", replied.Gate.Run)
	}
}
