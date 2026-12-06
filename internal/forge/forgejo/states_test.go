package forgejo

import (
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// prOpened ends a working job pr_ready with pull request number open, for
// Store.Apply, without a run that reaches it.
func prOpened(number int) jobs.RunEnded {
	return jobs.RunEnded{
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened a pull request."},
		PR:     &jobs.PR{Number: number},
	}
}
