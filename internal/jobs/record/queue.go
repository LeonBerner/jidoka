package record

import (
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type Queue struct {
	Waiting int
	Oldest  *time.Time
	// The control plane fills in Blocked, not the store.
	Blocked []HarnessWait
}

type HarnessWait struct {
	Harnesses []string
	Labels    []string
	Isolation runnerv1.Isolation
	Waiting   int
}

type QueuedRun struct {
	Run Run
	Job Job
}

type RunningRun struct {
	Runner        string
	RunID         string
	JobID         string
	Kind          string
	Reviewer      string
	StartedAt     time.Time
	Step          string
	StepStartedAt *time.Time
	Action        string
}

type RunnerJob struct {
	Runner        string     `json:"runner"`
	RunID         string     `json:"run_id"`
	JobID         string     `json:"job_id"`
	Repo          string     `json:"repo"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	Reviewer      string     `json:"reviewer,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	Step          string     `json:"step,omitempty"`
	StepStartedAt *time.Time `json:"step_started_at,omitempty"`
	Action        string     `json:"action,omitempty"`
	// The control plane fills in Agents from the factory.
	Pipeline string `json:"pipeline"`
	contract.AgentOptions
	Agents []runnerv1.Agent `json:"agents,omitempty"`
}

// ProjectCaps is how many of each project's jobs may hold a place at once, by
// the project's name in lower case. A project it leaves out has no cap.
type ProjectCaps map[string]int

func (c ProjectCaps) Set(repo string, limit int) { c[strings.ToLower(repo)] = limit }

func (c ProjectCaps) Of(repo string) (int, bool) {
	limit, ok := c[strings.ToLower(repo)]
	return limit, ok
}

type PlaceWait struct {
	Repo string
	Cap  int
	Held int
}
