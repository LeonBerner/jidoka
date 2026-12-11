package agentrunner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/sandbox"
)

// The only variables a step inherits from the runner, besides the runner's env.
var environmentAllowlist = []string{"PATH", "LANG", "TMPDIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "PLAYWRIGHT_BROWSERS_PATH"}

// An unsandboxed login run keeps the OS user's identity, so a tool can find its login.
var loginAllowlist = []string{"USER", "LOGNAME"}

// Local runs each step as a process on this machine, in a private directory.
type Local struct {
	// Jidoka is the program steps run as jidoka. Empty is this process's
	// own executable.
	Jidoka string
	config config.Runner
	getenv func(string) string
	// sandbox confines every step, when runner.yaml enables it.
	sandbox *sandbox.Sandbox
	// stepUser is the OS user every step runs as, when runner.yaml names
	// one. Nil is the runner's own user.
	stepUser *syscall.Credential
}

// NewLocal checks that every variable this runner passes to steps is set.
// GH_TOKEN is optional: a control plane with a GitHub App sends each run a
// token of its own. With the sandbox enabled, it refuses to start a runner
// that cannot sandbox its steps; it never runs them unsandboxed instead.
// With step_user, it refuses to start unless it can start steps as that user.
func NewLocal(runnerConfig config.Runner) (*Local, error) {
	local := &Local{config: runnerConfig, getenv: os.Getenv}
	for _, name := range runnerConfig.Env {
		if local.getenv(name) == "" {
			return nil, fmt.Errorf("env: %s is not set; export %s, remove it from env in runner.yaml, or set env: [] and login: true in runner.yaml to use the logins on this machine", name, name)
		}
	}
	if runnerConfig.StepUser != "" {
		var err error
		if local.stepUser, err = lookupStepUser(runnerConfig.StepUser); err != nil {
			return nil, err
		}
		// The step user can pass through to its own run, but cannot list
		// the others.
		work := filepath.Join(runnerConfig.DataDirectory, "work")
		for _, directory := range []string{runnerConfig.DataDirectory, work} {
			if err := os.MkdirAll(directory, 0o711); err != nil {
				return nil, fmt.Errorf("step_user: %w", err)
			}
			if err := os.Chmod(directory, 0o711); err != nil {
				return nil, fmt.Errorf("step_user: %w", err)
			}
		}
		// Every step starts in its run, so a user that cannot reach the
		// runs would fail every one of them.
		probe := exec.Command("sh", "-c", ":")
		probe.Dir = work
		probe.SysProcAttr = &syscall.SysProcAttr{Credential: local.stepUser}
		if err := probe.Run(); err != nil {
			return nil, fmt.Errorf("step_user: %s cannot reach %s (%w); let it pass through every directory above it", runnerConfig.StepUser, work, err)
		}
	}
	if runnerConfig.Sandbox.Enabled {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("sandbox: find user home directory: %w", err)
		}
		local.sandbox, err = sandbox.New(sandbox.Options{
			Read:    runnerConfig.Sandbox.Read,
			Write:   runnerConfig.Sandbox.Write,
			Home:    home,
			Protect: []string{runnerConfig.TokenFile, runnerConfig.DataDirectory},
			User:    local.stepUser,
		})
		if err != nil {
			return nil, err
		}
	}
	return local, nil
}

// lookupStepUser finds the user steps start as. Only root can start a
// process as another user. From root, the kernel clears every capability, so
// steps keep none. A runner that holds ambient capabilities without being
// root would pass them on, so it is refused.
func lookupStepUser(name string) (*syscall.Credential, error) {
	account, err := user.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("step_user: %w", err)
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("step_user: %s has UID %q: %w", name, account.Uid, err)
	}
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("step_user: %s has GID %q: %w", name, account.Gid, err)
	}
	if uid == 0 {
		return nil, fmt.Errorf("step_user: %s is root; name a user without privileges", name)
	}
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("step_user: the runner must run as root to start steps as %s", name)
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}, nil
}

func (l *Local) environment(names []string) []string {
	environment := []string{}
	for _, name := range names {
		if value := l.getenv(name); value != "" {
			environment = append(environment, name+"="+value)
		}
	}
	return environment
}

func (l *Local) workspaceOptions(request runnerv1.RunRequest, root string) (runner.WorkspaceOptions, error) {
	token, err := runner.RunToken(request, l.getenv("GH_TOKEN"))
	if err != nil {
		return runner.WorkspaceOptions{}, err
	}
	options := runner.WorkspaceOptions{Request: request, Root: root, GitHubToken: token, Home: filepath.Join(root, "home"), Jidoka: l.Jidoka}
	options.Environment = append(l.environment(environmentAllowlist), l.environment(l.config.Env)...)
	// The variables runner.yaml passes on hold the steps' credentials.
	options.SecretNames = l.config.Env
	if !l.config.Login.Enabled {
		return options, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return options, fmt.Errorf("find user home directory: %w", err)
	}
	if l.config.Sandbox.Enabled {
		// The sandbox hides the real home, so the run's private home is seeded
		// with the logins instead.
		options.Seed = &runner.HomeSeed{From: home, Copy: l.config.Login.Copy}
		return options, nil
	}
	// Without the sandbox a step runs as this user and can read the whole home
	// anyway, so it gets the real one, and the identity a tool needs to find
	// its login.
	options.Home = home
	options.Environment = append(options.Environment, l.environment(loginAllowlist)...)
	return options, nil
}

// Execute prepares an empty workspace, runs the steps and removes the
// workspace and private home, including anything a step wrote there.
func (l *Local) Execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	failure := func(err error) runner.RunResult {
		state := runner.StateFailed
		if ctx.Err() != nil {
			state = runner.StateCancelled
		}
		return runner.RunResult{State: state, Error: err.Error()}
	}
	if !runnerv1.ValidRunID(request.RunID) {
		return failure(fmt.Errorf("invalid run ID %q", request.RunID))
	}
	root := filepath.Join(l.config.DataDirectory, "work", request.RunID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return failure(err)
	}
	defer os.RemoveAll(root)
	options, err := l.workspaceOptions(request, root)
	if err != nil {
		return failure(err)
	}
	workspace, err := runner.PrepareWorkspace(options)
	if err != nil {
		return failure(err)
	}
	if l.sandbox != nil {
		policy, environment, err := l.sandbox.Prepare(root, workspace.ReadOnly, workspace.Environment)
		if err != nil {
			return failure(err)
		}
		workspace.Sandbox, workspace.Environment = policy, environment
	}
	// Steps that run as another user own their run, and nothing else.
	if err := runner.Chown(root, l.stepUser); err != nil {
		return failure(err)
	}
	workspace.User = l.stepUser
	if request.ForgeToken != "" {
		workspace.RefreshToken = l.refreshToken(request.RunID)
	}
	return runner.RunSteps(ctx, request, workspace, l.config.DataDirectory)
}

// refreshToken asks the control plane for a new forge token for the run.
func (l *Local) refreshToken(runID string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		token, err := l.config.Token()
		if err != nil {
			return "", err
		}
		return sdk.RefreshToken(ctx, l.config.ControlPlane, token, runID)
	}
}
