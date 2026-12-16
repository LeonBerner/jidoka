package agentrunner

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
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
	// users are the OS users a step can have run as: the runner's own, which
	// is nil, and each step user.
	users []*syscall.Credential
	// warm keeps the warm workspaces, when runner.yaml asks for them.
	warm *runner.WarmStore
	// credentials keeps the runner's credentials out of its steps.
	credentials *runner.Credentials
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

// NewLocal checks that every variable this runner passes to steps is set, and
// that it can read every credential it keeps from them.
// GH_TOKEN is optional: a control plane with a GitHub App sends each run a
// token of its own. With the sandbox enabled, it refuses to start a runner
// that cannot sandbox its steps; it never runs them unsandboxed instead.
// With step_users, it refuses to start unless it can start steps as each of
// them, and each slot has a user of its own. log is where its egress proxy
// says what it refused. Close stops the proxy.
func NewLocal(runnerConfig config.Runner, log io.Writer) (*Local, error) {
	local := &Local{config: runnerConfig, getenv: os.Getenv}
	for _, name := range runnerConfig.Env {
		if local.getenv(name) == "" {
			return nil, fmt.Errorf("env: %s is not set; export %s, remove it from env in runner.yaml, or set env: [] and login: true in runner.yaml to use the logins on this machine", name, name)
		}
	}
	if err := runnerConfig.CheckCredentials(); err != nil {
		return nil, err
	}
	users, err := lookupStepUsers(runnerConfig.StepUsers, runnerConfig.Slots)
	if err != nil {
		return nil, err
	}
	local.users = append(local.users, nil)
	local.users = append(local.users, users...)
	if runnerConfig.WarmWorkspaces {
		if local.warm, err = runner.OpenWarmStore(runnerConfig.DataDirectory, "local", local.environment(environmentAllowlist)); err != nil {
			return nil, err
		}
	}
	if len(users) == 0 {
		if local.shared.sandbox, err = local.newSandbox(nil); err != nil {
			return nil, err
		}
		return local, local.serveCredentials(log)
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
	return local, local.serveCredentials(log)
}

// serveCredentials serves the egress proxy to this machine alone. A step here
// reaches whatever the proxy does, so the proxy refuses no address, and
// loopback hosts need no way around it.
func (l *Local) serveCredentials(log io.Writer) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("serve the egress proxy: %w", err)
	}
	l.credentials, err = runner.ServeCredentials(l.config.Credentials, egress.Options{Log: log}, listener, listener.Addr().String(), "")
	if err != nil {
		_ = listener.Close()
	}
	return err
}

