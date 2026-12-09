// Package e2brunner runs the steps of one run per E2B sandbox.
package e2brunner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Directory holds a run inside its sandbox: request.json, result.json, the
// event log under runtime/, the workspace under work/ and the steps' home.
const Directory = "/home/user/jidoka"

// pollInterval is how often Inside looks for new lines in the event log.
const pollInterval = 100 * time.Millisecond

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
	stop := copyLines(eventLog(runtime, request.RunID), out)
	result := runner.RunInside(ctx, request, filepath.Join(directory, "work"), filepath.Join(directory, "home"), runtime)
	stop()
	return runner.WriteResult(filepath.Join(directory, "result.json"), result)
}

// eventLog is where the run with runID writes its events below runtime.
func eventLog(runtime, runID string) string {
	return filepath.Join(runtime, "runs", runID, "events.jsonl")
}

// copyLines copies each whole line of the file at path to out as it appears.
// The function it returns stops copying once it has copied what is left.
func copyLines(path string, out io.Writer) func() {
	var offset int64
	copyNew := func() {
		file, err := os.Open(path)
		if err != nil {
			return
		}
		defer file.Close()
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return
		}
		body, err := io.ReadAll(file)
		if err != nil {
			return
		}
		if whole := bytes.LastIndexByte(body, '\n') + 1; whole > 0 {
			_, _ = out.Write(body[:whole])
			offset += int64(whole)
		}
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				copyNew()
				return
			case <-ticker.C:
				copyNew()
			}
		}
	}()
	return func() {
		close(stop)
		<-stopped
	}
}
