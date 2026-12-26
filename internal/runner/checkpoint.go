package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forgeauth"
	"github.com/LeonBerner/tsune/internal/platform/mask"
	"github.com/LeonBerner/tsune/internal/ship"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const (
	checkpointCommandTimeout = 30 * time.Second
	saveTimeout              = 2 * time.Minute
	// A restore also fetches missing objects and writes every file again, so it gets
	// more time than a save.
	restoreTimeout = 10 * time.Minute
)

var (
	errCheckpointTooLarge = errors.New("checkpoint exceeds maximum size. If the job merges a newer base branch, merge it in the step named checkout, so that its commits are not in the change")
	errCheckpointSecret   = errors.New("the workspace holds a secret")
	errOtherVersion       = errors.New("another version of Tsune saved the change, and this runner cannot check it. Use the same version of Tsune for the control plane, each runner and each runner image, then cancel the job and run it again")
	validGitSHA           = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
)

const (
	originBranches = "refs/remotes/origin/"
	originHead     = originBranches + "HEAD"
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

// gateBase is where the work of a job starts, noted right after the checkout so
// that no later step can move it.
type gateBase struct {
	ref string
	// branch is the name of ref for a person.
	branch string
	// commits starts with the tip of ref.
	commits []string
	remote  gateOrigin
}

// gateOrigin is where git gets the objects that a partial or shallow clone left
// out.
type gateOrigin struct {
	url, filter string
	partial     bool
	// forge comes after every override, so git sends the step's forge token over
	// https to the repository's own host and path and nowhere else.
	forge [][2]string
}

func (r gateOrigin) settings() [][2]string {
	if r.url == "" {
		return nil
	}
	settings := [][2]string{{"remote.origin.url", r.url}}
	if r.partial {
		settings = append(settings, [2]string{"remote.origin.promisor", "true"})
	}
	if r.partial && r.filter != "" {
		settings = append(settings, [2]string{"remote.origin.partialCloneFilter", r.filter})
	}
	return slices.Concat(settings, r.forge)
}

// noteBase gives nil when the workspace has no repository.
func noteBase(workspace Workspace, baseBranch, repository string) (*gateBase, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkpointCommandTimeout)
	defer cancel()
	_, err := os.Lstat(filepath.Join(workspace.Directory, ".git"))
	git := workspaceGit{}
	if err == nil {
		git = openWorkspaceGit(ctx, workspace)
	}
	if err != nil || !isGitWorkTree(ctx, git) {
		return nil, refuseRepositoryInFolder(ctx, workspace.Directory)
	}
	remote, err := noteOrigin(ctx, git, repository)
	if err != nil {
		return nil, err
	}
	base := &gateBase{remote: remote}
	if base.ref, err = resolveCheckpointBase(ctx, git, baseBranch); err != nil {
		return nil, err
	}
	if base.ref != "" {
		base.branch = branchName(ctx, git, base.ref)
	}
	start := cmp.Or(base.ref, "HEAD")
	// A repository without a commit has no base, so a gate shows all of it.
	if commit, err := git.output(ctx, "rev-parse", "--verify", "--quiet", start+"^{commit}"); err == nil {
		base.commits = []string{commit}
	}
	return base, nil
}

// refuseRepositoryInFolder refuses a repository in a folder of the workspace, because no
// gate can show its change.
func refuseRepositoryInFolder(ctx context.Context, directory string) error {
	return filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fmt.Errorf("look for a repository in the folders of the workspace: %w", ctx.Err())
		}
		if err != nil || entry.Name() != ".git" || filepath.Dir(path) == directory {
			return nil
		}
		folder, err := filepath.Rel(directory, filepath.Dir(path))
		if err != nil {
			return err
		}
		return fmt.Errorf("the step named checkout made the repository in the folder %q, and a gate shows only the repository of the workspace. Use `git clone <address> .` to clone into the workspace itself", folder)
	})
}

func branchName(ctx context.Context, git workspaceGit, ref string) string {
	if ref == originHead {
		ref, _ = git.output(ctx, "symbolic-ref", "--quiet", originHead)
	}
	name, _ := strings.CutPrefix(ref, originBranches)
	return name
}

func noteOrigin(ctx context.Context, git workspaceGit, repository string) (gateOrigin, error) {
	url, err := git.output(ctx, "remote", "get-url", "origin")
	if err != nil {
		return gateOrigin{}, nil
	}
	remote := gateOrigin{url: url}
	partial, _ := git.output(ctx, "config", "--type=bool", "--get", "remote.origin.promisor")
	remote.partial = partial == "true"
	remote.filter, _ = git.output(ctx, "config", "--get", "remote.origin.partialCloneFilter")
	if repository != "" {
		repo, err := forge.ParseRepo(repository)
		if err != nil {
			return gateOrigin{}, err
		}
		remote.forge = forgeauth.GitSettings(repo)
	}
	return remote, nil
}

