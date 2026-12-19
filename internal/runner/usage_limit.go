package runner

import (
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// usageLimit is the usage limit that stopped a step that exited code, or nil
// when the step asked for no retry. Only a step that exits
// runnerv1.ExitUsageLimit asks: with the limit its agent reported, reported,
// or else with the time it left in runnerv1.RetryAtFile. A limit that is not
// valid, or that has already reset by now, asks for nothing, so the run fails
// as any other does.
func usageLimit(control string, code int, reported *runnerv1.UsageLimit, now time.Time) *runnerv1.UsageLimit {
	if code != runnerv1.ExitUsageLimit {
		return nil
	}
	limit := reported
	if limit == nil {
		body, err := readControlBytes(control, runnerv1.RetryAtFile, runnerv1.MaxControlFileBytes)
		if err != nil || body == nil {
			return nil
		}
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(string(body)))
		if err != nil {
			return nil
		}
		limit = &runnerv1.UsageLimit{ResetsAt: at.UTC(), Source: runnerv1.LimitFromStep}
	}
	if limit.Validate() != nil || !limit.ResetsAt.After(now) {
		return nil
	}
	return limit
}
