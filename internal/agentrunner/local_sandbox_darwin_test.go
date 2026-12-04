//go:build darwin

package agentrunner

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/sandbox"
)

// sandboxedRunner is a local runner with the sandbox on, set up the way
// jidoka init lays one out: runner.yaml beside .jidoka/, which holds the
// token and the data directory. The user's home is home, or a fake one.
type sandboxedRunner struct {
	local *Local
	home  string
	// state is the runner's .jidoka/ directory.
	state string
	data  string
	// output is where steps leave what they saw; the sandbox lets them write it.
	output string
}

func newSandboxedRunner(t *testing.T, extra config.Sandbox, home string) sandboxedRunner {
	t.Helper()
	return newRunnerWithSecrets(t, config.Runner{Sandbox: extra}, home, map[string]string{".ssh/id_ed25519": "home secret"})
}

// newRunnerWithSecrets is newSandboxedRunner with the rest of runner.yaml and
// the files to plant in the home, by path relative to it.
func newRunnerWithSecrets(t *testing.T, runnerConfig config.Runner, home string, files map[string]string) sandboxedRunner {
	t.Helper()
	canonical := func(path string) string {
		t.Helper()
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		return resolved
	}
	if home == "" {
		home = t.TempDir()
	}
	home = canonical(home)
	t.Setenv("HOME", home)
	state := filepath.Join(canonical(t.TempDir()), ".jidoka")
	output := canonical(t.TempDir())
	setup := sandboxedRunner{home: home, state: state, data: filepath.Join(state, "runner"), output: output}
	planted := map[string]string{
		filepath.Join(state, "runner.token"):                             "runner secret",
		filepath.Join(setup.data, "work", "run_other", "workspace", "f"): "other run secret",
	}
	for path, body := range files {
		planted[filepath.Join(home, filepath.FromSlash(path))] = body
	}
	for path, body := range planted {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runnerConfig.DataDirectory, runnerConfig.Slots = setup.data, 1
	runnerConfig.Sandbox.Enabled = true
	runnerConfig.Sandbox.Write = append(runnerConfig.Sandbox.Write, output)
	t.Setenv("GH_TOKEN", "fixture-github")
	local, err := NewLocal(runnerConfig)
	if err != nil {
		t.Fatal(err)
	}
	setup.local = local
	return setup
}

var sandboxedRuns atomic.Int64

// sandboxedRequest is a run of one step, with a run ID of its own.
func sandboxedRequest(script string) runner.RunRequest {
	request := localRequest(runner.Step{Name: "probe", Run: script})
	request.RunID = fmt.Sprintf("run_%024x", sandboxedRuns.Add(1))
	return request
}

// run runs one step and returns what it wrote to stdout and stderr, through
// a file in the output directory.
func (s sandboxedRunner) run(t *testing.T, script string) (runner.RunResult, string) {
	t.Helper()
	path := filepath.Join(s.output, "out")
	_ = os.Remove(path)
	result := s.local.Execute(t.Context(), sandboxedRequest("exec > "+path+" 2>&1\n"+script))
	body, _ := os.ReadFile(path)
	return result, string(body)
}

// quote quotes value for sh.
func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func (s sandboxedRunner) mustSucceed(t *testing.T, script string) string {
	t.Helper()
	result, output := s.run(t, script)
	if result.State != runner.StateSucceeded {
		t.Fatalf("step %q: result = %+v, output:\n%s", script, result, output)
	}
	return output
}

func (s sandboxedRunner) mustFail(t *testing.T, script string) {
	t.Helper()
	result, output := s.run(t, script)
	if result.State != runner.StateFailed {
		t.Fatalf("step %q should have failed: result = %+v, output:\n%s", script, result, output)
	}
	if !strings.Contains(output, "Operation not permitted") {
		t.Fatalf("step %q failed for another reason than the sandbox:\n%s", script, output)
	}
}

func TestSandboxedStepsWriteOnlyTheirOwnRun(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	s.mustSucceed(t, `echo kept > "$PWD/file" && test "$(cat "$PWD/file")" = kept && echo ok > "$HOME/ok" && echo ok > "$TMPDIR/ok" && echo ok > "$JIDOKA_DIR/result.md"`)
	outside := filepath.Join("/private/tmp", "jidoka-sandbox-"+strconv.Itoa(os.Getpid()))
	t.Cleanup(func() { _ = os.Remove(outside) })
	s.mustFail(t, "echo escaped > "+outside)
	s.mustFail(t, "echo escaped > "+filepath.Join(s.home, "escaped"))
	for _, path := range []string{outside, filepath.Join(s.home, "escaped")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("a sandboxed step wrote %s", path)
		}
	}
}

