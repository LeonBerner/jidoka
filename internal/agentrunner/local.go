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

	"github.com/LeonBerner/tsune/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/egress"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/sandbox"
)

var environmentAllowlist = []string{"PATH", "LANG", "TMPDIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "PLAYWRIGHT_BROWSERS_PATH"}

var loginAllowlist = []string{"USER", "LOGNAME"}

type Local struct {
	// Tsune is the program steps run as tsune. Empty is this process's
	// own executable.
	Tsune       string
	config      Settings
	getenv      func(string) string
	shared      seat
	seats       chan seat
	users       []*syscall.Credential
	warm        *runner.WarmStore
	credentials *runner.Credentials
}

// A nil user is the runner's own, and a nil sandbox runs steps unsandboxed.
type seat struct {
	user    *syscall.Credential
	sandbox *sandbox.Sandbox
}

func (s seat) clear() error {
	if s.user == nil {
		return nil
	}
	return killProcessesOf(s.user)
}

// With the sandbox enabled, NewLocal refuses to start a runner that cannot
// sandbox its steps. It never runs them unsandboxed instead.
func NewLocal(runnerConfig Settings, log io.Writer) (*Local, error) {
	if !runnerConfig.Local() {
		return nil, fmt.Errorf("a local runner runs its steps on this host, and these settings are for a runner of the kind %s", runnerConfig.Kind())
	}
	runnerConfig, err := runnerConfig.completeSteps("")
	if err != nil {
		return nil, err
	}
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
	newSandbox := func(*syscall.Credential) (*sandbox.Sandbox, error) { return nil, nil }
	if runnerConfig.Sandbox.Enabled {
		options, err := local.sandboxOptions()
		if err != nil {
			return nil, err
		}
		for _, path := range runnerConfig.Login.Copy {
			if conflict := options.Conflict(filepath.Join(options.Home, path)); conflict != "" {
				return nil, fmt.Errorf("login.copy: %s. Name another path", conflict)
			}
		}
		warnAboutClosedPaths(log, options)
		// Seatbelt opens the folder of a run only by its usual name.
		if runnerConfig.DataDirectory, _, err = sandbox.Follow(runnerConfig.DataDirectory); err != nil {
			return nil, fmt.Errorf("data_directory: %w", err)
		}
		local.config = runnerConfig
		newSandbox = func(user *syscall.Credential) (*sandbox.Sandbox, error) {
			options.User = user
			return sandbox.New(options)
		}
	}
	if runnerConfig.WarmWorkspaces {
		if local.warm, err = runner.OpenWarmStore(runnerConfig.DataDirectory, "local", local.environment(environmentAllowlist)); err != nil {
			return nil, err
		}
	}
	if len(users) == 0 {
		if local.shared.sandbox, err = newSandbox(nil); err != nil {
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
			return nil, fmt.Errorf("step_users: %s cannot reach %s (%w); set data_directory in runner.yaml to a folder that each step user can pass through, such as /var/lib/tsune-runner", runnerConfig.StepUsers[index], work, err)
		}
		confine, err := newSandbox(user)
		if err != nil {
			return nil, err
		}
		local.seats <- seat{user: user, sandbox: confine}
	}
	return local, local.serveCredentials(log)
}

// A step without the sandbox reaches whatever the proxy does, so the proxy
// refuses no address, and loopback hosts need no way around it.
func (l *Local) serveCredentials(log io.Writer) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("serve the egress proxy: %w", err)
	}
	l.credentials, err = runner.ServeCredentials(l.config.Credentials, l.proxyOptions(log), listener, listener.Addr().String(), "", l.config.Sandbox.Enabled)
	if err != nil {
		_ = listener.Close()
	}
	return err
}

// A sandboxed step still has a direct way out, so this keeps only the tools that
// use the proxy away from private addresses.
func (l *Local) proxyOptions(log io.Writer) egress.Options {
	if !l.config.Sandbox.Enabled {
		return egress.Options{Log: log}
	}
	return egress.Options{Log: log, PublicOnly: true, Reach: l.config.Sandbox.Reach, ReachSetting: reachSetting, ControlPlane: l.config.controlPlaneAddress()}
}

// No run may be open when Close is called.
func (l *Local) Close() { l.credentials.Close() }

// From root, the kernel clears every capability, so steps keep none. A runner
// that holds ambient capabilities without being root would pass them on, so it
// is refused.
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

func (l *Local) WarmStore() *runner.WarmStore { return l.warm }

func (l *Local) KeepsWarmWorkspaces() bool { return l.warm != nil }

func (l *Local) environment(names []string) []string { return environmentOf(l.getenv, names) }

func environmentOf(getenv func(string) string, names []string) []string {
	environment := []string{}
	for _, name := range names {
		if value := getenv(name); value != "" {
			environment = append(environment, name+"="+value)
		}
	}
	return environment
}

func (l *Local) openCredentials(request runnerv1.RunRequest) (*runner.RunCredentials, error) {
	tokens, err := runner.RunTokens(request, l.getenv)
	if err != nil {
		return nil, err
	}
	return l.credentials.Open(request, tokens)
}

