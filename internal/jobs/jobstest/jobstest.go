// Package jobstest builds the run ends that tests of the jobs store, and of
// what reads it, feed a job.
package jobstest

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// Retrying is how a job in these tests retries: often after a lost runner, so
// a run that ends a job working keeps it working, and never after a failed run.
var Retrying = jobs.RetryPolicies{jobs.RunnerLost: {Retries: 5}}

// EndedAs is the end of a run that takes its job to state. A job cannot end a
// run cancelled: use jobs.Cancel.
func EndedAs(state jobs.State) jobs.RunEnded {
	return EndedAsPR(state, 0)
}

// EndedAsPR is EndedAs for a job whose run opened pull request number.
func EndedAsPR(state jobs.State, number int) jobs.RunEnded {
	report := func(outcome string) *runnerv1.Report { return &runnerv1.Report{Outcome: outcome, Summary: "ended"} }
	switch state {
	case jobs.Working:
		return jobs.RunEnded{Status: runs.Interrupted, PR: prFor(number), Retry: Retrying}
	case jobs.Waiting:
		return jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: "approve"}, PR: prFor(number)}
	case jobs.PRReady:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomePRReady), PR: &jobs.PR{Number: number}}
	case jobs.Done:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomeNoChange), PR: prFor(number)}
	case jobs.Failed:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomeFailed), PR: prFor(number)}
	}
	panic("a run cannot end a job " + string(state))
}

func prFor(number int) *jobs.PR {
	if number == 0 {
		return nil
	}
	return &jobs.PR{Number: number}
}

// RunEnd is a run's end described by what it leaves its job: the state, and
// the pull request it opened, merged and had judged.
type RunEnd struct {
	State                jobs.State
	PRNumber             int
	PROpenedAt, MergedAt *time.Time
	Reviews              *jobs.Reviews
	MergeGate            *jobs.MergeGate
	Shipping             string
	// Message is what a failed run says.
	Message string
}

// Ended is the run's end as the jobs store records it.
func (e RunEnd) Ended() jobs.RunEnded {
	ended := EndedAsPR(e.State, e.PRNumber)
	if pr := ended.PR; pr != nil {
		if e.PROpenedAt != nil {
			pr.OpenedAt = *e.PROpenedAt
		}
		if e.MergedAt != nil {
			pr.Merged, pr.ChangedAt = true, *e.MergedAt
			ended.Reviews = e.Reviews
		} else if e.State == jobs.Done {
			pr.Closed = true
		}
	}
	if e.Message != "" {
		ended.Report.Summary = e.Message
	}
	if e.MergeGate != nil || e.Shipping != "" {
		ended.Handover = &jobs.Handover{Watch: e.Shipping, MergeGate: e.MergeGate}
	}
	return ended
}
