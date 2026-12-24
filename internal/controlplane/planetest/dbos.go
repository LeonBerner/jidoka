package planetest

import (
	"sync"
	"time"
	// The variables below belong to DBOS.
	_ "unsafe"
)

// DBOS looks for new workflows, and on SQLite for signals to them, once a
// second. Its own tests shorten both, but it has no option for the second.

//go:linkname queuePoll github.com/dbos-inc/dbos-transact-golang/dbos/internal/models.DefaultBasePollingInterval
var queuePoll time.Duration

//go:linkname signalPoll github.com/dbos-inc/dbos-transact-golang/dbos/internal/sysdb.NotificationPollInterval
var signalPoll time.Duration

var hurryWorkflows = sync.OnceFunc(func() {
	queuePoll, signalPoll = 10*time.Millisecond, 10*time.Millisecond
})