func saveCheckpoint(workspace Workspace, base *gateBase, failedStep string, extraControlFiles ...string) (*runnerv1.Checkpoint, error) {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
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
	switch isRepository := isGitWorkTree(ctx, git); {
	case isRepository && base == nil:
		return nil, errors.New("no step named checkout made the repository in the workspace, so a later run could not get it again")
	case !isRepository && base != nil:
		return nil, errors.New("the workspace is no git repository any more, so the runner cannot tell what changed")
	case isRepository:
		if err := saveChange(ctx, git, base, cp); ctx.Err() != nil {
			return nil, fmt.Errorf("git needs more than %s for this change", saveTimeout)
		} else if err != nil {
			return nil, err
		}
	}

	if cp.SizeBytes() > runnerv1.MaxPatchBytes {
		return nil, errCheckpointTooLarge
	}
	return cp, nil
}

func saveChange(ctx context.Context, git workspaceGit, base *gateBase, cp *runnerv1.Checkpoint) error {
	head, err := git.output(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return fmt.Errorf("read git HEAD: %w", err)
	}
	cp.HeadSHA, cp.BaseRef = head, base.ref
	clean, removeClean, err := openCleanGit(ctx, git, base.remote, false)
	if err != nil {
		return err
	}
	defer removeClean()
	commits, err := clean.since(ctx, head, base.commits)
	if unknown := (*unknownParentError)(nil); errors.As(err, &unknown) {
		if shallow, _ := clean.output(ctx, "rev-parse", "--is-shallow-repository"); shallow == "true" {
			if clean, err = clean.deepen(ctx, git.dir); err != nil {
				return fmt.Errorf("%w: %w", unknown, err)
			}
			commits, err = clean.since(ctx, head, base.commits)
		}
	}
	if err != nil {
		return err
	}
	if cp.BaseSHA = head; len(commits) > 0 {
		// Commits with no common history have no merge base.
		_, cp.BaseSHA, _ = clean.exitCode(ctx, append([]string{"merge-base", head}, base.commits...)...)
	}
	if cp.Start, err = clean.workStart(ctx, commits, head, base); err != nil {
		return fmt.Errorf("compare the work with its base branch: %w", err)
	}

	trees := map[string]string{}
	var pairs [][2]string
	for _, commit := range commits {
		parents, err := clean.parentTrees(ctx, commit, trees)
		if err != nil {
			return err
		}
		trees[commit.sha] = commit.tree
		for _, parent := range parents {
			pairs = append(pairs, [2]string{parent, commit.tree})
		}
	}
	headTree, err := clean.treeOf(ctx, head, trees)
	if err != nil {
		return err
	}
	diffs, err := clean.diffs(ctx, pairs, runnerv1.MaxPatchBytes, patchFormat...)
	if err != nil {
		return err
	}
	if cp.Tree, err = workspaceTree(ctx, git); err != nil {
		return err
	}
	uncommitted, err := clean.diffs(ctx, [][2]string{{headTree, cp.Tree}}, runnerv1.MaxPatchBytes, patchFormat...)
	if err != nil {
		return err
	}
	var patch strings.Builder
	branches := map[string]string{}
	for _, commit := range commits {
		if len(commit.parents) < 2 {
			patch.WriteString(contract.SaveCommit(commit.sha, commit.raw, diffs[0]))
			diffs = diffs[1:]
			continue
		}
		parents := make([]contract.ParentChange, len(commit.parents))
		for index, parent := range commit.parents {
			parents[index] = contract.ParentChange{SHA: parent, Diff: diffs[index]}
			if _, listed := trees[parent]; listed {
				continue
			}
			if _, known := branches[parent]; !known {
				if branches[parent], err = clean.branchWith(ctx, parent, base); err != nil {
					return err
				}
			}
			parents[index].BaseBranch = branches[parent]
		}
		patch.WriteString(contract.SaveMerge(commit.sha, commit.raw, parents))
		diffs = diffs[len(parents):]
	}
	cp.Patch, cp.Worktree = []byte(patch.String()), []byte(uncommitted[0])
	if cp.SizeBytes() > runnerv1.MaxPatchBytes {
		return nil
	}
	// A change that no later run could restore must stop here, before a person
	// approves it.
	if err := clean.rebuild(ctx, contract.ReadCheckpoint(cp), cp.HeadSHA, cp.Tree); err != nil {
		return fmt.Errorf("the saved change cannot be restored: %w", err)
	}
	return nil
}