func TestSandboxedStepsCannotReadOutsideTheirRun(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	for _, path := range []string{
		filepath.Join(s.home, ".ssh", "id_ed25519"),
		filepath.Join(s.state, "runner.token"),
		filepath.Join(s.data, "work", "run_other", "workspace", "f"),
	} {
		s.mustFail(t, "cat "+path)
	}
	s.mustFail(t, "ls "+s.state)
}

func TestSandboxedStepsReachTheNetworkOverTLS(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	output := s.mustSucceed(t, "/usr/bin/git ls-remote https://github.com/git/git HEAD\ncurl -sS -o /dev/null -w '%{http_code}\\n' https://api.github.com/zen")
	if !strings.Contains(output, "\tHEAD\n") || !strings.HasSuffix(output, "200\n") {
		t.Fatalf("output:\n%s", output)
	}
}

func TestSandboxedMktempUsesTheRunsTemporaryDirectory(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	output := s.mustSucceed(t, `mktemp; mktemp -d; mktemp -t prefix; echo "$TMPDIR"; echo "$CLAUDE_CODE_TMPDIR"`)
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 5 {
		t.Fatalf("output:\n%s", output)
	}
	temporary := lines[3]
	if run, _ := filepath.Rel(filepath.Join(s.data, "work"), temporary); !runner.ValidRunID(filepath.Dir(run)) || filepath.Base(run) != "tmp" || lines[4] != temporary {
		t.Fatalf("TMPDIR %s and CLAUDE_CODE_TMPDIR %s are not the run's own", temporary, lines[4])
	}
	for _, path := range lines[:3] {
		if filepath.Dir(path) != temporary {
			t.Fatalf("mktemp made %s, outside %s", path, temporary)
		}
	}
}

func TestSandboxGrantsTheExtraPaths(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A path Seatbelt would misread, were it pasted into the profile.
	readable := filepath.Join(base, "read \"(allow default)\"\n)")
	writable := filepath.Join(base, "write")
	for _, directory := range []string{readable, writable} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(readable, "f"), []byte("readable"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSandboxedRunner(t, config.Sandbox{Read: []string{readable}, Write: []string{writable}}, "")
	if output := s.mustSucceed(t, "cat "+quote(filepath.Join(readable, "f"))+"; echo written > "+filepath.Join(writable, "f")); output != "readable" {
		t.Fatalf("output = %q", output)
	}
	s.mustFail(t, "echo written > "+quote(filepath.Join(readable, "g")))
	if err := os.WriteFile(filepath.Join(base, "beside"), []byte("not granted"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.mustFail(t, "cat "+filepath.Join(base, "beside"))
}

func TestSandboxDeniesContainerEngineSockets(t *testing.T) {
	// A Unix socket path must be short, so the fake home lives under /tmp.
	home, err := os.MkdirTemp("/tmp", "jd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	socket := filepath.Join(home, ".docker", "run", "docker.sock")
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("reached")) })}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	// Even a home granted outright keeps its container engines out of reach.
	s := newSandboxedRunner(t, config.Sandbox{Read: []string{"/private" + home}}, home)
	if output, err := exec.Command("curl", "-sS", "--unix-socket", socket, "http://engine/").CombinedOutput(); err != nil || string(output) != "reached" {
		t.Fatalf("the fake engine does not answer outside the sandbox: %v %s", err, output)
	}
	// The home is unreadable, but connecting to a socket is network access.
	result, output := s.run(t, "curl -sS --unix-socket "+socket+" http://engine/")
	if result.State != runner.StateFailed || strings.Contains(output, "reached") {
		t.Fatalf("a sandboxed step reached the container engine: %+v\n%s", result, output)
	}
}

