package runner

import runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"

func captureCheckpoint(workspace Workspace, _, baseBranch, failedStep string) (*runnerv1.Checkpoint, error) {
	base, err := noteBase(workspace, baseBranch, "")
	if err != nil {
		return nil, err
	}
	return saveCheckpoint(workspace, base, failedStep)
}
