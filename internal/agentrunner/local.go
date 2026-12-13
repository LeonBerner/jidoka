package agentrunner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	// shared is the seat every run takes when steps run as the runner's own
	// user.
	shared seat
	// seats holds a seat for each step user, when runner.yaml names them. A
	// run takes one and gives it back when it ends.
	seats chan seat
}

// A seat is what a run's steps run with: the OS user they start as and the
// sandbox that confines them. A nil user is the runner's own, and a nil
// sandbox runs steps unsandboxed.
type seat struct {
	user    *syscall.Credential
	sandbox *sandbox.Sandbox
}

// clear kills every process of the seat's user and returns once none is left.
func (s seat) clear() error {
	if s.user == nil {
		return nil
	}
	return killProcessesOf(s.user)
}

// NewLocal checks that every variable this runner passes to steps is set.
// GH_TOKEN is optional: a control plane with a GitHub App sends each run a
// token of its own. With the sandbox enabled, it refuses to start a runner
// that cannot sandbox its steps; it never runs them unsandboxed instead.
// With step_users, it refuses to start unless it can start steps as each of
// them, and each slot has a user of its own.
func NewLocal(runnerConfig config.Runner) (*Local, error) {
	local := &Local{config: runnerConfig, getenv: os.Getenv}
	for _, name := range runnerConfig.Env {
		if local.getenv(name) == "" {
			return nil, fmt.Errorf("env: %s is not set; export %s, remove it from env in runner.yaml, or set env: [] and login: true in runner.yaml to use the logins on this machine", name, name)
		}
	}
	users, err := lookupStepUsers(runnerConfig.StepUsers, runnerConfig.Slots)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		if local.shared.sandbox, err = local.newSandbox(nil); err != nil {
			return nil, err
		}
		return local, nil
	}
	// A step user can pass through to its own run, but cannot list the
	// others.
	work := filepath.Join(runnerConfig.DataDirectory, "work")
	for _, directory := range []string{runnerConfig.DataDirectory, work} {
		if err := os.MkdirAll(directory, 0o711); err != nil {
			return nil, fmt.Errorf("step_users: %w", err)
		}
		if err := os.Chmod(directory, 0o711); err != nil {
			return nil, fmt.Errorf("step_users: %w", err)
		}
	}
	local.seats = make(chan seat, len(users))
	for index, user := range users {
		// Every step starts in its run, so a user that cannot reach the
		// runs would fail every one of them.
		probe := exec.Command("sh", "-c", ":")
		probe.Dir = work
		probe.Env = []string{}
		probe.SysProcAttr = &syscall.SysProcAttr{Credential: user}
		if err := probe.Run(); err != nil {
			return nil, fmt.Errorf("step_users: %s cannot reach %s (%w); let it pass through every directory above it", runnerConfig.StepUsers[index], work, err)
		}
		confine, err := local.newSandbox(user)
		if err != nil {
			return nil, err
		}
		local.seats <- seat{user: user, sandbox: confine}
	}
	return local, nil
}

// newSandbox makes the sandbox for steps that run as user, or nil when
// runner.yaml leaves the sandbox off.
func (l *Local) newSandbox(user *syscall.Credential) (*sandbox.Sandbox, error) {
	if !l.config.Sandbox.Enabled {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("sandbox: find user home directory: %w", err)
	}
	return sandbox.New(sandbox.Options{
		Read:    l.config.Sandbox.Read,
		Write:   l.config.Sandbox.Write,
		Home:    home,
		Protect: []string{l.config.TokenFile, l.config.DataDirectory},
		User:    user,
	})
}

