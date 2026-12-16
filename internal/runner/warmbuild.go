package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
)

// The parts of building a warm workspace: clone, set up, check. A WarmStore
// puts them together on the runner's machine, and a runner whose sandboxes
// share no disk with it runs CloneInside and then SetUpInside in one.

// minWarmSecret is the shortest secret value a build is checked for, the
// shortest runnerv1 masks: a shorter one is too likely to be an ordinary
// word in some file.
const minWarmSecret = 8

// WarmMeta is what a warm workspace records of its build, for the runs that
// start from it. Both are empty for one without a repository.
type WarmMeta struct {
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// WarmCloner clones the repository a warm workspace is built from.
type WarmCloner struct {
	// Environment is what git gets: proxies and certificates.
	Environment []string
	// Access, when set, is how git reaches the forge through the egress proxy.
	Access *egress.Access
	// config is more git configuration (CloneFrom).
	config [][2]string
}

// CloneFrom makes the cloner clone remote wherever it would clone url. Tests
// stand a local Git remote in for a forge with it.
func (c *WarmCloner) CloneFrom(url, remote string) {
	c.config = append(c.config, [2]string{"url." + remote + ".insteadOf", url})
}

// Clone clones the run's repository into workspace with the run's token, or
// the placeholder that Access has the proxy fill in, as jidoka checkout does, and moves the default branch to Warm.Commit. It
// returns the branch and commit. origin stays the repository's own URL, so
// jidoka checkout knows the clone.
func (c WarmCloner) Clone(ctx context.Context, request runnerv1.RunRequest, workspace, token string) (WarmMeta, error) {
	commit := request.Warm.Commit
	if commit == "" || runnerv1.ValidateBaseSHA(commit) != nil {
		return WarmMeta{}, fmt.Errorf("%q is not a commit SHA", commit)
	}
	repo, err := forge.ParseRepo(request.Repository)
	if err != nil {
		return WarmMeta{}, err
	}
	credentials, err := forgeauth.StepEnvironment(token, repo, ForgeEndpoint(request, repo))
	if err != nil {
		return WarmMeta{}, err
	}
	environment := c.Environment
	if c.Access != nil {
		trusted, err := os.MkdirTemp("", "jidoka-certificates-")
		if err != nil {
			return WarmMeta{}, err
		}
		defer os.RemoveAll(trusted)
		if environment, err = c.Access.Environment(environment, trusted); err != nil {
			return WarmMeta{}, err
		}
	}
	// The forge's credential helper, which reads the token from the
	// environment, follows the settings that turn every other program off.
	git := workspaceGit{
		dir:    workspace,
		env:    workspaceGitEnv(append(slices.Clone(environment), credentials...)),
		config: slices.Concat(staticGitOverrides, forgeauth.GitSettings(repo), c.config),
	}
	if err := git.run(ctx, nil, "clone", "--quiet", "--no-checkout", "--", repo.CloneURL(), "."); err != nil {
		return WarmMeta{}, err
	}
	if err := git.run(ctx, nil, "reset", "--quiet", "--hard", commit); err != nil {
		return WarmMeta{}, err
	}
	branch, err := git.output(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return WarmMeta{}, err
	}
	return WarmMeta{Branch: branch, Commit: commit}, nil
}

// CloneInside is the first half of a build inside a sandbox: it clones
// request's repository into root/workspace with the run's token or GH_TOKEN.
// No process that holds the token may outlive it, so SetUpInside runs in a
// process of its own. No file of the clone may hold the token.
func (c WarmCloner) CloneInside(ctx context.Context, request runnerv1.RunRequest, root string) (WarmMeta, error) {
	if request.Warm == nil {
		return WarmMeta{}, errors.New("the run has no warm workspace to build")
	}
	token, err := RunToken(request, os.Getenv("GH_TOKEN"))
	if err != nil {
		return WarmMeta{}, err
	}
	if c.Access, err = insideAccess(); err != nil {
		return WarmMeta{}, err
	}
	c.Environment = insideEnvironment(os.Environ())
	workspace := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		return WarmMeta{}, err
	}
	meta, err := c.Clone(ctx, request, workspace, token)
	if err != nil {
		return WarmMeta{}, fmt.Errorf("clone %s at %s: %w", request.Repository, request.Warm.Commit, err)
	}
	if reason := checkWarm(ctx, workspace, false, nil, []string{token}); reason != "" {
		return WarmMeta{}, errors.New(reason)
	}
	return meta, nil
}

