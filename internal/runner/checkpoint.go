package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/platform/mask"
	"github.com/LeonBerner/tsune/internal/ship"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const checkpointCommandTimeout = 30 * time.Second

var (
	errCheckpointTooLarge  = errors.New("checkpoint exceeds maximum size")
	errCheckpointSecret    = errors.New("the workspace holds a secret")
	defaultCheckpointBases = []string{"origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"}
	validGitSHA            = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
)

func canCheckpointStep(steps []runnerv1.Step, failedIndex int) bool {
	if failedIndex <= 0 || failedIndex >= len(steps) {
		return false
	}
	for index, step := range steps {
		if step.Name == "checkout" {
			return failedIndex > index
		}
	}
	return true
}

func stepIndex(steps []runnerv1.Step, name string) int {
	for index, step := range steps {
		if step.Name == name {
			return index
		}
	}
	return -1
}

func captureCheckpoint(workspace Workspace, branch, baseBranch, failedStep string, extraControlFiles ...string) (*runnerv1.Checkpoint, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkpointCommandTimeout)
	defer cancel()

	cp := &runnerv1.Checkpoint{FailedStep: failedStep}
	files, err := readCheckpointControlFiles(workspace.Control, extraControlFiles...)
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		cp.ControlFiles = files
	}

	git := openWorkspaceGit(ctx, workspace)
	if isGitWorkTree(ctx, git) {
		headSHA, err := git.output(ctx, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return nil, fmt.Errorf("read git HEAD: %w", err)
		}
		if headSHA == "" {
			return nil, errors.New("read git HEAD: empty commit SHA")
		}
		cp.HeadSHA = headSHA
		baseRef, baseSHA, patch, err := captureCommitPatch(ctx, workspace, git, branch, baseBranch)
		if err != nil {
			return nil, err
		}
		cp.BaseRef = baseRef
		if len(patch) > 0 {
			cp.Patch = patch
			cp.BaseSHA = baseSHA
		} else {
			cp.BaseSHA = headSHA
		}
		worktree, err := captureWorktreePatch(ctx, git)
		if err != nil {
			return nil, err
		}
		if len(worktree) > 0 {
			cp.Worktree = worktree
		}
	}

	if cp.SizeBytes() > runnerv1.MaxPatchBytes {
		return nil, fmt.Errorf("%w (%d bytes; limit is %d bytes)", errCheckpointTooLarge, cp.SizeBytes(), runnerv1.MaxPatchBytes)
	}
	return cp, nil
}

// A person can allow a held push only from its checkpoint, so commitsJudged
// keeps the commits that the push guard already reported.
func withoutSecrets(checkpoint *runnerv1.Checkpoint, secrets []string, commitsJudged bool) (*runnerv1.Checkpoint, error) {
	for name, body := range checkpoint.ControlFiles {
		checkpoint.ControlFiles[name] = mask.MaskSecrets(body, secrets...)
	}
	named := make([]ship.Secret, len(secrets))
	for index, value := range secrets {
		named[index] = ship.Secret{Name: "a secret of this run", Value: value}
	}
	findings := ship.SecretsInPatch(string(checkpoint.Worktree), named)
	if !commitsJudged {
		findings = append(ship.SecretsInPatch(string(checkpoint.Patch), named), findings...)
	}
	switch len(findings) {
	case 0:
		return checkpoint, nil
	case 1:
		return nil, fmt.Errorf("%w: it %s", errCheckpointSecret, findings[0].Finding)
	}
	return nil, fmt.Errorf("%w: it %s, and there are %d more findings", errCheckpointSecret, findings[0].Finding, len(findings)-1)
}

