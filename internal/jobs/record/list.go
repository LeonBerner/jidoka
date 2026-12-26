package record

import (
	"encoding/json"

	"github.com/LeonBerner/tsune/internal/jobs"
)

const (
	DefaultJobLimit       = 200
	MaxJobLimit           = 200
	DefaultBoardDoneLimit = 20
)

// An empty field matches all.
type JobFilter struct {
	State string
	// States, when non-empty, matches jobs in any of these states, including
	// "running" and "queued" which distinguish working jobs held by a runner.
	States   []string
	Repo     string
	Source   string
	IDPrefix jobs.IDPrefix
	// Sort orders results. "" or "created" puts newest created first.
	// "updated" puts most recently updated first.
	Sort   string
	Limit  int
	Offset int
}

type JobPage struct {
	Jobs      []Job        `json:"jobs"`
	Total     int          `json:"total"`
	Limit     int          `json:"limit"`
	Offset    int          `json:"offset"`
	HasMore   bool         `json:"has_more"`
	DoneTotal *int         `json:"done_total,omitempty"`
	DoneLimit *int         `json:"done_limit,omitempty"`
	Counts    FilterCounts `json:"counts"`
	Sources   []string     `json:"sources"`
}

type FilterCounts struct {
	Queued      int `json:"queued"`
	Running     int `json:"running"`
	Waiting     int `json:"waiting"`
	Done        int `json:"done"`
	Failed      int `json:"failed"`
	NeedsPerson int `json:"needs_person"`
	Cancelled   int `json:"cancelled"`
}

type TrackerJob struct {
	JobID     string
	SourceKey string
	// Until Started, the issue is not in the state the tracker is read for.
	Started bool
}

type ExportedEvent struct {
	JobID   string          `json:"job_id"`
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	Version int             `json:"version"`
	Actor   string          `json:"actor"`
	At      string          `json:"at"`
	Body    json.RawMessage `json:"body"`
}
