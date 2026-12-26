package jobs

import (
	"errors"
	"time"
)

var ErrNoRunDue = errors.New("the job has an active run or waits to retry")

// MayQueueRun refuses with ErrNotWorking or ErrNoRunDue. The caller counts the
// job's active runs under the lock of the job's row.
func (j Job) MayQueueRun(activeRuns int, now time.Time) error {
	if j.State != Working {
		return ErrNotWorking
	}
	if _, waits := j.WaitsToRetry(now); waits || activeRuns > 0 {
		return ErrNoRunDue
	}
	return nil
}

func (j Job) WaitsToRetry(now time.Time) (time.Duration, bool) {
	if j.RetryAt == nil {
		return 0, false
	}
	left := j.RetryAt.Sub(now)
	return left, left > 0
}