// The steps that ran before it can change the control directory, so the files
// go through writeControlFile. The forge token that fetches a missing base
// commit goes only to repository.
func restoreCheckpoint(ctx context.Context, workspace Workspace, checkpoint *runnerv1.Checkpoint, repository string, log *eventLog) error {
	if checkpoint == nil {
		return nil
	}
	restoredFiles := 0
	for _, name := range slices.Sorted(maps.Keys(checkpoint.ControlFiles)) {
		if !slices.Contains(checkpointControlFiles, name) && !runnerv1.ValidControlFileName(name) {
			continue
		}
		if err := writeControlFile(workspace.Control, name, []byte(checkpoint.ControlFiles[name]), workspace.User); err != nil {
			return fmt.Errorf("restore control file %s: %w", name, err)
		}
		restoredFiles++
	}

	needsGit := len(checkpoint.Patch) > 0 || len(checkpoint.Worktree) > 0 || checkpoint.BaseSHA != "" || checkpoint.BaseRef != ""
	if !needsGit {
		if log != nil && restoredFiles > 0 {
			_ = log.append("checkpoint.restored", "", fmt.Sprintf("files=%d", restoredFiles))
		}
		return nil
	}

	cmdCtx, cancel := context.WithTimeout(ctx, checkpointCommandTimeout)
	defer cancel()

	git := openWorkspaceGit(cmdCtx, workspace)
	if !isGitWorkTree(cmdCtx, git) {
		return errors.New("workspace is not a git repository")
	}
	if repository != "" {
		repo, err := forge.ParseRepo(repository)
		if err != nil {
			return err
		}
		git = git.withForge(repo)
	}

	appliedCommits := false
	currentHead, err := git.output(cmdCtx, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return fmt.Errorf("read workspace HEAD: %w", err)
	}
	if checkpoint.HeadSHA == "" || currentHead != checkpoint.HeadSHA {
		switch {
		case checkpoint.BaseSHA != "":
			baseSHA, err := resolveRestoreBaseSHA(cmdCtx, git, checkpoint.BaseSHA)
			if err != nil {
				return fmt.Errorf("resolve checkpoint base commit %s: %w", checkpoint.BaseSHA, err)
			}
			if baseSHA != "" && currentHead != baseSHA {
				if err := git.run(cmdCtx, nil, "reset", "--hard", baseSHA); err != nil {
					return fmt.Errorf("reset branch to %s: %w", checkpoint.BaseSHA, err)
				}
			}
		case checkpoint.BaseRef != "":
			baseSHA, err := resolveRestoreBase(cmdCtx, git, checkpoint.BaseRef)
			if err != nil {
				return fmt.Errorf("resolve checkpoint base %s: %w", checkpoint.BaseRef, err)
			}
			if baseSHA != "" && currentHead != baseSHA {
				if err := git.run(cmdCtx, nil, "reset", "--hard", baseSHA); err != nil {
					return fmt.Errorf("reset branch to %s: %w", checkpoint.BaseRef, err)
				}
			}
		}
		if len(checkpoint.Patch) > 0 {
			if err := git.run(cmdCtx, checkpoint.Patch, "am", "--3way"); err != nil {
				_ = git.run(cmdCtx, nil, "am", "--abort")
				return fmt.Errorf("apply checkpoint commits: %w", err)
			}
			appliedCommits = true
		}
	}

	appliedWorktree := false
	if len(checkpoint.Worktree) > 0 {
		if err := git.run(cmdCtx, checkpoint.Worktree, "apply", "--whitespace=nowarn"); err != nil {
			return fmt.Errorf("apply checkpoint uncommitted changes: %w", err)
		}
		appliedWorktree = true
	}

	if log != nil {
		_ = log.append("checkpoint.restored", "", fmt.Sprintf("commits=%t worktree=%t files=%d", appliedCommits, appliedWorktree, restoredFiles))
	}
	return nil
}

var checkpointControlFiles = []string{
	contract.ReviewFile,
	contract.FirstReviewFile,
	contract.AssumptionsFile,
	contract.GateFile,
	contract.RouteFile,
	contract.LinkedJobsFile,
}

func readCheckpointControlFiles(control string, extraFiles ...string) (map[string]string, error) {
	files := map[string]string{}
	for _, name := range checkpointControlFiles {
		body, err := readControlBytes(control, name, maxControlFile)
		if err != nil || len(body) == 0 {
			continue
		}
		files[name] = string(body)
	}
	for _, name := range extraFiles {
		if name == "" {
			continue
		}
		if !runnerv1.ValidControlFileName(name) {
			return nil, fmt.Errorf("invalid control file name %q", name)
		}
		if _, exists := files[name]; exists {
			continue
		}
		body, err := readControlBytes(control, name, maxControlFile)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		if len(body) > 0 {
			files[name] = string(body)
		}
	}
	return files, nil
}

