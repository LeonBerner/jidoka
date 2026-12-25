package record

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// Facts leaves out the job's text.
type Facts struct {
	ID             string
	Origin         string
	Repo           string
	Pipeline       string
	State          jobs.State
	Automation     bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
	PROpenedAt     *time.Time
	FirstReviewAt  *time.Time
	MergedAt       *time.Time
	MergedBy       jobs.MergedBy
	PRState        jobs.PRState
	HumanReviews   int
	HumanCommits   *int
	StewardRetries int
	MergeGate      jobs.MergeGate
	Agreement      jobs.Agreement
}

type HumanTouch struct {
	JobID string
	Kind  jobs.Touch
	At    time.Time
}

// A job's FirstTurn lasts from its creation until it first leaves working and
// waiting.
type FirstTurn struct {
	Runs      []string
	MergeGate jobs.MergeGate
}

type EndedRun struct {
	ID                  string
	JobID               string
	Status              runs.State
	EndedAt             time.Time
	QueuedAt, StartedAt *time.Time
	Tokens              int64
	Cost                *float64
	CostUnknown         bool
	ContextTokens       int64
	AgentStages         []AgentStage
}

type AgentStage struct {
	Name           string
	State          runs.State
	Tokens         *int64
	Cost           *float64
	CostUnknown    bool
	DurationMillis int64
	Agents         []runnerv1.Agent
}

type StartedRun struct {
	ID string
	// Ran leaves out the time the run spent queued.
	Ran     time.Duration
	Tokens  int64
	Cost    *float64
	Holdout *runnerv1.Holdout
}

type Totals struct {
	Tokens int64
	Cost   *float64
}

type JobChange struct {
	// The job's oldest measured run found FirstBaseSHA. It is the merge base of
	// the job's branch and the base branch, or the job's own base commit.
	FirstBaseSHA string
	Latest       runnerv1.Change
}
