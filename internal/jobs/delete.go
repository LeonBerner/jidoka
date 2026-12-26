package jobs

import "errors"

var ErrWaitsForChecks = errors.New("once its checks pass, Tsune merges the pull request, so cancel the job first")

// MayDelete refuses with ErrStillWorking or ErrWaitsForChecks. The caller holds the job's row, counts
// the job's active runs and reads waitsForChecks under that lock.
func (j Job) MayDelete(activeRuns int, waitsForChecks bool) error {
	if j.State == Working || j.State == Waiting || activeRuns > 0 {
		return ErrStillWorking
	}
	if j.State == PRReady && waitsForChecks {
		return ErrWaitsForChecks
	}
	return nil
}
