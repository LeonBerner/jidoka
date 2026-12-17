package controlplane

import (
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// These build the events that put a working job in the state a test needs,
// for Store.Apply and Store.CompleteRun, without a run that reaches it.

func noChange(summary string) jobs.RunEnded {
	return jobs.RunEnded{
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary},
	}
}

// A non-empty watch has the control plane ship the pull request, and a non-nil
// gate is the merge gate's verdict.
func prOpened(number int, watch string, gate *jobs.MergeGate) jobs.RunEnded {
	ended := jobs.RunEnded{
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened a pull request."},
		PR:     &jobs.PR{Number: number},
	}
	if watch != "" || gate != nil {
		ended.Handover = &jobs.Handover{Watch: watch, MergeGate: gate}
	}
	return ended
}

func pausedAt(step, message string) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: step, Message: message}}
}