// SetUpInside is the second half of a build inside a sandbox: it runs setup,
// which WarmSetup made, in root/workspace and home, and checks what it left
// when the workspace holds a clone. It leaves only the workspace and home.
// Its process must hold none of the run's secrets, so there is none to look
// for in what the setup left. The error says why to keep nothing.
func SetUpInside(ctx context.Context, setup runnerv1.RunRequest, root, home, runtime string, cloned bool) error {
	if reason := setupFailure(RunInside(ctx, setup, root, home, runtime)); reason != "" {
		return errors.New(reason)
	}
	if reason := checkWarm(ctx, filepath.Join(root, "workspace"), cloned, insideEnvironment(os.Environ()), nil); reason != "" {
		return errors.New(reason)
	}
	return errors.Join(RemoveAll(filepath.Join(root, "control")), RemoveAll(runtime))
}

// WarmSetup is the run whose one step is the setup of request's warm
// workspace. It names no repository and has no token.
func WarmSetup(request runnerv1.RunRequest) (runnerv1.RunRequest, error) {
	id, err := randomID("run", 12)
	if err != nil {
		return runnerv1.RunRequest{}, err
	}
	return runnerv1.RunRequest{
		RunID:         id,
		JobID:         request.JobID,
		Pipeline:      request.Pipeline,
		Prompt:        "Set up the warm workspace.",
		Steps:         []runnerv1.Step{{Name: "setup", Run: request.Warm.Run}},
		TimeoutMillis: request.TimeoutMillis,
		GitName:       request.GitName,
		GitEmail:      request.GitEmail,
	}, nil
}

// setupFailure says why the run WarmSetup made failed, or "".
func setupFailure(result RunResult) string {
	if result.State == StateSucceeded {
		return ""
	}
	if failure, ok := strings.CutPrefix(result.Error, "step setup: "); ok {
		return "the setup " + failure
	}
	return "the setup could not run: " + result.Error
}

// checkWarm says why the runner will not keep what the setup left in directory,
// or "". In a clone, git must see nothing to commit, so the setup's output
// never lands in a commit. No file may hold a secret.
func checkWarm(ctx context.Context, directory string, cloned bool, environment, secrets []string) string {
	if cloned {
		git := openWorkspaceGit(ctx, Workspace{Directory: directory, Environment: environment})
		// The flags win over any setting the setup left in .git.
		status, err := git.output(ctx, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil {
			return fmt.Sprintf("git status after the setup: %v", err)
		}
		if status != "" {
			lines := strings.Split(status, "\n")
			return fmt.Sprintf("the setup left changes git does not ignore, such as %s. Add what it makes to .gitignore", strings.TrimSpace(lines[0][min(2, len(lines[0])):]))
		}
	}
	holder, err := holdsSecret(directory, secrets)
	if err != nil {
		return fmt.Sprintf("look for secrets after the setup: %v", err)
	}
	if holder != "" {
		return fmt.Sprintf("the setup left a secret of the run in %s", holder)
	}
	return ""
}

// holdsSecret returns the first regular file under directory that holds one
// of secrets, as a path from directory, or "".
func holdsSecret(directory string, secrets []string) (string, error) {
	var values [][]byte
	longest := 0
	for _, secret := range secrets {
		if len(secret) >= minWarmSecret {
			values = append(values, []byte(secret))
			longest = max(longest, len(secret))
		}
	}
	if len(values) == 0 {
		return "", nil
	}
	var found string
	buffer := make([]byte, 1<<20+longest)
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		holds, err := fileHolds(path, values, buffer, longest)
		if err != nil {
			return err
		}
		if holds {
			found, _ = filepath.Rel(directory, path)
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

// fileHolds reports whether the regular file at path holds one of values,
// reading it through buffer, which holds longest bytes more than one read.
func fileHolds(path string, values [][]byte, buffer []byte, longest int) (bool, error) {
	// A FIFO left in place of the file never blocks the open.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return false, err
	}
	kept := 0
	for {
		read, err := file.Read(buffer[kept : len(buffer)-longest+kept])
		window := buffer[:kept+read]
		for _, value := range values {
			if bytes.Contains(window, value) {
				return true, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		// A value split across two reads is whole in the next window.
		kept = min(longest-1, len(window))
		copy(buffer, window[len(window)-kept:])
	}
}
