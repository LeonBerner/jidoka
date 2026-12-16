// Package e2brunner runs the steps of one run per E2B sandbox.
package e2brunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Directory holds a run inside its sandbox: request.json, result.json, the
// event log under runtime/, the workspace under work/ and the steps' home under
// home/. In a sandbox created from a warm workspace's snapshot, the last two
// hold what the setup left.
const Directory = "/home/user/jidoka"

// The jidoka inside commands that the runner starts in a sandbox.
const (
	runProcess   = "e2b"
	cloneProcess = "e2b-clone"
	setupProcess = "e2b-setup"
)

// Inside runs the request in directory, which jidoka inside e2b runs in the
// sandbox. It copies each line of the run's event log to out as the line is
// written, which is how the events leave the sandbox, and writes result.json
// once the run ends.
func Inside(ctx context.Context, directory string, out io.Writer) error {
	return inside(directory, func(request runnerv1.RunRequest) runner.RunResult {
		runtime := filepath.Join(directory, "runtime")
		events := filepath.Join(runtime, "runs", request.RunID, "events.jsonl")
		stop := runner.TailLines(func() (*os.File, error) { return os.Open(events) }, out)
		defer stop()
		return runner.RunInside(ctx, request, filepath.Join(directory, "work"), filepath.Join(directory, "home"), runtime)
	})
}

// Clone is jidoka inside e2b-clone, the first half of a warm workspace's
// build. It clones the request's repository with the token in GH_TOKEN, and
// writes warm.json, which says what it cloned.
func Clone(ctx context.Context, directory string, cloner runner.WarmCloner) error {
	return inside(directory, func(request runnerv1.RunRequest) runner.RunResult {
		meta, err := cloner.CloneInside(ctx, request, filepath.Join(directory, "work"))
		if err == nil {
			var body []byte
			if body, err = json.Marshal(meta); err == nil {
				err = os.WriteFile(filepath.Join(directory, warmFile), body, 0o600)
			}
		}
		return builtHalf(err)
	})
}

// SetUp is jidoka inside e2b-setup, the second half of a warm workspace's
// build. It runs the setup with no token and leaves in directory what later
// runs start with.
func SetUp(ctx context.Context, directory string) error {
	return inside(directory, func(request runnerv1.RunRequest) runner.RunResult {
		_, err := os.Stat(filepath.Join(directory, warmFile))
		cloned := err == nil
		return builtHalf(runner.SetUpInside(ctx, request, filepath.Join(directory, "work"), filepath.Join(directory, "home"), filepath.Join(directory, "runtime"), cloned))
	})
}

func builtHalf(err error) runner.RunResult {
	if err != nil {
		return runner.RunResult{State: runner.StateFailed, Error: err.Error()}
	}
	return runner.RunResult{State: runner.StateSucceeded}
}

// inside hands the request in directory to work and writes its result.json.
// It first removes the one the process before it left, so the runner never
// takes that for this one's.
func inside(directory string, work func(runnerv1.RunRequest) runner.RunResult) error {
	result := filepath.Join(directory, "result.json")
	if err := os.Remove(result); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	request, err := runner.ReadRequest(filepath.Join(directory, "request.json"))
	if err != nil {
		return err
	}
	if !runnerv1.ValidRunID(request.RunID) {
		return fmt.Errorf("invalid run ID %q", request.RunID)
	}
	return runner.WriteResult(result, work(request))
}
