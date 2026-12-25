package record

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

type PRUpdate struct {
	Number        int
	State         jobs.PRState
	At            time.Time
	OpenedAt      time.Time
	Reviews       *jobs.Reviews
	PeopleCommits *int
	Triggers      []Trigger
}

type Shipped struct {
	Shipping string
	Merged   bool
	Failed   bool
	At       time.Time
	Message  string
	Reviews  *jobs.Reviews
	Triggers []Trigger
	// Awaits, with the job's own Shipping, says the checks passed and the
	// merge waits for that job to merge.
	Awaits string
}

type StewardRequeueRequest struct {
	Retry  jobs.RetryPolicy
	Prompt string
	Check  *jobs.FixingCheck
}

type Again struct {
	FromStep      string
	AllowHeldPush bool
	Budget        *runnerv1.Budget
	// CheckpointRun, when set, is the run whose checkpoint FromStep was judged by.
	CheckpointRun string
}