func checkpointGitEnv(base []string) []string {
	env := sanitizedEnvironment(base)
	hasAuthorName, hasAuthorEmail := false, false
	hasCommitterName, hasCommitterEmail := false, false
	for _, entry := range env {
		switch {
		case strings.HasPrefix(entry, "GIT_AUTHOR_NAME="):
			hasAuthorName = strings.TrimPrefix(entry, "GIT_AUTHOR_NAME=") != ""
		case strings.HasPrefix(entry, "GIT_AUTHOR_EMAIL="):
			hasAuthorEmail = strings.TrimPrefix(entry, "GIT_AUTHOR_EMAIL=") != ""
		case strings.HasPrefix(entry, "GIT_COMMITTER_NAME="):
			hasCommitterName = strings.TrimPrefix(entry, "GIT_COMMITTER_NAME=") != ""
		case strings.HasPrefix(entry, "GIT_COMMITTER_EMAIL="):
			hasCommitterEmail = strings.TrimPrefix(entry, "GIT_COMMITTER_EMAIL=") != ""
		}
	}
	if !hasAuthorName {
		env = append(env, "GIT_AUTHOR_NAME=tsune")
	}
	if !hasAuthorEmail {
		env = append(env, "GIT_AUTHOR_EMAIL=tsune@localhost")
	}
	if !hasCommitterName {
		env = append(env, "GIT_COMMITTER_NAME=tsune")
	}
	if !hasCommitterEmail {
		env = append(env, "GIT_COMMITTER_EMAIL=tsune@localhost")
	}
	return env
}

func isGitWorkTree(ctx context.Context, git workspaceGit) bool {
	out, err := git.output(ctx, "rev-parse", "--is-inside-work-tree")
	return err == nil && out == "true"
}

func isGitAncestor(ctx context.Context, git workspaceGit, ancestor, descendant string) (bool, error) {
	code, _, err := git.exitCode(ctx, "merge-base", "--is-ancestor", ancestor, descendant)
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, err
}

func resolveCheckpointBase(ctx context.Context, git workspaceGit, branch, baseBranch string) (string, error) {
	// If the job's branch already exists on origin and is an ancestor of HEAD,
	// only capture commits beyond origin/<branch>. Then checkout + git am
	// fast-forwards cleanly and replays no commit already on the remote branch.
	if branch != "" {
		remoteBranch := "refs/remotes/origin/" + branch
		if _, err := git.output(ctx, "rev-parse", "--verify", remoteBranch); err == nil {
			isAncestor, err := isGitAncestor(ctx, git, remoteBranch, "HEAD")
			if err != nil {
				return "", err
			}
			if isAncestor {
				return remoteBranch, nil
			}
		}
	}
	if baseBranch != "" {
		for _, candidate := range []string{contract.BaseRef(baseBranch), "refs/remotes/origin/" + baseBranch} {
			if _, err := git.output(ctx, "rev-parse", "--verify", candidate); err == nil {
				return candidate, nil
			}
		}
	}
	for _, candidate := range defaultCheckpointBases {
		if _, err := git.output(ctx, "rev-parse", "--verify", candidate); err == nil {
			return candidate, nil
		}
	}
	return "", nil
}

func resolveRestoreBaseSHA(ctx context.Context, git workspaceGit, baseSHA string) (string, error) {
	if !validGitSHA.MatchString(baseSHA) {
		return "", fmt.Errorf("invalid base commit %q", baseSHA)
	}
	if sha, err := git.output(ctx, "rev-parse", "--verify", baseSHA+"^{commit}"); err == nil && sha != "" {
		return sha, nil
	}
	// When restoring into a shallow checkout after origin/HEAD advanced, the
	// pinned base commit may not be present locally yet. Fetch it from origin.
	fetchErr := git.run(ctx, nil, "fetch", "--no-tags", "--upload-pack=git-upload-pack", "--depth=1", "origin", baseSHA)
	if fetchErr != nil {
		if shallow, err := git.output(ctx, "rev-parse", "--is-shallow-repository"); err == nil && shallow == "true" {
			_ = git.run(ctx, nil, "fetch", "--no-tags", "--upload-pack=git-upload-pack", "--unshallow", "origin")
		} else {
			_ = git.run(ctx, nil, "fetch", "--no-tags", "--upload-pack=git-upload-pack", "origin")
		}
	}
	if sha, err := git.output(ctx, "rev-parse", "--verify", baseSHA+"^{commit}"); err == nil && sha != "" {
		return sha, nil
	}
	if fetchErr != nil {
		return "", fmt.Errorf("fetch base commit %s from origin: %w", baseSHA, fetchErr)
	}
	return "", fmt.Errorf("cannot resolve base commit %q", baseSHA)
}

func resolveRestoreBase(ctx context.Context, git workspaceGit, baseRef string) (string, error) {
	if baseRef == "" || strings.HasPrefix(baseRef, "-") || strings.ContainsAny(baseRef, " \t\r\n\x00") {
		return "", fmt.Errorf("invalid base ref %q", baseRef)
	}
	if sha, err := git.output(ctx, "rev-parse", "--verify", baseRef+"^{commit}"); err == nil && sha != "" {
		return sha, nil
	}
	if slices.Contains(defaultCheckpointBases, baseRef) {
		for _, candidate := range defaultCheckpointBases {
			if sha, err := git.output(ctx, "rev-parse", "--verify", candidate+"^{commit}"); err == nil && sha != "" {
				return sha, nil
			}
		}
	}
	return "", fmt.Errorf("cannot resolve base ref %q", baseRef)
}