// A person can allow a held push only from its checkpoint, so held keeps the
// commits that the push guard stopped.
func withoutSecrets(checkpoint *runnerv1.Checkpoint, secrets []ship.Secret, held bool) (*runnerv1.Checkpoint, error) {
	values := make([]string, len(secrets))
	for index, secret := range secrets {
		values[index] = secret.Value
	}
	for name, body := range checkpoint.ControlFiles {
		checkpoint.ControlFiles[name] = mask.MaskSecrets(body, values...)
	}
	change := contract.ReadCheckpoint(checkpoint)
	var found []string
	seen := slices.Clone(checkpoint.AllowedSecrets)
	add := func(patch, where string) {
		for _, secret := range ship.SecretsInPatch(patch, secrets) {
			if !slices.Contains(seen, secret.Hash) {
				seen, found = append(seen, secret.Hash), append(found, secret.Finding+where)
			}
		}
	}
	if !held {
		for _, commit := range change.Commits {
			add(addedBy(commit), fmt.Sprintf(" in commit %s. If this commit is from the base branch, merge that branch in the step named checkout", commit.SHA[:min(len(commit.SHA), 7)]))
		}
	}
	add(change.UncommittedDiff, "")
	switch len(found) {
	case 0:
		return checkpoint, nil
	case 1:
		return nil, fmt.Errorf("%w: it %s", errCheckpointSecret, found[0])
	}
	return nil, fmt.Errorf("%w: it %s. More findings: %d", errCheckpointSecret, found[0], len(found)-1)
}

// addedBy compares a merge with its first parent only, because the runner also
// reads each other commit that the job added.
func addedBy(commit contract.CommitChange) string {
	return contract.SaveCommit(commit.SHA, commit.Object, commit.AgainstParents()[0].Diff)
}

// allowedSecrets adds the secrets that a person saw in the findings of a held push
// to those that a person allowed before.
func allowedSecrets(checkpoint *runnerv1.Checkpoint, secrets []ship.Secret, findings []string) []string {
	var patches []string
	for _, commit := range contract.ReadCheckpoint(checkpoint).Commits {
		patches = append(patches, addedBy(commit))
	}
	allowed := slices.Concat(checkpoint.AllowedSecrets, ship.NamedSecrets(patches, secrets, findings, checkpoint.AllowedSecrets))
	slices.Sort(allowed)
	return slices.Compact(allowed)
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

	if checkpoint.HeadSHA == "" && len(checkpoint.Patch) == 0 && len(checkpoint.Worktree) == 0 {
		if log != nil && restoredFiles > 0 {
			_ = log.append("checkpoint.restored", "", fmt.Sprintf("files=%d", restoredFiles))
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, restoreTimeout)
	defer cancel()
	git := openWorkspaceGit(ctx, workspace)
	if !isGitWorkTree(ctx, git) {
		return errors.New("workspace is not a git repository")
	}
	remote, err := noteOrigin(ctx, git, repository)
	if err != nil {
		return err
	}
	git.config = slices.Concat(git.config, remote.forge)
	change := contract.ReadCheckpoint(checkpoint)
	outside, err := builtOn(change, checkpoint)
	if err != nil {
		return err
	}
	for _, sha := range outside {
		if err := ensureCommit(ctx, git, sha); err != nil {
			return fmt.Errorf("resolve checkpoint base commit %s: %w", sha, err)
		}
	}
	clean, removeClean, err := openCleanGit(ctx, git, remote, true)
	if err != nil {
		return err
	}
	defer removeClean()
	if err := clean.rebuild(ctx, change, checkpoint.HeadSHA, checkpoint.Tree); err != nil {
		return err
	}
	if err := moveWorkspace(ctx, git, checkpoint.HeadSHA, checkpoint.Tree); err != nil {
		return err
	}
	if log != nil {
		_ = log.append("checkpoint.restored", "", fmt.Sprintf("commits=%t worktree=%t files=%d", len(change.Commits) > 0, len(change.Uncommitted) > 0, restoredFiles))
	}
	return nil
}

// builtOn are the commits that a restore needs before it can apply the change.
func builtOn(change contract.Change, checkpoint *runnerv1.Checkpoint) ([]string, error) {
	if !validGitSHA.MatchString(checkpoint.HeadSHA) || !validGitSHA.MatchString(checkpoint.Tree) {
		return nil, errOtherVersion
	}
	commits := make([]commitObject, 0, len(change.Commits))
	for _, saved := range change.Commits {
		if saved.Object == "" {
			return nil, errOtherVersion
		}
		commit, err := readCommitObject(saved.SHA, saved.Object)
		if err != nil {
			return nil, err
		}
		commits = append(commits, commit)
	}
	return outsideParents(commits, checkpoint.HeadSHA), nil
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

// resolveCheckpointBase reads whole names only, because git takes a tag before a
// branch on origin when a name is short.
func resolveCheckpointBase(ctx context.Context, git workspaceGit, baseBranch string) (string, error) {
	candidates := []string{originHead, originBranches + "main", originBranches + "master"}
	if baseBranch != "" {
		candidates = append([]string{originBranches + baseBranch}, candidates...)
	}
	for _, candidate := range candidates {
		if git.run(ctx, nil, "show-ref", "--verify", "--quiet", candidate) == nil {
			return candidate, nil
		}
	}
	return "", nil
}

func ensureCommit(ctx context.Context, git workspaceGit, baseSHA string) error {
	if git.run(ctx, nil, "cat-file", "-e", baseSHA+"^{commit}") == nil {
		return nil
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
	if err := git.run(ctx, nil, "cat-file", "-e", baseSHA+"^{commit}"); err == nil || fetchErr == nil {
		return err
	}
	return fmt.Errorf("fetch base commit %s from origin: %w", baseSHA, fetchErr)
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
