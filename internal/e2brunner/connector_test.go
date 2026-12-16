package e2brunner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakee2b"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// TestMain lets this test binary stand in for jidoka inside e2b, so the fake
// E2B runs the real inside half.
func TestMain(m *testing.M) {
	if os.Getenv("JIDOKA_TEST_ROLE") == "inside" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		err := runInside(ctx, os.Getenv("FAKE_E2B_COMMAND"), os.Getenv("FAKE_E2B_DIRECTORY"))
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// runInside runs command as jidoka inside would. Clones of owner/repo come
// from the Git remote FAKE_E2B_REMOTE names.
func runInside(ctx context.Context, command, directory string) error {
	switch command {
	case runProcess:
		return Inside(ctx, directory, os.Stdout)
	case cloneProcess:
		var cloner runner.WarmCloner
		cloner.CloneFrom("https://github.com/owner/repo.git", os.Getenv("FAKE_E2B_REMOTE"))
		return Clone(ctx, directory, cloner)
	case setupProcess:
		return SetUp(ctx, directory)
	}
	return fmt.Errorf("unknown command %q", command)
}

const (
	fixtureRun = "run_0123456789abcdef01234567"
	apiKey     = "fixture-e2b-key"
)

// fixture is a fake E2B whose processes run this test binary's inside half,
// and a connector for it.
type fixture struct {
	server    *fakee2b.Server
	connector Connector
	data      string
	// refuse makes the fake fail every Start.
	refuse atomic.Bool
	mu     sync.Mutex
	// started holds the environment of each Start, and commands what it ran.
	started  []map[string]string
	commands []string
	// remote is the Git remote clones of owner/repo come from.
	remote string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("GH_TOKEN", "runner-token")
	t.Setenv("ANTHROPIC_API_KEY", "fixture-anthropic")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{data: t.TempDir()}
	f.server = fakee2b.New(t, apiKey, func(root, cmd string, args []string, envs map[string]string) *exec.Cmd {
		f.mu.Lock()
		f.started = append(f.started, envs)
		f.commands = append(f.commands, args[len(args)-1])
		f.mu.Unlock()
		if f.refuse.Load() || cmd != "jidoka" || len(args) != 2 || args[0] != "inside" {
			return exec.Command(filepath.Join(root, "no-such-jidoka"))
		}
		command := exec.Command(binary)
		command.Env = []string{"JIDOKA_TEST_ROLE=inside", "FAKE_E2B_COMMAND=" + args[1], "FAKE_E2B_REMOTE=" + f.remote, "FAKE_E2B_DIRECTORY=" + filepath.Join(root, Directory), "PATH=" + os.Getenv("PATH")}
		return command
	})
	f.connector = Connector{
		Config:   config.E2B{Template: "jidoka-runner", APIURL: f.server.APIURL, SandboxURL: f.server.SandboxURL},
		Env:      []string{"ANTHROPIC_API_KEY"},
		APIKey:   apiKey,
		RunnerID: RunnerID(f.data),
	}
	return f
}

func (f *fixture) execute(ctx context.Context, request runnerv1.RunRequest) runner.RunResult {
	return f.connector.Execute(ctx, request, f.data)
}

func (f *fixture) spool() string { return filepath.Join(f.data, "runs", fixtureRun, "events.jsonl") }

func fixtureRequest(steps ...runnerv1.Step) runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID: fixtureRun, JobID: "j_1", Pipeline: "default", Repository: "owner/repo", Branch: "jidoka/j_0123456789abcdef",
		Prompt: "Do the work", Steps: steps, TimeoutMillis: time.Minute.Milliseconds(), GitName: "bot", GitEmail: "bot@example.test",
	}
}

// onlySandbox is the one sandbox the fake made.
func onlySandbox(t *testing.T, server *fakee2b.Server) fakee2b.Sandbox {
	t.Helper()
	boxes := server.Sandboxes()
	if len(boxes) != 1 {
		t.Fatalf("sandboxes = %+v, want one", boxes)
	}
	return boxes[0]
}