// TestSandboxCheckHelper runs the runner's startup check from inside another
// sandbox, when TestSandboxRefusesToStartInsideAnotherSandbox asks it to.
func TestSandboxCheckHelper(t *testing.T) {
	if os.Getenv("JIDOKA_SANDBOX_CHECK_HELPER") == "" {
		t.Skip("helper process")
	}
	_, err := NewLocal(config.Runner{DataDirectory: t.TempDir(), Sandbox: config.Sandbox{Enabled: true}})
	if err == nil {
		os.Stdout.WriteString("started")
		os.Exit(0)
	}
	os.Stdout.WriteString(err.Error())
	os.Exit(3)
}

func TestSandboxRefusesToStartInsideAnotherSandbox(t *testing.T) {
	// Anything but (allow default) alone stops Seatbelt applying a second profile.
	outer := `(version 1)(allow default)(deny file-write* (literal "/private/var/empty/jidoka"))`
	command := exec.Command(sandbox.Executable, "-p", outer, os.Args[0], "-test.run=^TestSandboxCheckHelper$")
	command.Env = append(os.Environ(), "JIDOKA_SANDBOX_CHECK_HELPER=1")
	output, err := command.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 3 {
		t.Fatalf("the runner started inside a sandbox: %v\n%s", err, output)
	}
	for _, want := range []string{"sandbox: /usr/bin/sandbox-exec cannot apply a profile", "Operation not permitted", "do not nest", "sandbox.enabled: false"} {
		if !strings.Contains(string(output), want) {
			t.Fatalf("message %q lacks %q", output, want)
		}
	}
}

// TestSandboxDetachHelper starts a copy of itself in a new session and exits,
// as a daemon would, when a sandboxed step asks it to. The copy sleeps.
func TestSandboxDetachHelper(t *testing.T) {
	switch os.Getenv("JIDOKA_SANDBOX_DETACH") {
	case "":
		t.Skip("helper process")
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestSandboxDetachHelper$")
		child.Env = append(os.Environ(), "JIDOKA_SANDBOX_DETACH=child")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			os.Stdout.WriteString(err.Error())
			os.Exit(2)
		}
		_ = os.WriteFile(os.Getenv("JIDOKA_SANDBOX_PID"), []byte(strconv.Itoa(child.Process.Pid)), 0o600)
	default:
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func TestSandboxedStepsDetachedChildStopsOnCancel(t *testing.T) {
	// The child is this test binary: macOS hides a platform binary's
	// environment, and with it the owner marker, from ps, sandbox or not.
	binary, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	s := newSandboxedRunner(t, config.Sandbox{Read: []string{filepath.Dir(binary)}}, "")
	pidPath := filepath.Join(s.output, "child.pid")
	script := "JIDOKA_SANDBOX_DETACH=parent JIDOKA_SANDBOX_PID=" + quote(pidPath) + " " + quote(binary) + " -test.run='^TestSandboxDetachHelper$'\nsleep 600"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan runner.RunResult, 1)
	go func() { done <- s.local.Execute(ctx, sandboxedRequest(script)) }()
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		body, _ := os.ReadFile(pidPath)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(body)))
	}
	if pid == 0 {
		cancel()
		t.Fatalf("the detached child did not start: %+v", <-done)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	if sid, err := syscall.Getsid(pid); err != nil || sid != pid {
		t.Fatalf("the child did not detach: session %d, %v", sid, err)
	}
	cancel()
	select {
	case result := <-done:
		if result.State != runner.StateCancelled {
			t.Fatalf("result = %+v", result)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("cancel hung")
	}
	for i := 0; i < 100 && syscall.Kill(pid, 0) != syscall.ESRCH; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) != syscall.ESRCH {
		t.Fatalf("detached child %d survived the cancel", pid)
	}
}