// Close stops the egress proxy. No run may be going.
func (l *Local) Close() { l.credentials.Close() }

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
	protect := []string{l.config.TokenFile, l.config.DataDirectory}
	for _, credential := range l.config.Credentials {
		if credential.File != "" {
			protect = append(protect, credential.File)
		}
	}
	return sandbox.New(sandbox.Options{
		Read:    l.config.Sandbox.Read,
		Write:   l.config.Sandbox.Write,
		Home:    home,
		Protect: protect,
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

// WarmStore is where the runner keeps its warm workspaces, or nil when it
// keeps none.
func (l *Local) WarmStore() *runner.WarmStore { return l.warm }

// KeepsWarmWorkspaces reports whether the runner starts runs from warm
// workspaces.
func (l *Local) KeepsWarmWorkspaces() bool { return l.warm != nil }

func (l *Local) environment(names []string) []string { return environmentOf(l.getenv, names) }

// environmentOf is the variables names that getenv has set.
func environmentOf(getenv func(string) string, names []string) []string {
	environment := []string{}
	for _, name := range names {
		if value := getenv(name); value != "" {
			environment = append(environment, name+"="+value)
		}
	}
	return environment
}

// openCredentials gives a run placeholders for its forge token and for the
// credentials in runner.yaml.
func (l *Local) openCredentials(request runnerv1.RunRequest) (*runner.RunCredentials, error) {
	token, err := runner.RunToken(request, l.getenv("GH_TOKEN"))
	if err != nil {
		return nil, err
	}
	return l.credentials.Open(request, token)
}

func (l *Local) workspaceOptions(request runnerv1.RunRequest, root string, credentials *runner.RunCredentials) (runner.WorkspaceOptions, error) {
	options := runner.WorkspaceOptions{Request: request, Root: root, GitHubToken: credentials.Token, Access: &credentials.Access, Home: filepath.Join(root, "home"), Jidoka: l.Jidoka}
	options.Environment = slices.Concat(l.environment(environmentAllowlist), l.environment(l.config.Env), credentials.Environment)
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
	// The run's directory in runs/ comes first, so a runner that dies from
	// here on finds the run when it starts again (RecoverLost).
	owners, err := runner.NewOwnerRecord(l.config.DataDirectory, request.RunID)
	if err != nil {
		return failure(err)
	}
	root := l.workDirectory(request.RunID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return failure(err)
	}
	defer func() {
		// Killed first, a process the run left behind cannot write into the
		// run's directory after it is removed. One that survives fails the
		// next run's clear instead.
		_ = held.clear()
		_ = runner.RemoveAll(root)
	}()
	credentials, err := l.openCredentials(request)
	if err != nil {
		return failure(err)
	}
	defer credentials.Close()
	options, err := l.workspaceOptions(request, root, credentials)
	if err != nil {
		return failure(err)
	}
	warm := l.warm.Start(ctx, request, root, runner.WarmBuild{
		Token:   credentials.Token,
		Access:  &credentials.Access,
		Secrets: append(values(l.environment(l.config.Env)), credentials.Secrets()...),
		User:    held.user,
		Setup: func(ctx context.Context, root string, setup runnerv1.RunRequest) runner.RunResult {
			return l.setup(ctx, held, owners, root, setup)
		},
	})
	workspace, err := runner.PrepareWorkspace(options)
	if err != nil {
		return failure(err)
	}
	if err := confine(held, root, &workspace); err != nil {
		return failure(err)
	}
	// Steps that run as another user own their run, and nothing else.
	if err := runner.Chown(root, held.user); err != nil {
		return failure(err)
	}
	// The control plane knows nothing of the run of a check, and a test may have
	// no control plane.
	if l.config.ControlPlane != "" && request.JobID != checkJob {
		refresh := refreshToken(l.config)
		workspace.RefreshToken = func(ctx context.Context) error {
			return mayStartStep(ctx, refreshRetries, func(ctx context.Context) error {
				return credentials.Refresh(ctx, func(ctx context.Context) (string, error) { return refresh(ctx, request.RunID) })
			})
		}
	}
	workspace.Secrets = credentials.Secrets
	workspace.Owners = owners
	workspace.Warm = warm.Line()
	result := runner.RunSteps(ctx, request, workspace, l.config.DataDirectory)
	result.Warm = warm.Outcome
	return result
}

// setup runs a warm workspace's setup in root as held runs a run's steps: in
// its sandbox and as its user, with none of the run's secrets, nothing of
// env and no login. No process of the seat's user outlives it. Its processes
// are the run's, so owners records them with the run's own.
func (l *Local) setup(ctx context.Context, held seat, owners *runner.OwnerRecord, root string, setup runnerv1.RunRequest) runner.RunResult {
	defer func() { _ = held.clear() }()
	failure := func(err error) runner.RunResult {
		return runner.RunResult{State: runner.StateFailed, Error: err.Error()}
	}
	credentials := l.credentials.OpenWithout()
	defer credentials.Close()
	workspace, err := runner.PrepareWorkspace(runner.WorkspaceOptions{
		Request:     setup,
		Access:      &credentials.Access,
		Root:        root,
		Environment: l.environment(environmentAllowlist),
		Home:        filepath.Join(root, "home"),
		Jidoka:      l.Jidoka,
	})
	if err != nil {
		return failure(err)
	}
	if err := confine(held, root, &workspace); err != nil {
		return failure(err)
	}
	// The setup's user owns what root holds, never root itself.
	entries, err := os.ReadDir(root)
	if err != nil {
		return failure(err)
	}
	for _, entry := range entries {
		if err := runner.Chown(filepath.Join(root, entry.Name()), held.user); err != nil {
			return failure(err)
		}
	}
	workspace.Owners = owners
	return runner.RunSteps(ctx, setup, workspace, root)
}

// confine gives workspace's steps held's user and sandbox. A step user
// without the sandbox keeps its temporary files in root, as the sandbox
// does, since every step user can read /tmp.
func confine(held seat, root string, workspace *runner.Workspace) error {
	workspace.User = held.user
	if held.sandbox != nil {
		policy, environment, err := held.sandbox.Prepare(root, workspace.ReadOnly, workspace.Environment)
		if err != nil {
			return err
		}
		workspace.Sandbox, workspace.Environment = policy, environment
		return nil
	}
	if held.user == nil {
		return nil
	}
	temporary := filepath.Join(root, "tmp")
	if err := os.Mkdir(temporary, 0o700); err != nil {
		return err
	}
	workspace.Environment = append(slices.DeleteFunc(slices.Clone(workspace.Environment), func(variable string) bool {
		return strings.HasPrefix(variable, "TMPDIR=") || strings.HasPrefix(variable, "CLAUDE_CODE_TMPDIR=")
	}), "TMPDIR="+temporary, "CLAUDE_CODE_TMPDIR="+temporary)
	return nil
}

// values are the values of an environment's variables.
func values(environment []string) []string {
	found := make([]string, 0, len(environment))
	for _, entry := range environment {
		_, value, _ := strings.Cut(entry, "=")
		found = append(found, value)
	}
	return found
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

// refreshRetries are the waits before asking again for a step's token, two
// minutes in all, which a restart of the control plane is well within.
var refreshRetries = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 42 * time.Second}

// mayStartStep asks for a step's token, and with it whether the step may start.
// The control plane refuses for good when whoever the job acts for may no longer
// write to the repository or the run has ended. Any step may push, so one it gives
// no answer for does not start either. A control plane with no token to give has
// let the step start.
func mayStartStep(ctx context.Context, waits []time.Duration, ask func(context.Context) error) error {
	for attempt := 0; ; attempt++ {
		err := ask(ctx)
		switch connect.CodeOf(err) {
		case connect.CodeNotFound:
			return nil
		case connect.CodePermissionDenied, connect.CodeFailedPrecondition, connect.CodeUnauthenticated:
			return fmt.Errorf("the control plane did not let this step start: %w", err)
		}
		if err == nil {
			return nil
		}
		if attempt == len(waits) {
			return fmt.Errorf("the control plane did not say whether this step may start: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waits[attempt]):
		}
	}
}

// refreshToken asks the control plane for a new forge token for a run.
func refreshToken(runnerConfig config.Runner) func(ctx context.Context, runID string) (string, error) {
	return func(ctx context.Context, runID string) (string, error) {
		token, err := runnerConfig.Token()
		if err != nil {
			return "", err
		}
		return sdk.RefreshToken(ctx, runnerConfig.ControlPlane, token, runID)
	}
}
