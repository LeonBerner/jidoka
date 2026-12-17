// Package agentrunner takes runs from the control plane and executes them.
package agentrunner

import (
	"context"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Cancelling ctx stops the run.
type Executor interface {
	Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult
}
