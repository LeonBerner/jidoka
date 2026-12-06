package controlplane

import (
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// These build the events that put a working job in the state a test needs,
// for Store.Apply and Store.CompleteRun, without a run that reaches it.

// noChange ends a job done: its run reported there was nothing to change.
func noChange(summary string) jobs.RunEnded {
	return jobs.RunEnded{
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary},
	}
}

// prOpened ends a job pr_ready with pull request number open. A non-empty watch
// has the control plane ship it, and a non-nil gate is the merge gate's verdict.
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

// pausedAt ends a job waiting at the gate step.
func pausedAt(step, message string) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: step, Message: message}}
}
