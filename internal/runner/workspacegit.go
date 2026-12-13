package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
)

// workspaceGit runs git on the host against a run's workspace. Steps can write
// anything into the workspace's .git, so a setting there must never make the
// runner start a program: every command turns off hooks, fsmonitor, filters,
// diff and merge drivers, credential helpers, pagers, signing and transports
// that run commands. It is the only way runner code runs git; see
// TestOnlyWorkspaceGitRunsGit. With a sandbox, git runs inside it as the
// steps do, so whatever these settings miss stays confined. Git runs as the
// steps' user too, so it trusts the repository a step made and owns what it
// writes there.
type workspaceGit struct {
	dir     string
	env     []string
	sandbox Sandbox
	user    *syscall.Credential
}

// staticGitOverrides turn off every program git would run from a setting
// whose name is fixed.
var staticGitOverrides = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
	{"core.pager", "cat"},
	{"core.askPass", ""},
	{"credential.helper", ""},
	{"diff.external", ""},
	{"commit.gpgSign", "false"},
	{"log.showSignature", "false"},
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
	// A submodule is a repository with config of its own, which the named
	// overrides below never read, so git must not look inside one.
	{"submodule.recurse", "false"},
	{"fetch.recurseSubmodules", "false"},
	{"diff.ignoreSubmodules", "all"},
	{"status.submoduleSummary", "false"},
	{"core.alternateRefsCommand", ""},
	// ext:: runs a command, and ssh and git:// run core.sshCommand and
	// core.gitProxy. Only transports that run nothing from config are allowed.
	{"protocol.allow", "never"},
	{"protocol.file.allow", "always"},
	{"protocol.http.allow", "always"},
	{"protocol.https.allow", "always"},
}

// openWorkspaceGit prepares git for the workspace's directory. It reads the
// names of the repository's settings, which runs nothing, to turn off the
// drivers, hooks and helpers the repository defines under names of its own.
func openWorkspaceGit(ctx context.Context, workspace Workspace) workspaceGit {
	base := checkpointGitEnv(workspace.Environment)
	git := workspaceGit{dir: workspace.Directory, env: workspaceGitEnv(base, staticGitOverrides), sandbox: workspace.Sandbox, user: workspace.User}
	names, err := git.output(ctx, "config", "--null", "--name-only", "--list")
	if err != nil {
		return git
	}
	git.env = workspaceGitEnv(base, append(slices.Clone(staticGitOverrides), namedGitOverrides(strings.Split(names, "\x00"))...))
	return git
}

// namedGitOverrides turns off each program a repository names in a setting
// with a subsection, such as filter.<driver>.clean or hook.<name>.command.
// Git runs no empty command: it skips an empty filter and fails on an empty
// driver.
func namedGitOverrides(names []string) [][2]string {
	var overrides [][2]string
	seen := map[string]bool{}
	add := func(key, value string) {
		if !seen[key] {
			seen[key] = true
			overrides = append(overrides, [2]string{key, value})
		}
	}
	for _, name := range names {
		section, rest, ok := strings.Cut(name, ".")
		if !ok {
			continue
		}
		dot := strings.LastIndex(rest, ".")
		if dot < 0 {
			continue
		}
		prefix := section + "." + rest[:dot] + "."
		switch strings.ToLower(section) {
		case "filter":
			add(prefix+"clean", "")
			add(prefix+"smudge", "")
			add(prefix+"process", "")
			add(prefix+"required", "false")
		case "diff":
			add(prefix+"command", "")
			add(prefix+"textconv", "")
		case "merge":
			add(prefix+"driver", "")
		case "hook":
			add(prefix+"enabled", "false")
		case "credential":
			add(prefix+"helper", "")
		}
	}
	return overrides
}

// workspaceGitEnv is base with the overrides as command-line config, no
// system or global config, no prompt, and the runner's own PATH: the step's
// PATH starts with $JIDOKA_DIR/scripts, which a step can write.
func workspaceGitEnv(base []string, overrides [][2]string) []string {
	env := slices.DeleteFunc(slices.Clone(base), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "PATH", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_SYSTEM",
			"GIT_EXTERNAL_DIFF", "GIT_PAGER", "PAGER", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR",
			"GIT_SSH", "GIT_SSH_COMMAND", "GIT_PROXY_COMMAND", "GIT_ASKPASS", "SSH_ASKPASS",
			"GIT_TERMINAL_PROMPT", "GIT_ALLOW_PROTOCOL", "GIT_PROTOCOL_FROM_USER":
			return true
		}
		return isRepositoryGitEnvironment(name)
	})
	env = append(env,
		"PATH="+os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(overrides)),
	)
	for i, override := range overrides {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, override[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, override[1]))
	}
	return env
}