func resolveCheckpointBaseSHA(ctx context.Context, git workspaceGit, base string) (string, error) {
	code, sha, err := git.exitCode(ctx, "merge-base", base, "HEAD")
	if code == 0 && sha != "" {
		return sha, nil
	}
	if code != 0 && code != 1 {
		return "", err
	}
	return git.output(ctx, "rev-parse", "--verify", base+"^{commit}")
}

func captureCommitPatch(ctx context.Context, workspace Workspace, git workspaceGit, branch, baseBranch string) (string, string, []byte, error) {
	base, err := resolveCheckpointBase(ctx, git, branch, baseBranch)
	if err != nil {
		return "", "", nil, err
	}
	if base == "" {
		if saved := savedPatch(workspace.Control); len(saved) > 0 {
			return "", "", saved, nil
		}
		return "", "", nil, nil
	}
	baseSHA, err := resolveCheckpointBaseSHA(ctx, git, base)
	if err != nil {
		return "", "", nil, err
	}
	ahead, err := git.output(ctx, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return "", "", nil, err
	}
	if ahead == "" || ahead == "0" {
		return base, baseSHA, nil, nil
	}
	if base == contract.BaseRef(baseBranch) {
		if saved := savedPatch(workspace.Control); len(saved) > 0 {
			return base, baseSHA, saved, nil
		}
	}
	commitRange := base + "..HEAD"
	merges, err := git.output(ctx, "rev-list", "--merges", "--count", commitRange)
	if err != nil {
		return "", "", nil, err
	}
	if merges != "0" {
		commitRange, err = squashCheckpointRange(ctx, git, base)
		if err != nil {
			return "", "", nil, err
		}
	}
	patch, err := git.outputLimited(ctx, runnerv1.MaxPatchBytes, "format-patch", "--stdout", "--binary", "--no-ext-diff", "--no-textconv", commitRange)
	if err != nil {
		return "", "", nil, err
	}
	return base, baseSHA, patch, nil
}

func squashCheckpointRange(ctx context.Context, git workspaceGit, base string) (string, error) {
	fork, err := git.output(ctx, "merge-base", base, "HEAD")
	if err != nil {
		return "", err
	}
	message, err := git.output(ctx, "log", "--reverse", "--no-merges", "--format=%B", base+"..HEAD")
	if err != nil {
		return "", err
	}
	if message == "" {
		if message, err = git.output(ctx, "log", "-1", "--format=%B", "HEAD"); err != nil {
			return "", err
		}
	}
	author, err := git.output(ctx, "log", "-1", "--format=%an%x00%ae", "HEAD")
	if err != nil {
		return "", err
	}
	name, email, _ := strings.Cut(author, "\x00")
	commit, err := git.output(ctx, "-c", "user.name="+name, "-c", "user.email="+email,
		"commit-tree", "HEAD^{tree}", "-p", fork, "-m", message)
	if err != nil {
		return "", err
	}
	return fork + ".." + commit, nil
}

func captureWorktreePatch(ctx context.Context, git workspaceGit) ([]byte, error) {
	status, err := git.output(ctx, "status", "--porcelain", "--ignore-submodules=all")
	if err != nil || status == "" {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp(git.tempDir(), "tsune-checkpoint-idx-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	// Git writes the index there, as the steps' user.
	if err := Chown(tmpDir, git.user); err != nil {
		return nil, err
	}

	git = git.withEnv("GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index"))
	if _, err := git.output(ctx, "read-tree", "HEAD"); err != nil {
		return nil, err
	}
	// git add refreshes the index, which runs git status inside each
	// submodule with that submodule's own config. Leaving submodules out
	// keeps it from running anything their config names.
	add := []string{"add", "-A", "--", "."}
	submodules, err := git.output(ctx, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	for entry := range strings.SplitSeq(submodules, "\x00") {
		mode, rest, _ := strings.Cut(entry, " ")
		_, path, found := strings.Cut(rest, "\t")
		if mode == "160000" && found {
			add = append(add, ":(exclude,literal)"+path)
		}
	}
	if _, err := git.output(ctx, add...); err != nil {
		return nil, err
	}
	return git.outputLimited(ctx, runnerv1.MaxPatchBytes, "diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "HEAD")
}
