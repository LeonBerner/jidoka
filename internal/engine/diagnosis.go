package engine

import (
	"encoding/json"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func failedCheck(job jobstore.Job, head string) string {
	if job.FixingCheck == nil || head != "" {
		return ""
	}
	return job.FixingCheck.Check
}

func diagnose(job jobstore.Job, cause runnerv1.CheckCause, prURL string) *jobs.Diagnosis {
	fixing := job.FixingCheck
	if fixing == nil || cause.Cause == runnerv1.CauseRegression {
		return nil
	}
	evidence := strings.TrimRight(cause.Evidence, ". ") + "."
	leave := func(why string) *jobs.Diagnosis {
		return &jobs.Diagnosis{Cause: cause.Cause, Message: fmt.Sprintf("Left open: %s: %s %s", why, evidence, prURL)}
	}
	switch cause.Cause {
	case runnerv1.CauseFlaky:
		var watch ship.Watch
		if err := json.Unmarshal([]byte(fixing.Watch), &watch); err != nil {
			return leave(fmt.Sprintf("PR Steward said check %q is flaky, but the watch on the pull request cannot be read (%v)", fixing.Check, err))
		}
		rerun := ship.RerunFlaky(watch, forge.Check{Name: fixing.Check, Link: fixing.Link}, cause)
		// A Watch is strings, times and numbers, so it always encodes.
		body, _ := json.Marshal(rerun)
		return &jobs.Diagnosis{
			Cause:   cause.Cause,
			Watch:   string(body),
			Message: fmt.Sprintf("PR Steward: check %q looks flaky: %s It runs again at the same head, with nothing pushed, unless Jidoka's limits on reruns refuse it.", fixing.Check, evidence),
		}
	case runnerv1.CauseFailsOnBase:
		return leave(fmt.Sprintf("check %q fails on the base branch too, so no change to this pull request fixes it", fixing.Check))
	default:
		return leave(fmt.Sprintf("PR Steward could not tell why check %q failed", fixing.Check))
	}
}