// tempDir is where git may keep scratch files: the steps' TMPDIR, which a
// sandbox lets git write, or the runner's own.
func (g workspaceGit) tempDir() string {
	for _, entry := range slices.Backward(g.env) {
		if value, ok := strings.CutPrefix(entry, "TMPDIR="); ok && value != "" {
			return value
		}
	}
	return os.TempDir()
}

// withEnv returns git with extra environment entries, such as GIT_INDEX_FILE.
func (g workspaceGit) withEnv(extra ...string) workspaceGit {
	g.env = append(slices.Clone(g.env), extra...)
	return g
}

// withForge returns git that also answers a credential request for https on
// repo's own host and path with the job's forge token, through forgeauth's
// helper, which reads it from JIDOKA_FORGE_TOKEN. Its settings come after
// every override, and the helper is the runner's own, never one the
// repository names. Only the fetch of a checkpoint's base uses it.
func (g workspaceGit) withForge(repo forge.RepoRef) (workspaceGit, error) {
	settings, err := forgeauth.GitSettings(repo)
	if err != nil {
		return g, err
	}
	count := -1
	env := slices.DeleteFunc(slices.Clone(g.env), func(entry string) bool {
		value, ok := strings.CutPrefix(entry, "GIT_CONFIG_COUNT=")
		if ok {
			count, err = strconv.Atoi(value)
		}
		return ok
	})
	if count < 0 || err != nil {
		return g, errors.New("git has no command-line config to add the forge's to")
	}
	env = append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", count+len(settings)))
	for i, setting := range settings {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count+i, setting[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", count+i, setting[1]))
	}
	g.env = env
	return g, nil
}

func (g workspaceGit) command(ctx context.Context, args ...string) *exec.Cmd {
	argv := append([]string{"git", "--no-pager"}, args...)
	if g.sandbox != nil {
		argv = g.sandbox.Wrap(argv)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = g.dir
	cmd.Env = g.env
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: g.user}
	return cmd
}

// output runs git and returns its trimmed stdout, or its stderr as the error.
func (g workspaceGit) output(ctx context.Context, args ...string) (string, error) {
	var stdout bytes.Buffer
	if err := g.runCommand(ctx, nil, &stdout, args...); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

// boundedBuffer keeps at most limit bytes and fails the write that passes it.
type boundedBuffer struct {
	limit    int
	buf      bytes.Buffer
	exceeded bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.exceeded || b.buf.Len()+len(p) > b.limit {
		b.exceeded = true
		return 0, errCheckpointTooLarge
	}
	return b.buf.Write(p)
}

// outputLimited runs git and returns its stdout, or errCheckpointTooLarge once
// stdout passes limit bytes.
func (g workspaceGit) outputLimited(ctx context.Context, limit int, args ...string) ([]byte, error) {
	stdout := &boundedBuffer{limit: limit}
	err := g.runCommand(ctx, nil, stdout, args...)
	if stdout.exceeded {
		return nil, errCheckpointTooLarge
	}
	if err != nil {
		return nil, err
	}
	return stdout.buf.Bytes(), nil
}

// run runs git with input on stdin.
func (g workspaceGit) run(ctx context.Context, input []byte, args ...string) error {
	return g.runCommand(ctx, input, nil, args...)
}

// exitCode runs git and returns its exit status. Only a failure to run git at
// all is an error.
func (g workspaceGit) exitCode(ctx context.Context, args ...string) (int, string, error) {
	var stdout, stderr bytes.Buffer
	cmd := g.command(ctx, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, strings.TrimSpace(stdout.String()), nil
	case errors.As(err, &exitErr) && exitErr.ExitCode() > 0:
		return exitErr.ExitCode(), strings.TrimSpace(stdout.String()), gitError(&stderr, err)
	default:
		return -1, "", gitError(&stderr, err)
	}
}

func (g workspaceGit) runCommand(ctx context.Context, input []byte, stdout io.Writer, args ...string) error {
	var stderr bytes.Buffer
	cmd := g.command(ctx, args...)
	if len(input) > 0 {
		cmd.Stdin = bytes.NewReader(input)
	}
	if stdout != nil {
		cmd.Stdout = stdout
	}
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return gitError(&stderr, err)
	}
	return nil
}

func gitError(stderr *bytes.Buffer, err error) error {
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return errors.New(msg)
	}
	return errors.New(err.Error())
}