// The run's token and env values reach only the process in its sandbox. The
// request copied in holds no token, and the API key reaches neither: the fake
// refuses an envd call that carries it.
func TestARunsSecretsReachOnlyItsProcess(t *testing.T) {
	f := newFixture(t)
	request := fixtureRequest(runnerv1.Step{Name: "report", Run: `echo Finished > "$JIDOKA_DIR/result.md"`})
	request.ForgeToken = "token-of-this-run"
	result := f.execute(t.Context(), request)
	if result.State != runner.StateSucceeded || result.Report == nil || result.Report.Summary != "Finished" {
		t.Fatalf("result = %+v", result)
	}
	box := onlySandbox(t, f.server)
	stored, err := os.ReadFile(filepath.Join(f.server.Root, box.ID, Directory, "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("token-of-this-run")) {
		t.Fatalf("request.json holds the run's token: %s", stored)
	}
	if len(f.started) != 1 {
		t.Fatalf("starts = %d, want 1", len(f.started))
	}
	envs := f.started[0]
	for name, want := range map[string]string{"GH_TOKEN": "token-of-this-run", "ANTHROPIC_API_KEY": "fixture-anthropic", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_TERMINAL_PROMPT": "0"} {
		if envs[name] != want {
			t.Errorf("%s = %q, want %q", name, envs[name], want)
		}
	}
	for name, value := range envs {
		if strings.Contains(value, apiKey) {
			t.Errorf("%s carries the API key into the sandbox", name)
		}
	}
	want := map[string]string{"jidoka.managed-by": "jidoka", "jidoka.runner-id": RunnerID(f.data), "jidoka.run-id": fixtureRun}
	if !box.Killed || box.Template != "jidoka-runner" || box.Timeout != 180 || fmt.Sprint(box.Metadata) != fmt.Sprint(want) || box.AllowOut != nil || box.DenyOut != nil {
		t.Fatalf("sandbox = %+v", box)
	}
}

func TestAllowedHostsAreASandboxsOnlyWayOut(t *testing.T) {
	f := newFixture(t)
	f.connector.Config.AllowedHosts = []string{"github.com", "*.githubusercontent.com"}
	if result := f.execute(t.Context(), fixtureRequest(runnerv1.Step{Name: "work", Run: "true"})); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	box := onlySandbox(t, f.server)
	if !slices.Equal(box.DenyOut, []string{"0.0.0.0/0"}) || !slices.Equal(box.AllowOut, []string{"github.com", "*.githubusercontent.com"}) {
		t.Fatalf("network = allow %q, deny %q", box.AllowOut, box.DenyOut)
	}
}

func TestTheSandboxIsKilledHoweverTheRunEnds(t *testing.T) {
	t.Run("a step fails", func(t *testing.T) {
		f := newFixture(t)
		result := f.execute(t.Context(), fixtureRequest(runnerv1.Step{Name: "work", Run: "exit 3"}))
		if result.State != runner.StateFailed || !strings.HasPrefix(result.Error, "step work: ") || !onlySandbox(t, f.server).Killed {
			t.Fatalf("result = %+v, sandboxes = %+v", result, f.server.Sandboxes())
		}
	})
	t.Run("the run is cancelled", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			for !strings.Contains(readFile(f.spool()), `"step.started"`) {
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		result := f.execute(ctx, fixtureRequest(runnerv1.Step{Name: "wait", Run: "sleep 120"}))
		if result.State != runner.StateCancelled || result.Error != "run cancelled" || !onlySandbox(t, f.server).Killed {
			t.Fatalf("result = %+v, sandboxes = %+v", result, f.server.Sandboxes())
		}
	})
	t.Run("the answer to create is lost", func(t *testing.T) {
		f := newFixture(t)
		f.server.LoseNextCreate()
		result := f.execute(t.Context(), fixtureRequest(runnerv1.Step{Name: "work", Run: "true"}))
		if result.State != runner.StateFailed || !strings.HasPrefix(result.Error, "create an E2B sandbox: ") || !onlySandbox(t, f.server).Killed {
			t.Fatalf("result = %+v, sandboxes = %+v", result, f.server.Sandboxes())
		}
	})
}

func TestAnErrorThatEndsTheProcessStreamFailsTheRun(t *testing.T) {
	f := newFixture(t)
	f.refuse.Store(true)
	result := f.execute(t.Context(), fixtureRequest(runnerv1.Step{Name: "work", Run: "true"}))
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "internal: error starting process") || !onlySandbox(t, f.server).Killed {
		t.Fatalf("result = %+v", result)
	}
}

