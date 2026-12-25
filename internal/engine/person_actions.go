package engine

import (
	"context"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
)

const maxMessageBytes = 4 << 10

// PersonActions does what a person asks of a job that waits or that ended.
type PersonActions struct {
	Access WritableJobs
	Jobs   interface {
		LatestCheckpoint(ctx context.Context, jobID string) (string, *runnerv1.Checkpoint, error)
	}
	Factory func() *factory.Factory
	Signals JobSignals
}
