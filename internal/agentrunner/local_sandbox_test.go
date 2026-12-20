//go:build darwin || linux

package agentrunner

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
	"golang.org/x/sys/unix"
)

// sandboxedRunner is a local runner with the sandbox on, set up the way
// jidoka init lays one out. runner.yaml is beside .jidoka/, which holds the
// token and the data directory. The user's home is home, or a fake one.
type sandboxedRunner struct {
	local *Local
	home  string
	state string
	data  string
	// output is where steps leave what they saw. The sandbox lets them write it.
	output string
}

func newSandboxedRunner(t *testing.T, extra config.Sandbox, home string) sandboxedRunner {
	return newSandboxedLoginRunner(t, extra, config.Login{}, home)
}

func newSandboxedLoginRunner(t *testing.T, extra config.Sandbox, login config.Login, home string) sandboxedRunner {
	t.Helper()
	requireSandbox(t)
	if home == "" {
		home = t.TempDir()
	}
	home = canonical(t, home)
	t.Setenv("HOME", home)
	state := filepath.Join(canonical(t, t.TempDir()), ".jidoka")
	output := canonical(t, t.TempDir())
	setup := sandboxedRunner{home: home, state: state, data: filepath.Join(state, "runner"), output: output}
	for path, body := range map[string]string{
		filepath.Join(home, ".ssh", "id_ed25519"):                        "home secret",
		filepath.Join(state, "runner.token"):                             "runner secret",
		filepath.Join(setup.data, "work", "run_other", "workspace", "f"): "other run secret",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extra.Enabled = true
	extra.Write = append(extra.Write, output)
	t.Setenv("GH_TOKEN", "fixture-github")
	local, err := NewLocal(config.Runner{DataDirectory: setup.data, Slots: 1, Sandbox: extra, Login: login}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	setup.local = local
	return setup
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

var sandboxedRuns atomic.Int64

func sandboxedRequest(script string) runnerv1.RunRequest {
	request := localRequest(runnerv1.Step{Name: "probe", Run: script})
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

// mustFail runs each script in a subshell of its own, all in one sandboxed step, since a run
// takes seconds to set up. Each must fail because the sandbox denied it.
func (s sandboxedRunner) mustFail(t *testing.T, scripts ...string) {
	t.Helper()
	var step strings.Builder
	for i, script := range scripts {
		fmt.Fprintf(&step, "echo '=== attempt %d'\nif (\n%s\n); then echo 'the sandbox allowed it'; fi\n", i, script)
	}
	result, output := s.run(t, step.String())
	if result.State != runner.StateSucceeded {
		t.Fatalf("the step that tried %q: result = %+v, output:\n%s", scripts, result, output)
	}
	attempts := attemptMarker.Split(output, -1)[1:]
	if len(attempts) != len(scripts) {
		t.Fatalf("the step tried %d of %d scripts:\n%s", len(attempts), len(scripts), output)
	}
	for i, attempt := range attempts {
		if strings.Contains(attempt, "the sandbox allowed it") {
			t.Fatalf("step %q should have failed:\n%s", scripts[i], attempt)
		}
		if !sandboxDenial.MatchString(attempt) {
			t.Fatalf("step %q failed for another reason than the sandbox:\n%s", scripts[i], attempt)
		}
	}
}

var attemptMarker = regexp.MustCompile(`(?m)^=== attempt \d+\n`)

func TestSandboxedStepsWriteOnlyTheirOwnRun(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	s.mustSucceed(t, `echo kept > "$PWD/file" && test "$(cat "$PWD/file")" = kept && echo ok > "$HOME/ok" && echo ok > "$TMPDIR/ok" && echo ok > "$JIDOKA_DIR/result.md"`)
	outside := filepath.Join(canonical(t, "/tmp"), "jidoka-sandbox-"+strconv.Itoa(os.Getpid()))
	t.Cleanup(func() { _ = os.Remove(outside) })
	s.mustFail(t, "echo escaped > "+outside, "echo escaped > "+filepath.Join(s.home, "escaped"))
	for _, path := range []string{outside, filepath.Join(s.home, "escaped")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("a sandboxed step wrote %s", path)
		}
	}
}

func TestSandboxedStepsCannotReadOutsideTheirRun(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	s.mustFail(t,
		"cat "+filepath.Join(s.home, ".ssh", "id_ed25519"),
		"cat "+filepath.Join(s.state, "runner.token"),
		"cat "+filepath.Join(s.data, "work", "run_other", "workspace", "f"),
	)
	// On Linux a step sees the directories down to its own run, and nothing
	// else in them.
	if _, output := s.run(t, "ls -aR "+s.state); strings.Contains(output, "runner.token") || strings.Contains(output, "run_other") {
		t.Fatalf("a step listed the runner's state:\n%s", output)
	}
}

var httpStatusLine = regexp.MustCompile(`\n[1-5][0-9]{2}\n$`)

func TestSandboxedStepsReachTheNetworkOverTLS(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	output := s.mustSucceed(t, "/usr/bin/git ls-remote https://github.com/git/git HEAD\ncurl -sS -o /dev/null -w '%{http_code}\\n' https://api.github.com/zen")
	// Any HTTP status proves the TLS handshake went through. api.github.com
	// answers 403 to unauthenticated callers on shared CI addresses.
	if !strings.Contains(output, "\tHEAD\n") || !httpStatusLine.MatchString(output) {
		t.Fatalf("output:\n%s", output)
	}
}

func TestSandboxedMktempUsesTheRunsTemporaryDirectory(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	output := s.mustSucceed(t, `mktemp; mktemp -d; mktemp -t prefix.XXXXXX; echo "$TMPDIR"; echo "$CLAUDE_CODE_TMPDIR"`)
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 5 {
		t.Fatalf("output:\n%s", output)
	}
	temporary := lines[3]
	if run, _ := filepath.Rel(filepath.Join(s.data, "work"), temporary); !runnerv1.ValidRunID(filepath.Dir(run)) || filepath.Base(run) != "tmp" || lines[4] != temporary {
		t.Fatalf("TMPDIR %s and CLAUDE_CODE_TMPDIR %s are not the run's own", temporary, lines[4])
	}
	for _, path := range lines[:3] {
		if filepath.Dir(path) != temporary {
			t.Fatalf("mktemp made %s, outside %s", path, temporary)
		}
	}
}

// A warm workspace's setup runs in the sandbox a run's steps do. It writes
// its own workspace, home and temporary files, and reads and writes nothing
// outside them.
func TestASandboxedSetupStaysInItsBuild(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	warm, err := runner.OpenWarmStore(s.data, "local", s.local.environment(environmentAllowlist))
	if err != nil {
		t.Fatal(err)
	}
	s.local.warm = warm
	outside := filepath.Join(s.home, "escaped")
	request := sandboxedRequest(`test -f ready && test -f "$HOME/ready" && test ! -s stolen`)
	request.Repository, request.Vars = "", nil
	request.Warm = &runnerv1.Warm{Key: strings.Repeat("d", 64), Run: `touch ready "$HOME/ready" "$TMPDIR/ready"; echo escaped > ` + quote(outside) + ` || true; cat ` + quote(filepath.Join(s.state, "runner.token")) + ` > stolen || true`}
	if result := s.local.Execute(t.Context(), request); result.State != runner.StateSucceeded || result.Warm != runnerv1.WarmBuilt {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("the setup wrote %s", outside)
	}
}

func TestSandboxGrantsTheExtraPaths(t *testing.T) {
	base := canonical(t, t.TempDir())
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
	s := newSandboxedRunner(t, config.Sandbox{Read: []string{canonical(t, home)}}, home)
	if output, err := exec.Command("curl", "-sS", "--unix-socket", socket, "http://engine/").CombinedOutput(); err != nil || string(output) != "reached" {
		t.Fatalf("the fake engine does not answer outside the sandbox: %v %s", err, output)
	}
	result, output := s.run(t, "curl -sS --unix-socket "+socket+" http://engine/")
	if result.State != runner.StateFailed || strings.Contains(output, "reached") {
		t.Fatalf("a sandboxed step reached the container engine: %+v\n%s", result, output)
	}
}

// A sandboxed step that times out gets SIGTERM first, and the grace to save
// its usage, as an unsandboxed one does.
func TestSandboxedStepThatTimesOutGetsSIGTERMFirstAndKeepsItsUsage(t *testing.T) {
	s := newSandboxedRunner(t, config.Sandbox{}, "")
	request := sandboxedRequest("")
	request.Steps = []runnerv1.Step{{Name: "agent", Run: `trap 'sleep 1; printf "{\"tokens\":7,\"cost\":0.5}" > "$JIDOKA_DIR/usage.json"; exit 143' TERM; echo start; while :; do sleep 0.05; done`, IdleTimeoutMillis: 300}}
	result := s.local.Execute(t.Context(), request)
	if result.State != runner.StateTimedOut {
		t.Fatalf("result = %+v", result)
	}
	if cost := result.Stages[0].Cost; cost == nil || *cost != 0.5 {
		t.Fatalf("the step did not save its usage before it was stopped: stage = %+v", result.Stages[0])
	}
}

// TestSandboxDetachHelper starts a copy of itself in a new session and exits,
// as a daemon would, when a sandboxed step asks it to. The copy sleeps, with
// the step's mark among its arguments.
func TestSandboxDetachHelper(t *testing.T) {
	switch os.Getenv("JIDOKA_SANDBOX_DETACH") {
	case "":
		t.Skip("helper process")
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestSandboxDetachHelper$", os.Getenv("JIDOKA_SANDBOX_MARK"))
		child.Env = append(os.Environ(), "JIDOKA_SANDBOX_DETACH=child")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			os.Stdout.WriteString(err.Error())
			os.Exit(2)
		}
	default:
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

// processWithArgument is the process that has argument on its command line,
// or 0. A step's own idea of a PID is not the host's on Linux, where the step
// has a PID namespace of its own.
func processWithArgument(t *testing.T, argument string) int {
	t.Helper()
	output, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && slices.Contains(fields[1:], argument) {
			pid, _ := strconv.Atoi(fields[0])
			return pid
		}
	}
	return 0
}

func TestSandboxedStepsDetachedChildStopsOnCancel(t *testing.T) {
	// The child is this test binary: macOS hides a platform binary's
	// environment, and with it the owner marker, from ps, sandbox or not.
	binary := canonical(t, os.Args[0])
	s := newSandboxedRunner(t, config.Sandbox{Read: []string{filepath.Dir(binary)}}, "")
	mark := fmt.Sprintf("jidoka-detached-%d-%d", os.Getpid(), time.Now().UnixNano())
	script := "JIDOKA_SANDBOX_DETACH=parent JIDOKA_SANDBOX_MARK=" + mark + " " + quote(binary) + " -test.run='^TestSandboxDetachHelper$'\nsleep 600"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan runner.RunResult, 1)
	go func() { done <- s.local.Execute(ctx, sandboxedRequest(script)) }()
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		pid = processWithArgument(t, mark)
	}
	if pid == 0 {
		cancel()
		t.Fatalf("the detached child did not start: %+v", <-done)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	if sid, err := unix.Getsid(pid); err != nil || sid != pid {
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

// A step clones the home repository, and from then on the sandbox keeps it as it
// was cloned.
func TestSandboxedStepsCannotChangeTheHomeOnceItIsCloned(t *testing.T) {
	setup := newSandboxedRunner(t, config.Sandbox{}, t.TempDir())
	seen := filepath.Join(setup.output, "seen")
	request := sandboxedRequest(`mkdir -p "$JIDOKA_HOME_REPO_DIR" && echo "shared rules" > "$JIDOKA_HOME_REPO_DIR/AGENTS.md"`)
	request.Steps = append(request.Steps,
		runnerv1.Step{Name: "read", Run: `cat "$JIDOKA_HOME_REPO_DIR/AGENTS.md" > ` + seen},
		runnerv1.Step{Name: "move", Run: `! mv "$JIDOKA_DIR/repositories" "$JIDOKA_DIR/elsewhere"`},
		runnerv1.Step{Name: "change", Run: `echo "other rules" > "$JIDOKA_HOME_REPO_DIR/AGENTS.md"`},
	)
	request.Repository, request.ForgeToken = "acme/storefront", "token"
	request.Read = []runnerv1.ReadRepository{{Repository: "acme/home", Commit: strings.Repeat("a", 40), Home: true, Token: "read"}}
	result := setup.local.Execute(t.Context(), request)
	if result.State != runner.StateFailed || result.FailedStep != "change" {
		t.Fatalf("result = %+v, want the step that changes the home refused", result)
	}
	if body, err := os.ReadFile(seen); err != nil || string(body) != "shared rules\n" {
		t.Fatalf("the step read %q, %v", body, err)
	}
}
