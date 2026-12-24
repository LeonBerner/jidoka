package engine

import "time"

func (e *Engine) SetClock(now func() time.Time) { e.Clock = now }

var AdvanceJobs = advance

var CompleteRun = complete
