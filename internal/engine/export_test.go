package engine

import "time"

// SetClock replaces the engine's clock, which the outbox worker reads to claim rows and to
// schedule their next attempt. Tests of package engine_test use it.
func (e *Engine) SetClock(now func() time.Time) { e.now = now }

// AdvanceJobs takes each job's workflow steps until the job waits, as advance
// does. Tests of package engine_test use it.
var AdvanceJobs = advance

// CompleteRun ends a run as complete does. Tests of package engine_test use it.
var CompleteRun = complete
