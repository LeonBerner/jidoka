package runner

import (
	"bufio"
	"bytes"
	"context"
	"strconv"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const maxNumstatBytes = 8 << 20

func captureChange(workspace Workspace, baseBranch, baseSHA string) *runnerv1.Change {
	ctx, cancel := context.WithTimeout(context.Background(), checkpointCommandTimeout)
	defer cancel()
	git := openWorkspaceGit(ctx, workspace)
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