// lookupStepUsers finds the users steps start as: at least one for each slot,
// each with a UID of its own. Only root can start a process as another user.
// From root, the kernel clears every capability, so steps keep none. A runner
// that holds ambient capabilities without being root would pass them on, so
// it is refused.
func lookupStepUsers(names []string, slots int) ([]*syscall.Credential, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if len(names) < slots {
		return nil, fmt.Errorf("step_users: each of the %d slots needs a user of its own, and step_users names %d", slots, len(names))
	}
	users := make([]*syscall.Credential, 0, len(names))
	named := map[uint32]string{}
	for _, name := range names {
		account, err := user.Lookup(name)
		if err != nil {
			return nil, fmt.Errorf("step_users: %w", err)
		}
		uid, err := strconv.ParseUint(account.Uid, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("step_users: %s has UID %q: %w", name, account.Uid, err)
		}
		gid, err := strconv.ParseUint(account.Gid, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("step_users: %s has GID %q: %w", name, account.Gid, err)
		}
		if uid == 0 {
			return nil, fmt.Errorf("step_users: %s is root; name a user without privileges", name)
		}
		if other, taken := named[uint32(uid)]; taken {
			return nil, fmt.Errorf("step_users: %s and %s are both UID %d; each slot needs a user of its own", other, name, uid)
		}
		named[uint32(uid)] = name
		users = append(users, &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}})
	}
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("step_users: the runner must run as root to start steps as %s", strings.Join(names, ", "))
	}
	return users, nil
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
	options.Home, options.SharedHome = home, true
	options.Environment = append(options.Environment, l.environment(loginAllowlist)...)
	return options, nil
}

// Execute takes a seat, prepares an empty workspace, runs the steps and
// removes the workspace and private home, including anything a step wrote
// there. With step users, no process of the seat's user is left when the
// steps start or once the run ends.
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
	held, err := l.take(ctx)
	if err != nil {
		return failure(err)
	}
	defer l.giveBack(held)
	// A crashed runner can have left a process of this user behind, or the
	// last run one that outlived its clear.
	if err := held.clear(); err != nil {
		return failure(fmt.Errorf("step_users: %w", err))
	}
	root := filepath.Join(l.config.DataDirectory, "work", request.RunID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return failure(err)
	}
	defer func() {
		// Killed first, a process the run left behind cannot write into the
		// run's directory after it is removed. One that survives fails the
		// next run's clear instead.
		_ = held.clear()
		os.RemoveAll(root)
	}()
	options, err := l.workspaceOptions(request, root)
	if err != nil {
		return failure(err)
	}
	workspace, err := runner.PrepareWorkspace(options)
	if err != nil {
		return failure(err)
	}
	if held.sandbox != nil {
		policy, environment, err := held.sandbox.Prepare(root, workspace.ReadOnly, workspace.Environment)
		if err != nil {
			return failure(err)
		}
		workspace.Sandbox, workspace.Environment = policy, environment
	} else if held.user != nil {
		// Every step user can read /tmp, so a run keeps its temporary files
		// in its own directory, as the sandbox does.
		temporary := filepath.Join(root, "tmp")
		if err := os.Mkdir(temporary, 0o700); err != nil {
			return failure(err)
		}
		workspace.Environment = append(slices.DeleteFunc(slices.Clone(workspace.Environment), func(variable string) bool {
			return strings.HasPrefix(variable, "TMPDIR=") || strings.HasPrefix(variable, "CLAUDE_CODE_TMPDIR=")
		}), "TMPDIR="+temporary, "CLAUDE_CODE_TMPDIR="+temporary)
	}
	// Steps that run as another user own their run, and nothing else.
	if err := runner.Chown(root, held.user); err != nil {
		return failure(err)
	}
	workspace.User = held.user
	if request.ForgeToken != "" {
		workspace.RefreshToken = l.refreshToken(request.RunID)
	}
	return runner.RunSteps(ctx, request, workspace, l.config.DataDirectory)
}

// take returns a seat that no running run holds. The runner SDK runs at most
// one run per slot, and NewLocal refuses fewer step users than slots, so a
// run finds one free.
func (l *Local) take(ctx context.Context) (seat, error) {
	if l.seats == nil {
		return l.shared, nil
	}
	select {
	case held := <-l.seats:
		return held, nil
	case <-ctx.Done():
		return seat{}, ctx.Err()
	}
}

func (l *Local) giveBack(held seat) {
	if l.seats != nil {
		l.seats <- held
	}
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
