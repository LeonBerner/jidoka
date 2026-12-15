// Package e2brunner runs the steps of one run per E2B sandbox.
package e2brunner

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Directory holds a run inside its sandbox: request.json, result.json, the
// event log under runtime/, the workspace under work/ and the steps' home.
const Directory = "/home/user/jidoka"

// Inside runs the request in directory, which jidoka inside e2b runs in the
// sandbox. It copies each line of the run's event log to out as the line is
// written, which is how the events leave the sandbox, and writes result.json
// once the run ends.
func Inside(ctx context.Context, directory string, out io.Writer) error {
	request, err := runner.ReadRequest(filepath.Join(directory, "request.json"))
	if err != nil {
		return err
	}
	if !runnerv1.ValidRunID(request.RunID) {
		return fmt.Errorf("invalid run ID %q", request.RunID)
	}
	runtime := filepath.Join(directory, "runtime")
	events := filepath.Join(runtime, "runs", request.RunID, "events.jsonl")
	stop := runner.TailLines(func() (*os.File, error) { return os.Open(events) }, out)
	result := runner.RunInside(ctx, request, filepath.Join(directory, "work"), filepath.Join(directory, "home"), runtime)
	stop()
	return runner.WriteResult(filepath.Join(directory, "result.json"), result)
}
