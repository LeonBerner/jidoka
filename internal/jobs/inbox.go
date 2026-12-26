package jobs

import "time"

// FailedInInbox is how long a failed job stays in the inbox.
const FailedInInbox = 7 * 24 * time.Hour

// InInbox says whether the inbox shows the job at now.
func (j Job) InInbox(waitsForChecks bool, now time.Time) bool {
	return false
}

// CompareInInbox orders two jobs of the inbox. The jobs that need a person come first, the one that
// waits longest first. After them come the failed jobs, the newest failure first.
func CompareInInbox(one, other Job) int {
	return 0
}
