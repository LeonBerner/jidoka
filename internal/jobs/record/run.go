package record

import (
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const KindAgent = "agent"

var (
	ErrNotActive = errors.New("run is not active")
	// ErrInvalidEvents means a batch of run events breaks the rules: too many,
	// malformed, out of sequence, or unlike the events already stored under
	// their numbers. Sending the batch again cannot help.
	ErrInvalidEvents = errors.New("invalid run events")
	// ErrNotQueued means the run is no longer queued, because a runner claimed
	// it or it ended, or its queue timeout did not end yet.
	ErrNotQueued = errors.New("run is not queued past its queue timeout")
)

// Stages is filled only by RunsOf.
type Run struct {
	ID              string
	JobID           string
	Kind            string
	Reviewer        string
	Harness         string
	Runner          string
	Status          runs.State
	Tokens          *int64
	Cost            *float64
	Report          *runnerv1.Report
	Route           *runnerv1.Route
	Stages          []runnerv1.StageResult
	Patch           bool
	Checkpoint      bool
	FailedStep      string
	ResumeFromStep  string
	CheckpointRunID string
	CancelRequested bool
	FactorySnapshot string
	Head            string
	Home            Home
	QueuedAt        *time.Time
	QueueTimeoutAt  *time.Time
	StartedAt       *time.Time
	EndedAt         *time.Time
}

type Home struct {
	Repo string
	SHA  string
}

type Claim struct {
	Run     Run
	Job     Job
	Entries []Entry
}

type Completion struct {
	RunID  string
	Status runs.State

	Report     *runnerv1.Report
	Tokens     *int64
	Cost       *float64
	Stages     []runnerv1.StageResult
	Patch      []byte
	FailedStep string
	Checkpoint *runnerv1.Checkpoint
	Change     *runnerv1.Change
	Route      *runnerv1.Route
	Reviews    []runnerv1.Review
	Holdout    *runnerv1.Holdout
}

type Progress struct {
	Step          string
	StepStartedAt *time.Time
	Action        string
}

// A crash between the commit and a call to Observer loses that one call: the
// database stays the source of exact figures. Its methods run on the committing
// goroutine, so they must return quickly.
type Observer interface {
	// RunEnded has no steps for a run whose lease ran out.
	RunEnded(job Job, run Run, stages []runnerv1.StageResult)
	Moved(job Job, next jobs.Job, now time.Time)
}