func (l *Local) workspaceOptions(request runnerv1.RunRequest, root string, credentials *runner.RunCredentials) (runner.WorkspaceOptions, error) {
	options := runner.WorkspaceOptions{Request: request, Root: root, GitHubToken: credentials.Token, AgentToken: credentials.Agent, ReadTokens: credentials.Read, Access: &credentials.Access, Home: filepath.Join(root, "home"), Tsune: l.Tsune}
	options.Environment = slices.Concat(l.environment(environmentAllowlist), l.environment(l.config.Env), credentials.Environment)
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
	// anyway. So it gets the real one, and the identity a tool needs to find
	// its login.
	options.Home, options.SharedHome = home, true
	options.Environment = append(options.Environment, l.environment(loginAllowlist)...)
	return options, nil
}

func (l *Local) Execute(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
	if !runnerv1.ValidRunID(request.RunID) {
		return runner.Ended(ctx, fmt.Errorf("invalid run ID %q", request.RunID))
	}
	held, err := l.take(ctx)
	if err != nil {
		return runner.Ended(ctx, err)
	}
	defer l.giveBack(held)
	// A crashed runner can leave a process of this user behind, or the
	// last run one that outlived its clear.
	if err := held.clear(); err != nil {
		return runner.Ended(ctx, fmt.Errorf("step_users: %w", err))
	}
	// The run's directory in runs/ comes first, so a runner that dies from
	// here on finds the run when it starts again (RecoverLost).
	owners, err := runner.NewOwnerRecord(l.config.DataDirectory, request.RunID)
	if err != nil {
		return runner.Ended(ctx, err)
	}
	root := l.workDirectory(request.RunID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return runner.Ended(ctx, err)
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
		return runner.Ended(ctx, err)
	}
	defer credentials.Close()
	options, err := l.workspaceOptions(request, root, credentials)
	if err != nil {
		return runner.Ended(ctx, err)
	}
	warm := l.warm.Start(ctx, request, root, runner.WarmBuild{
		Token:   credentials.Token,
		Access:  &credentials.Access,
		Secrets: append(values(l.environment(l.config.Env)), credentials.Secrets()...),
		User:    held.user,
		Setup: func(ctx context.Context, root string, setup runnerv1.RunRequest) runnerv1.Completion {
			return l.setup(ctx, held, owners, root, setup)
		},
	})
	workspace, err := runner.PrepareWorkspace(options)
	if err != nil {
		return runner.Ended(ctx, err)
	}
	if err := confine(held, root, &workspace); err != nil {
		return runner.Ended(ctx, err)
	}
	if err := runner.Chown(root, held.user); err != nil {
		return runner.Ended(ctx, err)
	}
	// The control plane knows nothing of the run of a check, and a test may have
	// no control plane.
	if l.config.ControlPlane != "" && request.JobID != checkJob {
		refresh := refreshToken(l.config)
		workspace.RefreshToken = func(ctx context.Context) error {
			return mayStartStep(ctx, refreshRetries, func(ctx context.Context) error {
				return credentials.Refresh(ctx, func(ctx context.Context) (runnerv1.RefreshedToken, error) { return refresh(ctx, request.RunID) })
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

// The setup gets none of the run's secrets, nothing of env and no login.
func (l *Local) setup(ctx context.Context, held seat, owners *runner.OwnerRecord, root string, setup runnerv1.RunRequest) runnerv1.Completion {
	defer func() { _ = held.clear() }()
	credentials := l.credentials.OpenWithout()
	defer credentials.Close()
	workspace, err := runner.PrepareWorkspace(runner.WorkspaceOptions{
		Request:     setup,
		Access:      &credentials.Access,
		Root:        root,
		Environment: l.environment(environmentAllowlist),
		Home:        filepath.Join(root, "home"),
		Tsune:       l.Tsune,
	})
	if err != nil {
		return runner.Ended(ctx, err)
	}
	if err := confine(held, root, &workspace); err != nil {
		return runner.Ended(ctx, err)
	}
	// The setup's user owns what root holds, never root itself.
	entries, err := os.ReadDir(root)
	if err != nil {
		return runner.Ended(ctx, err)
	}
	for _, entry := range entries {
		if err := runner.Chown(filepath.Join(root, entry.Name()), held.user); err != nil {
			return runner.Ended(ctx, err)
		}
	}
	workspace.Owners = owners
	return runner.RunSteps(ctx, setup, workspace, root)
}

// A step user without the sandbox keeps its temporary files in root, since every
// step user can read /tmp.
func confine(held seat, root string, workspace *runner.Workspace) error {
	workspace.User = held.user
	if held.sandbox != nil {
		policy, environment, err := held.sandbox.Prepare(root, workspace.ReadOnly, workspace.Environment)
		if err != nil {
			return err
		}
		workspace.Sandbox, workspace.Environment = policy, environment
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		workspace.Protect = func(paths []string) runner.Sandbox { return policy.Protecting(root, paths) }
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

func values(environment []string) []string {
	found := make([]string, 0, len(environment))
	for _, entry := range environment {
		_, value, _ := strings.Cut(entry, "=")
		found = append(found, value)
	}
	return found
}

// The runner SDK runs at most one run per slot. NewLocal refuses fewer step
// users than slots, so a run always finds a free seat.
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

// Any step may push, so a step that gets no answer does not start.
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

func refreshToken(runnerConfig Settings) func(ctx context.Context, runID string) (runnerv1.RefreshedToken, error) {
	return func(ctx context.Context, runID string) (runnerv1.RefreshedToken, error) {
		token, err := runnerConfig.Token()
		if err != nil {
			return runnerv1.RefreshedToken{}, err
		}
		return sdk.RefreshToken(ctx, runnerConfig.ControlPlane, token, runID)
	}
}