// A stream that breaks off is connected again by the process's tag. The
// events printed while no stream was open come from the event log in the
// sandbox, so the spool stays whole and in order while the run goes on, and
// the run ends as it would have.
func TestABrokenStreamIsConnectedAgain(t *testing.T) {
	f := newFixture(t)
	f.server.SetChunkSize(7)
	directory := t.TempDir()
	built, verified := filepath.Join(directory, "built"), filepath.Join(directory, "verified")
	waitFor := func(path string) string { return fmt.Sprintf("while [ ! -f %q ]; do sleep 0.05; done", path) }
	request := fixtureRequest(
		runnerv1.Step{Name: "build", Run: "printf 'building\\n'; " + waitFor(built) + "; printf 'built\\n'"},
		runnerv1.Step{Name: "verify", Run: waitFor(verified) + "; printf 'checked\\n'"},
	)
	finished := make(chan runner.RunResult, 1)
	go func() { finished <- f.execute(t.Context(), request) }()
	awaitOutput := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !strings.Contains(outputs(t, f.spool()), want); time.Sleep(20 * time.Millisecond) {
			select {
			case result := <-finished:
				t.Fatalf("the run ended before %q reached the spool: %+v", want, result)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("%q never reached the spool", want)
			}
		}
	}
	awaitOutput("building")
	f.server.DropStreams(time.Second)
	if err := os.WriteFile(built, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	awaitOutput("built")
	if err := os.WriteFile(verified, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var result runner.RunResult
	select {
	case result = <-finished:
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not finish")
	}
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if got := outputs(t, f.spool()); got != "building\nbuilt\nchecked\n" {
		t.Fatalf("spooled output = %q", got)
	}
}

func TestSweepOrphansKillsOnlyThisRunnersSandboxes(t *testing.T) {
	f := newFixture(t)
	f.server.SetPageSize(2)
	own := map[string]string{"jidoka.managed-by": "jidoka", "jidoka.runner-id": f.connector.RunnerID}
	var mine []string
	for range 3 {
		mine = append(mine, f.server.Add(own))
	}
	other := f.server.Add(map[string]string{"jidoka.managed-by": "jidoka", "jidoka.runner-id": "another-runner"})
	unmanaged := f.server.Add(map[string]string{"jidoka.runner-id": f.connector.RunnerID})
	var log strings.Builder
	killed, err := f.connector.SweepOrphans(t.Context(), &log)
	if err != nil || !slices.Equal(killed, mine) {
		t.Fatalf("killed = %q, err = %v; want %q", killed, err, mine)
	}
	for _, box := range f.server.Sandboxes() {
		if box.Killed != slices.Contains(mine, box.ID) {
			t.Errorf("sandbox %s killed = %v", box.ID, box.Killed)
		}
	}
	if !strings.Contains(log.String(), "jidoka: removed orphaned E2B sandbox "+mine[0]) || strings.Contains(log.String(), other) || strings.Contains(log.String(), unmanaged) {
		t.Fatalf("log = %q", log.String())
	}
}

func TestRunnerIDIsStableAndDiffersByDataDirectory(t *testing.T) {
	directory := t.TempDir()
	if RunnerID(directory) != RunnerID(directory+"/.") || RunnerID(directory) == RunnerID(t.TempDir()) || len(RunnerID(directory)) != 24 {
		t.Fatalf("runner IDs: %s, %s", RunnerID(directory), RunnerID(t.TempDir()))
	}
}

func readFile(path string) string {
	body, _ := os.ReadFile(path)
	return string(body)
}

// outputs joins the output of every process.output event in the spool at
// path, after checking that its events are numbered from one without a gap.
func outputs(t *testing.T, path string) string {
	t.Helper()
	var joined strings.Builder
	for index, line := range strings.SplitAfter(readFile(path), "\n") {
		if !strings.HasSuffix(line, "\n") {
			break
		}
		var event runnerv1.RunEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("spool line %q: %v", line, err)
		}
		if event.Sequence != int64(index+1) {
			t.Fatalf("spool line %d has sequence %d", index+1, event.Sequence)
		}
		if event.Type == "process.output" && event.Stream == "stdout" {
			data, _ := base64.StdEncoding.DecodeString(event.Data)
			joined.Write(data)
		}
	}
	return joined.String()
}
