package sources

import (
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func noChange(summary string) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Succeeded, Ending: jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}}}
}

func prOpened(number int) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Succeeded, Ending: jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened a pull request."}, PR: &jobs.PR{Number: number}}}
}
