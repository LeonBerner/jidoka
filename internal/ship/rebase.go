package ship

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const originRefs = "refs/remotes/origin/"

// branchMoved reads git's answer to a push. Git marks a branch that has
// commits that the push does not have with [rejected]. A forge rule or a hook
// shows as [remote rejected], and a rebase does not help there.
func branchMoved(stderr string) bool {
	moved := false
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "!") {
			continue
		}
		if !strings.HasPrefix(line, "! [rejected]") ||
			!strings.HasSuffix(line, "(fetch first)") && !strings.HasSuffix(line, "(non-fast-forward)") {
			return false
		}
		moved = true
	}
	return moved
}

// rebaseOntoMoved fetches the job's branch and puts the job's new commits on
// top of it. After an error, HEAD is the commit that it was, and no file that
// the step left in the workspace is lost.
func rebaseOntoMoved(ctx context.Context, options PushOptions, log io.Writer) error {
	git := options.Git
	ref, err := gitOutput(ctx, git, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return errors.New("HEAD is on no branch")
	}
	branch := strings.TrimPrefix(ref, "refs/heads/")
	old, err := gitOutput(ctx, git, "rev-parse", "--verify", "--quiet", originRefs+branch+"^{commit}")
	if err != nil {
		return fmt.Errorf("the job did not start from origin/%s", branch)
	}
	if _, err := gitOutput(ctx, git, "merge-base", "--is-ancestor", old, "HEAD"); err != nil {
		return fmt.Errorf("the job's work is not on top of origin/%s at %s", branch, shortSHA(old))
	}
	count, err := checkRebase(ctx, options, old+"..HEAD")
	if err != nil {
		return err
	}

	fmt.Fprintln(log, "▸ Fetch the branch, which moved during the run")
	if err := fetchMoved(ctx, options, branch, log); err != nil {
		return fmt.Errorf("fetch origin/%s: %w", branch, err)
	}
	moved, err := gitOutput(ctx, git, "rev-parse", "--verify", originRefs+branch+"^{commit}")
	if err != nil {
		return err
	}

	fmt.Fprintf(log, "▸ Rebase the job's work from %s onto %s\n", shortSHA(old), shortSHA(moved))
	name, err := gitOutput(ctx, git, "log", "-1", "--format=%cn", "HEAD")
	if err != nil {
		return err
	}
	// A step can write .git/config, so each setting that changes what a rebase
	// does has its value here.
	stderr, err := git(ctx, log,
		"-c", "user.name="+name, "-c", "user.email="+options.Committer,
		"-c", "rebase.backend=merge", "-c", "rebase.autoSquash=false", "-c", "rebase.autoStash=false",
		"-c", "rebase.updateRefs=false", "-c", "rebase.rebaseMerges=false", "-c", "rerere.enabled=false",
		"rebase", "--no-verify", "--onto", moved, old)
	if stderr != "" {
		fmt.Fprint(log, stderr)
	}
	if err != nil {
		failed := errors.New(firstLine(stderr, err))
		if err := abortRebase(ctx, git, ref); err != nil {
			fmt.Fprintf(log, "jidoka: the rebase was not aborted cleanly: %v\n", err)
		}
		return failed
	}
	fmt.Fprintf(log, "Rebased %s onto %s.\n", plural(count, "commit"), shortSHA(moved))
	return nil
}

// checkRebase counts the commits. A rebase makes each one again, so all of them
// must be commits that Push can change.
func checkRebase(ctx context.Context, options PushOptions, commits string) (int, error) {
	listed, err := gitOutput(ctx, options.Git, "rev-list", commits)
	if err != nil {
		return 0, err
	}
	shas := strings.Fields(listed)
	for _, sha := range shas {
		object, err := gitOutput(ctx, options.Git, "cat-file", "commit", sha)
		if err != nil {
			return 0, err
		}
		headers, _, _ := strings.Cut(object, "\n\n")
		switch facts := readCommit(headers, options.Committer); {
		case facts.parents > 1:
			return 0, fmt.Errorf("commit %s is a merge", shortSHA(sha))
		case facts.signed:
			return 0, fmt.Errorf("commit %s is signed", shortSHA(sha))
		case !facts.ours:
			return 0, fmt.Errorf("someone else made commit %s", shortSHA(sha))
		}
	}
	return len(shas), nil
}

// fetchMoved also fetches the base branch. The forge's "Update branch" merges
// the base branch into the job's branch. With the old base, the guard would
// take what came from the base branch for the job's change.
func fetchMoved(ctx context.Context, options PushOptions, branch string, log io.Writer) error {
	base := options.Base
	if base == "" {
		base = contract.DefaultBaseRef
	}
	branches := []string{branch}
	if full, err := gitOutput(ctx, options.Git, "rev-parse", "--symbolic-full-name", base); err == nil {
		if name, found := strings.CutPrefix(full, originRefs); found && name != branch {
			branches = append(branches, name)
		}
	}
	// The repository's configuration can name another program for upload-pack.
	args := []string{"fetch", "--no-tags", "--upload-pack", "git-upload-pack", "origin"}
	for _, name := range branches {
		args = append(args, "+refs/heads/"+name+":"+originRefs+name)
	}
	stderr, err := options.Git(ctx, io.Discard, args...)
	if stderr != "" {
		fmt.Fprint(log, stderr)
	}
	if err != nil {
		return errors.New(firstLine(stderr, err))
	}
	return nil
}

// abortRebase aborts only a rebase that started. Git takes HEAD off the branch
// when it starts, and refuses to start when a file is in the way.
func abortRebase(ctx context.Context, git Git, ref string) error {
	if now, err := gitOutput(ctx, git, "symbolic-ref", "--quiet", "HEAD"); err == nil && now == ref {
		return nil
	}
	_, err := gitOutput(ctx, git, "rebase", "--abort")
	if err != nil {
		// The branch itself moves only at the end of a rebase, so it still has
		// the job's work.
		_, headErr := gitOutput(ctx, git, "symbolic-ref", "HEAD", ref)
		err = errors.Join(err, headErr)
	}
	return err
}
