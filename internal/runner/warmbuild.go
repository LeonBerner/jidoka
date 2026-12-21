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

// minWarmSecret is the shortest secret value a build is checked for. It is
// the shortest that runnerv1 masks: a shorter one is too likely to be an
// ordinary word in some file.
const minWarmSecret = 8

type WarmMeta struct {
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

type WarmCloner struct {
	Environment []string
	Access      *egress.Access
	config      [][2]string
}

func (c *WarmCloner) CloneFrom(url, remote string) {
	c.config = append(c.config, [2]string{"url." + remote + ".insteadOf", url})
}

// origin stays the repository's own URL, so jidoka checkout knows the clone.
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

// No process that holds the token may outlive the clone, so SetUpInside runs in
// a process of its own.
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

// Its process must hold none of the run's secrets.
func SetUpInside(ctx context.Context, setup runnerv1.RunRequest, root, home, runtime string, cloned bool) error {
	if reason := setupFailure(RunInside(ctx, setup, root, home, runtime)); reason != "" {
		return errors.New(reason)
	}
	if reason := checkWarm(ctx, filepath.Join(root, "workspace"), cloned, insideEnvironment(os.Environ()), nil); reason != "" {
		return errors.New(reason)
	}
	return errors.Join(RemoveAll(filepath.Join(root, "control")), RemoveAll(runtime))
}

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

func setupFailure(result RunResult) string {
	if result.State == StateSucceeded {
		return ""
	}
	if failure, ok := strings.CutPrefix(result.Error, "step setup: "); ok {
		return "the setup " + failure
	}
	return "the setup could not run: " + result.Error
}

// In a clone, git must see nothing to commit, so the setup's output never lands
// in a commit.
func checkWarm(ctx context.Context, directory string, cloned bool, environment, secrets []string) string {
	if cloned {
		git := openWorkspaceGit(ctx, Workspace{Directory: directory, Environment: environment})
		// The flags win over any setting the setup left in .git. A submodule
		// has config of its own, which the setup can write, so git must not
		// look inside one.
		status, err := git.output(ctx, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=all")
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
