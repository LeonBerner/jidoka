package runner

import (
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func usageLimit(control string, code int, reported *runnerv1.UsageLimit, now time.Time) *runnerv1.UsageLimit {
	if code != contract.ExitUsageLimit {
		return nil
	}
	limit := reported
	if limit == nil {
		body, err := readControlBytes(control, contract.RetryAtFile, runnerv1.MaxControlFileBytes)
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
