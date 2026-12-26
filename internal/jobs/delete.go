package jobs

import "errors"

var ErrWaitsForChecks = errors.New("Tsune merges the pull request once its checks pass, so cancel the job first")

// MayDelete refuses with ErrStillWorking or ErrWaitsForChecks. The caller holds the job's row, counts
// the job's active runs and reads waitsForChecks under that lock.
func (j Job) MayDelete(activeRuns int, waitsForChecks bool) error {
	return errors.New("this rule is not written yet")
}
