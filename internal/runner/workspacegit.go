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
// runner start a program. Every command turns off hooks, fsmonitor, filters,
// diff and merge drivers, credential helpers, pagers, signing and transports
// that run commands. It is the only way runner code runs git. See
// TestOnlyWorkspaceGitRunsGit.
//
// With a sandbox, git runs inside it as the steps do, so whatever these
// settings miss stays confined. Git runs as the steps' user too, so it trusts
// the repository a step made and owns what it writes there.
type workspaceGit struct {
	dir string
	env []string
	// config is the command-line config every command gets, in order: the
	// overrides first, then any setting that must win over them.
	config  [][2]string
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
// names of the repository's settings, which runs nothing. With them it turns
// off the drivers, hooks and helpers the repository defines under names of
// its own.
func openWorkspaceGit(ctx context.Context, workspace Workspace) workspaceGit {
	git := workspaceGit{dir: workspace.Directory, env: workspaceGitEnv(checkpointGitEnv(workspace.Environment)), config: staticGitOverrides, sandbox: workspace.Sandbox, user: workspace.User}
	names, err := git.output(ctx, "config", "--null", "--name-only", "--list")
	if err != nil {
		return git
	}
	git.config = slices.Concat(staticGitOverrides, namedGitOverrides(strings.Split(names, "\x00")))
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

// workspaceGitEnv is base with no system or global config, no prompt, and
// the runner's own PATH. The step's PATH starts with $JIDOKA_DIR/scripts,
// which a step can write.
func workspaceGitEnv(base []string) []string {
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
	)
	return env
}

// HardenedGitEnvironment is environment for a git in a step that must run no
// program the repository names. jidoka push is such a step: it holds the
// token that writes, and an agent may write the repository's .git before it
// runs. Hooks, fsmonitor, filters, drivers, helpers, pagers, signing and
// transports that run commands are off, as for the runner's own git. names
// are the names of the repository's settings, which git config --name-only
// --list gives without running anything. The step's own command-line config,
// such as the forge's credential helper, comes after the overrides, so it
// still applies.
func HardenedGitEnvironment(environment []string, names []string) []string {
	var own [][2]string
	values := map[string]string{}
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	if count, err := strconv.Atoi(values["GIT_CONFIG_COUNT"]); err == nil {
		for index := range count {
			key, found := values[fmt.Sprintf("GIT_CONFIG_KEY_%d", index)]
			if found {
				own = append(own, [2]string{key, values[fmt.Sprintf("GIT_CONFIG_VALUE_%d", index)]})
			}
		}
	}
	kept := slices.DeleteFunc(slices.Clone(environment), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "GIT_CONFIG_COUNT" || strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
	})
	return append(kept, configEnv(slices.Concat(staticGitOverrides, namedGitOverrides(names), own))...)
}

// configEnv is config as command-line config, which git reads after every
// file, so each setting wins over the repository's.
func configEnv(config [][2]string) []string {
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(config))}
	for i, setting := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, setting[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, setting[1]))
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

func (g workspaceGit) withEnv(extra ...string) workspaceGit {
	g.env = append(slices.Clone(g.env), extra...)
	return g
}

// withForge returns git with the forge's credential helper for repo after
// every override. So git sends the step's forge token over https to repo's
// own host and path and nowhere else. The helper is Jidoka's, never one the
// repository names, and it reads the token from JIDOKA_FORGE_TOKEN. Git runs
// a credential helper only when it talks to a remote.
func (g workspaceGit) withForge(repo forge.RepoRef) workspaceGit {
	g.config = slices.Concat(g.config, forgeauth.GitSettings(repo))
	return g
}

func (g workspaceGit) command(ctx context.Context, args ...string) *exec.Cmd {
	argv := append([]string{"git", "--no-pager"}, args...)
	if g.sandbox != nil {
		argv = g.sandbox.Wrap(argv)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = g.dir
	cmd.Env = slices.Concat(g.env, configEnv(g.config))
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: g.user}
	return cmd
}

// output returns git's trimmed stdout, or its stderr as the error.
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

// outputLimited returns errCheckpointTooLarge once stdout passes limit bytes.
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

func (g workspaceGit) run(ctx context.Context, input []byte, args ...string) error {
	return g.runCommand(ctx, input, nil, args...)
}

// Only a failure to run git at all is an error.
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
