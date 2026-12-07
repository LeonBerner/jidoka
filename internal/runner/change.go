package runner

import (
	"bufio"
	"bytes"
	"context"
	"strconv"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// maxNumstatBytes bounds what git diff --numstat may print for one run. A change
// too large for it is not measured.
const maxNumstatBytes = 8 << 20

// captureChange measures what the job's branch holds beyond the commit it
// started from, when the run ends: baseSHA when the job has one, and else the
// merge base of HEAD and the base branch. It counts committed work only, and
// returns nil when the workspace has no git repository or git cannot say.
func captureChange(workspace Workspace, baseBranch, baseSHA string) *runnerv1.Change {
	ctx, cancel := context.WithTimeout(context.Background(), checkpointCommandTimeout)
	defer cancel()
	git := openWorkspaceGit(ctx, workspace.Directory, checkpointGitEnv(workspace.Environment), workspace.Sandbox)
	if !isGitWorkTree(ctx, git) {
		return nil
	}
	base := baseSHA
	if base == "" {
		found, err := resolveCheckpointBase(ctx, git, "", baseBranch)
		if err != nil || found == "" {
			return nil
		}
		base = found
	}
	fork, err := resolveCheckpointBaseSHA(ctx, git, base)
	if err != nil || runnerv1.ValidateBaseSHA(fork) != nil {
		return nil
	}
	numstat, err := git.outputLimited(ctx, maxNumstatBytes, "diff", "--numstat", "--no-renames", "--no-ext-diff", "--no-textconv", fork, "HEAD", "--")
	if err != nil {
		return nil
	}
	change := countNumstat(numstat)
	change.BaseSHA = fork
	return &change
}

// countNumstat adds up git diff --numstat: one line per file, with the lines
// added and deleted, or "-" for both on a binary file.
func countNumstat(numstat []byte) runnerv1.Change {
	var change runnerv1.Change
	lines := bufio.NewScanner(bytes.NewReader(numstat))
	lines.Buffer(make([]byte, 64<<10), maxNumstatBytes)
	for lines.Scan() {
		fields := strings.SplitN(lines.Text(), "\t", 3)
		if len(fields) != 3 {
			continue
		}
		change.Files++
		added, _ := strconv.Atoi(fields[0])
		deleted, _ := strconv.Atoi(fields[1])
		change.Additions += added
		change.Deletions += deleted
	}
	return change
}
