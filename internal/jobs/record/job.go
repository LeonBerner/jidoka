// Package record has the types of a job and its runs, as a store keeps and reads them. It knows no
// store.
package record

import (
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// A tracker's jobs take the tracker's name as their origin, such as linear, so
// a new tracker needs no new constant here.
const (
	OriginWeb      = "web"
	OriginAPI      = "api"
	OriginMCP      = "mcp"
	OriginSchedule = "schedule"
	OriginTrigger  = "trigger"
	// OriginEval is also the job's source.
	OriginEval = "eval"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrInvalidResumeStep = errors.New("invalid resume step")
	ErrInvalidBudget     = errors.New("invalid budget")
)

type Job struct {
	ID string `json:"id"`
	// The API calls Origin the source, and Source the intake.
	Source      string `json:"intake"`
	Origin      string `json:"source"`
	SourceURL   string `json:"source_url,omitempty"`
	Repo        string `json:"repo"`
	BaseBranch  string `json:"base_branch,omitempty"`
	IssueNumber int    `json:"issue_number,omitempty"`
	Title       string `json:"title"`
	Agent       string `json:"agent"`
	contract.AgentOptions
	RunsOn []string          `json:"runs_on,omitempty"`
	Vars   map[string]string `json:"vars,omitempty"`
	// The store never keeps PRURL. The API sets it.
	PRURL           string    `json:"pr_url,omitempty"`
	CreatedBy       string    `json:"created_by"`
	HumanCommits    *int      `json:"human_commits,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	ParentJobID     string    `json:"parent_job_id,omitempty"`
	MergeSHA        string    `json:"merge_sha,omitempty"`
	FactorySnapshot string    `json:"factory_snapshot,omitempty"`
	BaseSHA         string    `json:"base_sha,omitempty"`
	ReplayOf        string    `json:"replay_of,omitempty"`
	Trial           int       `json:"trial,omitempty"`
	ForkOf          string    `json:"fork_of,omitempty"`
	Later           Later     `json:"later,omitzero"`
	// Only jobs.Decide changes the embedded jobs.Job.
	jobs.Job
}

func (t Job) Branch() string { return "jidoka/" + t.ID }

// StartedFrom is how a job was started, as it reads after who started it.
func (j Job) StartedFrom() string {
	switch j.Origin {
	case OriginWeb:
		return "from the web app"
	case OriginMCP:
		return "through MCP"
	case OriginSchedule:
		return "with an automation"
	case OriginTrigger:
		return "through job " + j.ParentJobID
	}
	if FromTracker(j.Origin) {
		return "from an issue"
	}
	return "through the API"
}

func (t Job) HasOpenPR() bool {
	switch t.State {
	case jobs.PRReady, jobs.Failed, jobs.Cancelled:
		return t.PRNumber > 0 && (t.PRState == "" || t.PRState == jobs.PROpen)
	}
	return false
}

// SamePRState says that the pull request state of both jobs dates from the same
// time.
func (j Job) SamePRState(other Job) bool {
	if j.PRStateAt == nil || other.PRStateAt == nil {
		return j.PRStateAt == nil && other.PRStateAt == nil
	}
	return j.PRStateAt.Equal(*other.PRStateAt)
}

// FromTracker takes each origin that is not a known constant for a tracker, so a new constant needs a case here.
func FromTracker(origin string) bool {
	switch origin {
	case OriginWeb, OriginAPI, OriginMCP, OriginSchedule, OriginTrigger, OriginEval, "":
		return false
	}
	return true
}

// SourceKey makes a NewJob idempotent.
type NewJob struct {
	Source string
	Origin string
	// SourceURL links to the original issue or message. Anything but an http
	// or https URL is dropped.
	SourceURL   string
	Repo        string
	BaseBranch  string
	IssueNumber int
	Title       string
	Body        string
	Agent       string
	contract.AgentOptions
	RunsOn      []string
	Vars        map[string]string
	ParentJobID string
	MergeSHA    string
	CreatedBy   string
	// ActsFor is who the job acts for. CreatedBy only names them.
	ActsFor   jobs.ActsFor
	SourceKey string
	// Only an eval job has a Snapshot. Only an eval job and a forked job have a
	// BaseSHA.
	Snapshot Snapshot
	BaseSHA  string
	ForkOf   string
	// Trial counts from 1.
	ReplayOf string
	Trial    int
	Later    Later
	Budget   *jobs.Budget
}

// The jobs store also asks a Snapshot for Keep(context.Context, *sql.Tx) error, and refuses one without it.
type Snapshot interface {
	Hash() string
}

// A Trigger is written to the outbox in the transaction of the parent's state change, so a
// crash never loses it. Its SourceKey makes a second delivery a no-op.
type Trigger struct {
	SourceKey   string            `json:"source_key"`
	ParentJobID string            `json:"parent_job_id"`
	Pipeline    string            `json:"pipeline"`
	Repo        string            `json:"repo"`
	Title       string            `json:"title,omitempty"`
	Prompt      string            `json:"prompt"`
	Vars        map[string]string `json:"vars,omitempty"`
	MergeSHA    string            `json:"merge_sha,omitempty"`
	SourceURL   string            `json:"source_url,omitempty"`
	CreatedBy   string            `json:"created_by,omitempty"`
	ActsFor     jobs.ActsFor      `json:"acts_for,omitempty"`
	// The repository has to be Home or one of its projects again when the
	// trigger is sent, which may be days after the plan.
	Home  string `json:"home,omitempty"`
	Later Later  `json:"later,omitzero"`
}

// Each Trigger in Later has no source key, parent or merge commit yet, since
// the job that starts it gives them.
type Later struct {
	OnPR    []Trigger `json:"on_pr,omitempty"`
	OnMerge []Trigger `json:"on_merge,omitempty"`
}

func (l Later) IsZero() bool { return len(l.OnPR) == 0 && len(l.OnMerge) == 0 }