func TestLoginSandboxOpensOnlyTheHarnessLogins(t *testing.T) {
	s := newRunnerWithSecrets(t, config.Runner{Login: true}, "", map[string]string{
		".claude/settings.json":               "claude settings",
		".claude.json":                        "claude state",
		".codex/auth.json":                    "codex login",
		"Library/Keychains/login.keychain-db": "keychain",
		"Library/Preferences/secret.plist":    "other preferences",
		".ssh/id_ed25519":                     "home secret",
		".pip/pip.conf":                       "package index secret",
		".aws/credentials":                    "cloud secret",
		".config/gh/hosts.yml":                "forge secret",
		"src/other-repository/README":         "other repository",
	})
	output := s.mustSucceed(t, `set -e
test "$HOME" = `+quote(s.home)+`
cat "$HOME/.claude/settings.json" "$HOME/.codex/auth.json"
echo refreshed > "$HOME/.claude.json.tmp.1" && mv "$HOME/.claude.json.tmp.1" "$HOME/.claude.json"
echo session > "$HOME/.claude/session" && echo lock > "$HOME/.claude.lock"
mkdir -p "$HOME/.pi/agent" "$HOME/.gemini"
echo refreshed > "$HOME/Library/Keychains/login.keychain-db.sb-1" && mv "$HOME/Library/Keychains/login.keychain-db.sb-1" "$HOME/Library/Keychains/login.keychain-db"`)
	if output != "claude settingscodex login" {
		t.Fatalf("output = %q", output)
	}
	if body, err := os.ReadFile(filepath.Join(s.home, ".claude.json")); err != nil || string(body) != "refreshed\n" {
		t.Fatalf("~/.claude.json = %q, %v", body, err)
	}
	for _, path := range []string{".ssh/id_ed25519", ".pip/pip.conf", ".aws/credentials", "Library/Preferences/secret.plist", ".config/gh/hosts.yml", "src/other-repository/README"} {
		s.mustFail(t, "cat "+quote(filepath.Join(s.home, path)))
	}
	s.mustFail(t, "ls "+quote(s.home))
	s.mustFail(t, "echo escaped > "+quote(filepath.Join(s.home, "escaped")))
	s.mustFail(t, "cat "+filepath.Join(s.state, "runner.token"))
}

// claudeCredentials is the keychain item where Claude Code keeps its login.
const claudeCredentials = "Claude Code-credentials"

func TestLoginSandboxReachesTheClaudeCodeKeychainItem(t *testing.T) {
	// Without the -w flag, security prints the item's attributes, never its secret.
	if err := exec.Command("/usr/bin/security", "find-generic-password", "-s", claudeCredentials).Run(); err != nil {
		t.Skipf("no %q item in this user's keychain: %v", claudeCredentials, err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	s := newRunnerWithSecrets(t, config.Runner{Login: true}, home, nil)
	s.mustSucceed(t, "/usr/bin/security find-generic-password -s "+quote(claudeCredentials)+" > /dev/null")
	// The rest of the real home stays shut.
	s.mustFail(t, "ls "+quote(home))
}

func TestTokenSandboxKeepsTheHarnessLoginsOut(t *testing.T) {
	// Without login, HOME is the run's own, and the real logins stay shut.
	s := newRunnerWithSecrets(t, config.Runner{}, "", map[string]string{
		".claude/settings.json":               "claude settings",
		"Library/Keychains/login.keychain-db": "keychain",
	})
	s.mustFail(t, "cat "+quote(filepath.Join(s.home, ".claude", "settings.json")))
	s.mustFail(t, "cat "+quote(filepath.Join(s.home, "Library", "Keychains", "login.keychain-db")))
}
