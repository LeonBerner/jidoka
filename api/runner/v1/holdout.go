package runnerv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// MaxHoldoutOutput caps how much of the end of the held-out tests' output a
// Holdout keeps.
const MaxHoldoutOutput = 16 << 10

// Holdout is what an eval job's merge gate run found when it ran the tests of
// the job the eval job replays on the eval job's work: the holdout.json that
// jidoka holdout wrote. The held-out files are the test files the replayed
// job's merged pull request changed. With none, nothing ran.
type Holdout struct {
	// PullRequest is the pull request the held-out files came from. It is 0
	// when the replayed job's pull request did not merge.
	PullRequest int `json:"pull_request,omitempty"`
	// Files are the held-out files the run put in place, in order.
	Files []string `json:"files,omitempty"`
	// Command is the command that ran with them.
	Command []string `json:"command,omitempty"`
	// ExitCode is the command's exit code, or -1 when it did not run to an
	// end of its own, such as when it timed out.
	ExitCode int `json:"exit_code"`
	// Passed says the command exited 0.
	Passed bool `json:"passed"`
	// Output is the end of what the command printed, at most
	// MaxHoldoutOutput bytes.
	Output string `json:"output,omitempty"`
}

// Ran says the run had held-out files and ran the command with them.
func (h Holdout) Ran() bool { return len(h.Files) > 0 }

// Validate reports a holdout no run could have written: one that ran with no
// pull request or no command, one with a result but no files, one that passed
// with an exit code other than 0 or failed with 0, a file that is empty or
// spans lines, or one larger than the control file it came from.
func (h Holdout) Validate() error {
	if h.PullRequest < 0 {
		return errors.New("a holdout names a pull request below 0")
	}
	if !h.Ran() {
		if len(h.Command) > 0 || h.ExitCode != 0 || h.Passed || h.Output != "" {
			return errors.New("a holdout with no files ran nothing, so it has no command or result")
		}
		return nil
	}
	if h.PullRequest == 0 || len(h.Command) == 0 {
		return errors.New("a holdout with files names the pull request they came from and the command that ran them")
	}
	if h.Passed != (h.ExitCode == 0) {
		return fmt.Errorf("a holdout passes exactly when its command exits 0, and this one exited %d with passed %t", h.ExitCode, h.Passed)
	}
	for _, file := range h.Files {
		if file == "" || strings.ContainsAny(file, "\n\r\x00") {
			return fmt.Errorf("a holdout names the file %q, which is empty or spans lines", file)
		}
	}
	if len(h.Output) > MaxHoldoutOutput {
		return fmt.Errorf("a holdout's output is larger than %d bytes", MaxHoldoutOutput)
	}
	body, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if len(body) > MaxControlFileBytes {
		return fmt.Errorf("the holdout is larger than %d bytes", MaxControlFileBytes)
	}
	return nil
}
