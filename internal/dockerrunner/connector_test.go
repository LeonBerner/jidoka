package dockerrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const fixtureRun = "run_0123456789abcdef01234567"

func fixtureConfig() config.Docker {
	return config.Docker{
		Image: "ghcr.io/leonberner/jidoka-runner:latest",
	}.WithDefaults()
}

func fixtureCredentials(t *testing.T) *runner.Credentials {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := runner.ServeCredentials(nil, egress.Options{}, listener, listener.Addr().String(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(credentials.Close)
	return credentials
}

func fixtureRequest() runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID:         fixtureRun,
		JobID:         "j_1",
		Pipeline:      "default",
		Repository:    "owner/repo",
		Branch:        "jidoka/j_1",
		Prompt:        "Do the work",
		Steps:         []runnerv1.Step{{Name: "work", Run: "true"}},
		TimeoutMillis: time.Minute.Milliseconds(),
		GitName:       "bot",
		GitEmail:      "bot@example.test",
	}
}

func TestBuildRunArgsHardenedDefaults(t *testing.T) {
	c := Connector{
		Config: fixtureConfig(),
		Env:    []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY"},
		getenv: func(k string) string {
			return map[string]string{"ANTHROPIC_API_KEY": "sk-secret-anth", "OPENAI_API_KEY": "sk-secret-oai"}[k]
		},
		hostEnv: func() []string {
			return []string{"PATH=/usr/bin", "DOCKER_HOST=unix:///var/run/docker.sock", "GH_TOKEN=old-host-token", "HOST_ONLY_SECRET=never"}
		},
	}
	dirs := RunDirs{
		Workspace: "/data/work/" + fixtureRun + "/workspace",
		Control:   "/data/work/" + fixtureRun + "/control",
		Home:      "/data/work/" + fixtureRun + "/home",
		Tmp:       "/data/work/" + fixtureRun + "/tmp",
		Exchange:  "/data/work/" + fixtureRun + "/exchange",
	}
	credentials := &runner.RunCredentials{Access: egress.Access{Proxy: "http://run:proxysecret@172.17.0.1:3128"}, Token: "run-placeholder", Environment: []string{"LINEAR_API_KEY=linear-placeholder"}}
	args, env := c.BuildRunArgs(ContainerName(fixtureRun), dirs, credentials, "1001:1001", "")
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--rm",
		"--name jidoka-" + fixtureRun,
		"--user 1001:1001",
		"--read-only",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--init=false",
		"--pids-limit=512",
		"--memory=4g",
		"--cpus=2",
		"-v /data/work/" + fixtureRun + "/workspace:/work/workspace:rw",
		"-v /data/work/" + fixtureRun + "/control:/work/control:rw",
		"-v /data/work/" + fixtureRun + "/home:/home/agent:rw",
		"-v /data/work/" + fixtureRun + "/tmp:/tmp:rw",
		"-v /data/work/" + fixtureRun + "/exchange:/exchange:rw",
		"-w /work/workspace",
		"-e HOME=/home/agent",
		"-e JIDOKA_EGRESS",
		"-e GH_TOKEN",
		"-e LINEAR_API_KEY",
		"-e CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"-e DISABLE_AUTOUPDATER=1",
		"-e ANTHROPIC_API_KEY",
		"-e OPENAI_API_KEY",
		"--entrypoint jidoka ghcr.io/leonberner/jidoka-runner:latest inside docker",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in args:\n%s", want, joined)
		}
	}

	for _, forbidden := range []string{
		"--runtime",
		"--network",
		"proxysecret",
		"-placeholder",
		"sk-secret-anth",
		"sk-secret-oai",
		"/home/jidoka",
		"HOST_ONLY_SECRET",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("unexpected %q in args:\n%s", forbidden, joined)
		}
	}

	envMap := map[string]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		envMap[k] = v
	}
	if envMap["GH_TOKEN"] != "run-placeholder" || envMap["LINEAR_API_KEY"] != "linear-placeholder" || !strings.Contains(envMap["JIDOKA_EGRESS"], "proxysecret") || envMap["ANTHROPIC_API_KEY"] != "sk-secret-anth" || envMap["OPENAI_API_KEY"] != "sk-secret-oai" || envMap["DOCKER_HOST"] != "unix:///var/run/docker.sock" {
		t.Fatalf("env = %+v", envMap)
	}
}

func TestBuildRunArgsWithGVisorLimitsAndNetwork(t *testing.T) {
	cfg := config.Docker{
		Image:     "ghcr.io/leonberner/jidoka-runner:v1",
		Runtime:   "runsc",
		Network:   "jidoka-internal",
		Memory:    "8g",
		CPUs:      3.5,
		PIDsLimit: 1024,
	}.WithDefaults()
	c := Connector{
		Config:  cfg,
		hostEnv: func() []string { return nil },
	}
	dirs := RunDirs{Workspace: "/w", Control: "/c", Home: "/h", Tmp: "/t", Exchange: "/e"}
	args, _ := c.BuildRunArgs("jidoka-test", dirs, &runner.RunCredentials{}, "1000:1000", "")
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--runtime=runsc",
		"--network=jidoka-internal",
		"--memory=8g",
		"--cpus=3.5",
		"--pids-limit=1024",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in args:\n%s", want, joined)
		}
	}
}

func TestCheckRuntimeValidatesInstalledRuntimesAndLogsLinuxNote(t *testing.T) {
	t.Run("vanilla runc logs note on linux", func(t *testing.T) {
		var log bytes.Buffer
		c := Connector{
			Config: fixtureConfig(),
			goos:   "linux",
			runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
				if strings.Join(args, " ") != "info --format {{json .Runtimes}}" {
					return nil, fmt.Errorf("unexpected args: %v", args)
				}
				return []byte(`{"io.containerd.runc.v2":{"path":"runc"},"runc":{"path":"runc"}}`), nil
			},
		}
		if err := c.CheckRuntime(t.Context(), &log); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(log.String(), "runc") || !strings.Contains(log.String(), "runsc") {
			t.Fatalf("expected Linux runc/runsc note, got %q", log.String())
		}
	})

	t.Run("vanilla docker does not log linux note on darwin", func(t *testing.T) {
		var log bytes.Buffer
		cfg := fixtureConfig()
		cfg.Network = "jidoka-egress"
		c := Connector{
			Config: cfg,
			goos:   "darwin",
			runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
				return []byte(`{"runc":{"path":"runc"}}`), nil
			},
		}
		if err := c.CheckRuntime(t.Context(), &log); err != nil {
			t.Fatal(err)
		}
		if log.Len() != 0 {
			t.Fatalf("unexpected log on darwin: %q", log.String())
		}
	})

	t.Run("configured runsc succeeds when installed", func(t *testing.T) {
		var log bytes.Buffer
		cfg := fixtureConfig()
		cfg.Runtime, cfg.Network = "runsc", "jidoka-egress"
		c := Connector{
			Config: cfg,
			goos:   "linux",
			runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
				return []byte(`{"runc":{"path":"runc"},"runsc":{"path":"/usr/bin/runsc"}}`), nil
			},
		}
		if err := c.CheckRuntime(t.Context(), &log); err != nil {
			t.Fatal(err)
		}
		if log.Len() != 0 {
			t.Fatalf("unexpected note when runsc is configured: %q", log.String())
		}
	})

	t.Run("an unset network warns that steps reach the metadata address", func(t *testing.T) {
		for network, warns := range map[string]bool{"": true, "jidoka-egress": false} {
			var log bytes.Buffer
			cfg := fixtureConfig()
			cfg.Runtime, cfg.Network = "runsc", network
			c := Connector{
				Config: cfg,
				goos:   "darwin",
				runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
					return []byte(`{"runsc":{"path":"/usr/bin/runsc"}}`), nil
				},
			}
			if err := c.CheckRuntime(t.Context(), &log); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(log.String(), "docker.network is unset") && strings.Contains(log.String(), "169.254.169.254"); got != warns {
				t.Fatalf("network %q: log = %q, want a warning: %t", network, log.String(), warns)
			}
		}
	})

	t.Run("configured runsc fails clearly when missing", func(t *testing.T) {
		cfg := fixtureConfig()
		cfg.Runtime = "runsc"
		c := Connector{
			Config: cfg,
			goos:   "linux",
			runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
				return []byte(`{"runc":{"path":"runc"}}`), nil
			},
		}
		err := c.CheckRuntime(t.Context(), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), `"runsc" is not installed`) || !strings.Contains(err.Error(), "runc") || !strings.Contains(err.Error(), "daemon.json") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("daemon unreachable fails clearly", func(t *testing.T) {
		c := Connector{
			Config: fixtureConfig(),
			runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
				return nil, errors.New("Cannot connect to the Docker daemon")
			},
		}
		err := c.CheckRuntime(t.Context(), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "docker is not ready") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestProbeHarnessesUsesHardenedContainer(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Runtime = "runsc"
	var gotArgs []string
	c := Connector{
		Config: cfg,
		ACP:    []string{"opencode", "gemini", "x;reboot"},
		user:   func() (string, int, int) { return "1000:1000", 1000, 1000 },
		runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
			gotArgs = append([]string(nil), args...)
			return []byte("codex\nclaude\nunknown-tool\nclaude\nopencode\nx;reboot\n"), nil
		},
	}
	found, err := c.ProbeHarnesses(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(found, ",") != "acp:opencode,claude,codex" {
		t.Fatalf("found = %v", found)
	}
	joined := strings.Join(gotArgs, " ")
	if script := gotArgs[len(gotArgs)-1]; !strings.Contains(script, "for h in agy claude codex pi opencode gemini;") || strings.Contains(script, "reboot") {
		t.Fatalf("probe script = %s", script)
	}
	for _, want := range []string{"--rm", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--network=none", "--runtime=runsc", "--entrypoint sh"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in probe args: %s", want, joined)
		}
	}
}

type fakeProc struct {
	waitFn func() error
	killed bool
	mu     sync.Mutex
	stderr string
}

func (f *fakeProc) Wait() error { return f.waitFn() }
func (f *fakeProc) Kill() error {
	f.mu.Lock()
	f.killed = true
	f.mu.Unlock()
	return nil
}
func (f *fakeProc) Stderr() string { return f.stderr }

func TestExecuteCancellationCallsDockerRmForce(t *testing.T) {
	for _, rmFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("rmFails=%v", rmFails), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stopped := make(chan struct{})
			var rmArgs []string

			c := Connector{
				Config:      fixtureConfig(),
				Credentials: fixtureCredentials(t),
				getenv:      func(k string) string { return map[string]string{"GH_TOKEN": "tok"}[k] },
				runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
					rmArgs = append([]string(nil), args...)
					close(stopped)
					if rmFails {
						return nil, errors.New("daemon unreachable")
					}
					return nil, nil
				},
				startContainer: func(_ []string, _ ...string) (containerProcess, error) {
					return &fakeProc{
						waitFn: func() error {
							<-stopped
							return errors.New("killed")
						},
					}, nil
				},
			}

			done := make(chan runner.RunResult, 1)
			go func() {
				done <- c.Execute(ctx, fixtureRequest(), t.TempDir())
			}()
			time.Sleep(20 * time.Millisecond)
			cancel()
			result := <-done

			if result.State != runner.StateCancelled {
				t.Fatalf("result = %+v", result)
			}
			wantRm := "rm -f " + ContainerName(fixtureRun)
			if strings.Join(rmArgs, " ") != wantRm {
				t.Fatalf("cleanup args = %q, want %q", strings.Join(rmArgs, " "), wantRm)
			}
			if got := strings.Contains(result.Error, "may still be running"); got != rmFails {
				t.Fatalf("result.Error = %q, want unconfirmed=%v", result.Error, rmFails)
			}
		})
	}
}

func TestExecuteRejectsLongGitHubAppRunAndInvalidRunID(t *testing.T) {
	started := false
	c := Connector{
		Config:      fixtureConfig(),
		Credentials: fixtureCredentials(t),
		getenv:      func(string) string { return "" },
		startContainer: func(_ []string, _ ...string) (containerProcess, error) {
			started = true
			return nil, errors.New("should not start")
		},
	}

	badID := fixtureRequest()
	badID.RunID = "../escape"
	if res := c.Execute(t.Context(), badID, t.TempDir()); res.State != runner.StateFailed || started {
		t.Fatalf("bad ID result = %+v, started = %v", res, started)
	}

	longApp := fixtureRequest()
	longApp.ForgeToken = "ghs_app_token"
	longApp.TimeoutMillis = (90 * time.Minute).Milliseconds()
	res := c.Execute(t.Context(), longApp, t.TempDir())
	if res.State != runner.StateFailed || !strings.Contains(res.Error, "1h30m0s") || !strings.Contains(res.Error, "1h0m0s") || started {
		t.Fatalf("long app run result = %+v, started = %v", res, started)
	}
}

func TestSandboxRunsStepsAndWritesResult(t *testing.T) {
	t.Setenv("GH_TOKEN", "fixture-token")
	t.Setenv("ANTHROPIC_API_KEY", "fixture-anth")
	t.Setenv("GIT_DIR", "/must-be-sanitized")

	root := t.TempDir()
	exchange := filepath.Join(root, "exchange")
	work := filepath.Join(root, "work")
	home := filepath.Join(root, "home")
	for _, dir := range []string{exchange, filepath.Join(work, "workspace"), filepath.Join(work, "control"), home} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	req := fixtureRequest()
	req.Steps = []runnerv1.Step{
		{Name: "work", Run: `test ! -e "` + filepath.Join(exchange, resultKeyFile) + `" && echo "All good" > "$JIDOKA_DIR/result.md"`},
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exchange, "request.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	key := runner.NewResultKey()
	if err := runner.WriteResultKey(filepath.Join(exchange, resultKeyFile), key); err != nil {
		t.Fatal(err)
	}
	if err := Inside(t.Context(), exchange, work, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(exchange, resultKeyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the key is still in the exchange directory: %v", err)
	}
	exchangeRoot, err := os.OpenRoot(exchange)
	if err != nil {
		t.Fatal(err)
	}
	defer exchangeRoot.Close()
	result, err := readResultFile(exchangeRoot, "result.json", key)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != runner.StateSucceeded || result.Report == nil || result.Report.Summary != "All good" {
		t.Fatalf("result = %+v", result)
	}
	events, err := os.ReadFile(filepath.Join(exchange, "runtime", "runs", fixtureRun, "events.jsonl"))
	if err != nil || !strings.Contains(string(events), `"step.started"`) {
		t.Fatalf("events = %q, err = %v", string(events), err)
	}
}

// A step has the same user as the runner in the container, so it can write
// result.json. The connector takes only a result that the run's key signed.
func TestAResultTheRunsKeyDidNotSignIsRefused(t *testing.T) {
	for name, write := range map[string]func(exchange string) error{
		"unsigned": func(exchange string) error {
			body, _ := json.Marshal(runner.RunResult{State: runner.StateSucceeded})
			return os.WriteFile(filepath.Join(exchange, "result.json"), body, 0o600)
		},
		"another key": func(exchange string) error {
			return runner.WriteResult(filepath.Join(exchange, "result.json"), runner.NewResultKey(), runner.RunResult{State: runner.StateSucceeded})
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := Connector{
				Config:      fixtureConfig(),
				Credentials: fixtureCredentials(t),
				getenv:      func(k string) string { return map[string]string{"GH_TOKEN": "tok"}[k] },
				runCmd:      func(context.Context, []string, int, ...string) ([]byte, error) { return nil, nil },
				startContainer: func(_ []string, args ...string) (containerProcess, error) {
					var exchange string
					for index := range len(args) - 1 {
						if args[index] == "-v" && strings.HasSuffix(args[index+1], ":/exchange:rw") {
							exchange = strings.TrimSuffix(args[index+1], ":/exchange:rw")
						}
					}
					return &fakeProc{waitFn: func() error { return write(exchange) }}, nil
				},
			}
			result := c.Execute(t.Context(), fixtureRequest(), t.TempDir())
			if result.State != runner.StateFailed || !strings.Contains(result.Error, "the run's key did not sign the result") {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestProbeHarnessesScriptExitsZeroWhenPiAbsent(t *testing.T) {
	runProbeWithPATH := func(t *testing.T, binaries []string) []string {
		t.Helper()
		binDir := t.TempDir()
		for _, name := range binaries {
			p := filepath.Join(binDir, name)
			if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		c := Connector{
			Config: fixtureConfig(),
			user:   func() (string, int, int) { return "1000:1000", 1000, 1000 },
			runCmd: func(ctx context.Context, _ []string, _ int, args ...string) ([]byte, error) {
				if len(args) < 2 || args[len(args)-2] != "-c" {
					return nil, fmt.Errorf("expected trailing -c <script>, got %v", args)
				}
				script := args[len(args)-1]
				cmd := exec.CommandContext(ctx, "sh", "-c", script)
				cmd.Env = []string{"PATH=" + binDir}
				return cmd.CombinedOutput()
			},
		}
		found, err := c.ProbeHarnesses(t.Context())
		if err != nil {
			t.Fatalf("ProbeHarnesses failed when pi absent: %v", err)
		}
		return found
	}

	t.Run("claude and codex present, pi absent", func(t *testing.T) {
		found := runProbeWithPATH(t, []string{"claude", "codex"})
		if strings.Join(found, ",") != "claude,codex" {
			t.Fatalf("found = %v, want [claude codex]", found)
		}
	})

	t.Run("no harnesses present", func(t *testing.T) {
		found := runProbeWithPATH(t, nil)
		if len(found) != 0 {
			t.Fatalf("found = %v, want empty", found)
		}
	})
}

func TestExchangeReadsRejectSymlinksAndFIFOs(t *testing.T) {
	outside := t.TempDir()
	outsideResult := filepath.Join(outside, "secret-result.json")
	validResultJSON, _ := json.Marshal(runner.RunResult{State: runner.StateSucceeded})
	if err := os.WriteFile(outsideResult, validResultJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	outsideEventsDir := filepath.Join(outside, "runs", fixtureRun)
	if err := os.MkdirAll(outsideEventsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	validEvent := `{"sequence":1,"time":"2026-01-01T00:00:00Z","type":"step.started","message":"escaped"}` + "\n"
	outsideEvents := filepath.Join(outsideEventsDir, "events.jsonl")
	if err := os.WriteFile(outsideEvents, []byte(validEvent), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("readResultFile rejects escaping symlink", func(t *testing.T) {
		exchange := t.TempDir()
		if err := os.Symlink(outsideResult, filepath.Join(exchange, "result.json")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(exchange)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if _, err := readResultFile(root, "result.json", runner.NewResultKey()); err == nil {
			t.Fatal("expected error for escaping symlink result.json")
		}
	})

	t.Run("readResultFile rejects intra-root symlink", func(t *testing.T) {
		exchange := t.TempDir()
		if err := os.WriteFile(filepath.Join(exchange, "other.json"), validResultJSON, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other.json", filepath.Join(exchange, "result.json")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(exchange)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if _, err := readResultFile(root, "result.json", runner.NewResultKey()); err == nil {
			t.Fatal("expected error for intra-root symlink result.json")
		}
	})

	t.Run("readResultFile rejects FIFO without blocking", func(t *testing.T) {
		exchange := t.TempDir()
		if err := syscall.Mkfifo(filepath.Join(exchange, "result.json"), 0o600); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(exchange)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		done := make(chan error, 1)
		go func() {
			_, err := readResultFile(root, "result.json", runner.NewResultKey())
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("expected error for FIFO result.json")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("readResultFile blocked on FIFO")
		}
	})

	t.Run("an event log read rejects an escaping directory symlink", func(t *testing.T) {
		exchange := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(exchange, "runtime")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(exchange)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if _, _, err := openRegularFileInRoot(root, path.Join("runtime", "runs", fixtureRun, "events.jsonl")); err == nil {
			t.Fatal("expected error for escaping dir symlink")
		}
	})

	t.Run("an event log read rejects escaping file symlink and intra-root symlink", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target string
			setup  func(t *testing.T, exchange string)
		}{
			{
				name:   "external file symlink",
				target: outsideEvents,
			},
			{
				name:   "intra-root file symlink",
				target: "real.jsonl",
				setup: func(t *testing.T, exchange string) {
					t.Helper()
					evDir := filepath.Join(exchange, "runtime", "runs", fixtureRun)
					if err := os.WriteFile(filepath.Join(evDir, "real.jsonl"), []byte(validEvent), 0o600); err != nil {
						t.Fatal(err)
					}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				exchange := t.TempDir()
				evDir := filepath.Join(exchange, "runtime", "runs", fixtureRun)
				if err := os.MkdirAll(evDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if tc.setup != nil {
					tc.setup(t, exchange)
				}
				if err := os.Symlink(tc.target, filepath.Join(evDir, "events.jsonl")); err != nil {
					t.Fatal(err)
				}
				root, err := os.OpenRoot(exchange)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				if _, _, err := openRegularFileInRoot(root, path.Join("runtime", "runs", fixtureRun, "events.jsonl")); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})

	t.Run("an event log read rejects FIFO without blocking", func(t *testing.T) {
		exchange := t.TempDir()
		evDir := filepath.Join(exchange, "runtime", "runs", fixtureRun)
		if err := os.MkdirAll(evDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(filepath.Join(evDir, "events.jsonl"), 0o600); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(exchange)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		done := make(chan error, 1)
		go func() {
			_, _, err := openRegularFileInRoot(root, path.Join("runtime", "runs", fixtureRun, "events.jsonl"))
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("expected error for FIFO event log")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("an event log read blocked on FIFO")
		}
	})
}

func TestExecuteCancellationBeforeContainerCreationRemovesOrphan(t *testing.T) {
	for _, retryFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("retryFails=%v", retryFails), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var (
				mu               sync.Mutex
				rmCalls          int
				containerCreated bool
				containerRunning bool
				procKilled       bool
			)
			killCh := make(chan struct{})
			proc := &fakeProc{
				waitFn: func() error {
					<-killCh
					return errors.New("signal: killed")
				},
			}
			wrapped := &killNotifyProc{
				fakeProc: proc,
				onKill: func() {
					mu.Lock()
					procKilled = true
					mu.Unlock()
					close(killCh)
				},
			}

			c := Connector{
				Config:      fixtureConfig(),
				Credentials: fixtureCredentials(t),
				cancelGrace: 20 * time.Millisecond,
				getenv:      func(k string) string { return map[string]string{"GH_TOKEN": "tok"}[k] },
				runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
					want := "rm -f " + ContainerName(fixtureRun)
					if strings.Join(args, " ") != want {
						return nil, fmt.Errorf("unexpected docker args: %v", args)
					}
					mu.Lock()
					defer mu.Unlock()
					rmCalls++
					if !containerCreated {
						containerCreated = true
						containerRunning = true
						return nil, errors.New("Error response from daemon: No such container: " + ContainerName(fixtureRun))
					}
					if retryFails {
						return nil, errors.New("daemon unreachable")
					}
					containerRunning = false
					return nil, nil
				},
				startContainer: func(_ []string, _ ...string) (containerProcess, error) {
					return wrapped, nil
				},
			}

			done := make(chan runner.RunResult, 1)
			go func() {
				done <- c.Execute(ctx, fixtureRequest(), t.TempDir())
			}()
			time.Sleep(15 * time.Millisecond)
			cancel()
			result := <-done

			mu.Lock()
			defer mu.Unlock()
			if result.State != runner.StateCancelled {
				t.Fatalf("result = %+v", result)
			}
			if !procKilled {
				t.Fatal("expected docker CLI process to be killed after cancel grace")
			}
			if rmCalls != 2 {
				t.Fatalf("rmCalls = %d, want 2 (initial + post-kill retry)", rmCalls)
			}
			if retryFails {
				if !containerRunning || !strings.Contains(result.Error, "may still be running") {
					t.Fatalf("expected unconfirmed cleanup warning, got running=%v err=%q", containerRunning, result.Error)
				}
			} else {
				if containerRunning {
					t.Fatal("orphan container was left running")
				}
				if result.Error != "run cancelled" {
					t.Fatalf("result.Error = %q, want %q", result.Error, "run cancelled")
				}
			}
		})
	}
}

type killNotifyProc struct {
	*fakeProc
	onKill func()
	once   sync.Once
}

func (k *killNotifyProc) Kill() error {
	err := k.fakeProc.Kill()
	k.once.Do(func() {
		if k.onKill != nil {
			k.onKill()
		}
	})
	return err
}

func TestRunnerIDIsDeterministicAndDistinctPerDataDirectory(t *testing.T) {
	if got := RunnerID(""); got != "" {
		t.Fatalf("empty RunnerID = %q, want empty", got)
	}
	if got := RunnerID("   "); got != "" {
		t.Fatalf("whitespace RunnerID = %q, want empty", got)
	}
	base := t.TempDir()
	dirA := filepath.Join(base, "runner-a")
	dirAAlias := filepath.Join(base, "runner-a", "nested", "..")
	dirB := filepath.Join(base, "runner-b")

	idA := RunnerID(dirA)
	idAAlias := RunnerID(dirAAlias)
	idB := RunnerID(dirB)

	if len(idA) != 24 {
		t.Fatalf("RunnerID length = %d (%q), want 24 hex chars", len(idA), idA)
	}
	if idA != idAAlias {
		t.Fatalf("equivalent paths produced different RunnerIDs: %q vs %q", idA, idAAlias)
	}
	if idA == idB {
		t.Fatalf("distinct data directories collided on RunnerID %q", idA)
	}
}

func TestBuildRunArgsAndExecuteEmitRunnerIDLabel(t *testing.T) {
	t.Run("BuildRunArgs includes jidoka.runner-id when set", func(t *testing.T) {
		c := Connector{
			Config:   fixtureConfig(),
			RunnerID: "abc123runner",
			hostEnv:  func() []string { return nil },
		}
		dirs := RunDirs{Workspace: "/w", Control: "/c", Home: "/h", Tmp: "/t", Exchange: "/e"}
		args, _ := c.BuildRunArgs(ContainerName(fixtureRun), dirs, &runner.RunCredentials{}, "1000:1000", "")
		joined := strings.Join(args, " ")
		for _, want := range []string{
			"--label jidoka.managed-by=jidoka",
			"--label jidoka.run-id=" + fixtureRun,
			"--label jidoka.runner-id=abc123runner",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("missing %q in args:\n%s", want, joined)
			}
		}
	})

	t.Run("Execute derives jidoka.runner-id from dataDirectory when Connector.RunnerID is unset", func(t *testing.T) {
		dataDir := t.TempDir()
		var gotArgs []string
		c := Connector{
			Config:      fixtureConfig(),
			Credentials: fixtureCredentials(t),
			getenv:      func(k string) string { return map[string]string{"GH_TOKEN": "tok"}[k] },
			startContainer: func(_ []string, args ...string) (containerProcess, error) {
				gotArgs = append([]string(nil), args...)
				var exchangeDir string
				for i := 0; i < len(args)-1; i++ {
					if args[i] == "-v" && strings.HasSuffix(args[i+1], ":/exchange:rw") {
						exchangeDir = strings.TrimSuffix(args[i+1], ":/exchange:rw")
					}
				}
				return &fakeProc{
					waitFn: func() error {
						key, err := runner.TakeResultKey(filepath.Join(exchangeDir, resultKeyFile))
						if err != nil {
							return err
						}
						return runner.WriteResult(filepath.Join(exchangeDir, "result.json"), key, runner.RunResult{State: runner.StateSucceeded})
					},
				}, nil
			},
		}
		res := c.Execute(t.Context(), fixtureRequest(), dataDir)
		if res.State != runner.StateSucceeded {
			t.Fatalf("result = %+v", res)
		}
		want := "--label jidoka.runner-id=" + RunnerID(dataDir)
		if !strings.Contains(strings.Join(gotArgs, " "), want) {
			t.Fatalf("missing %q in docker run args:\n%v", want, gotArgs)
		}
	})
}

func TestSweepOrphansRemovesOnlyScopedManagedContainers(t *testing.T) {
	t.Run("removes matching jidoka containers and ignores unexpected names", func(t *testing.T) {
		const id = "runner-scope-a"
		var calls [][]string
		var log bytes.Buffer
		c := Connector{
			Config:   fixtureConfig(),
			RunnerID: id,
			runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
				calls = append(calls, append([]string(nil), args...))
				if len(args) > 0 && args[0] == "ps" {
					return []byte("/jidoka-run_111111111111111111111111\nunrelated-db\njidoka-run_222222222222222222222222\njidoka-run_111111111111111111111111\n"), nil
				}
				if len(args) == 3 && args[0] == "rm" && args[1] == "-f" {
					return []byte(args[2] + "\n"), nil
				}
				return nil, fmt.Errorf("unexpected docker args: %v", args)
			},
		}

		removed, err := c.SweepOrphans(t.Context(), &log)
		if err != nil {
			t.Fatalf("SweepOrphans error = %v", err)
		}
		wantRemoved := []string{
			"jidoka-run_111111111111111111111111",
			"jidoka-run_222222222222222222222222",
		}
		if !slices.Equal(removed, wantRemoved) {
			t.Fatalf("removed = %v, want %v", removed, wantRemoved)
		}
		if len(calls) != 3 {
			t.Fatalf("expected 3 docker calls (ps + 2 rm), got %d: %v", len(calls), calls)
		}
		psLine := strings.Join(calls[0], " ")
		for _, want := range []string{
			"ps -a",
			"--filter label=jidoka.managed-by=jidoka",
			"--filter label=jidoka.runner-id=" + id,
			"--format {{.Names}}",
		} {
			if !strings.Contains(psLine, want) {
				t.Fatalf("ps args missing %q: %s", want, psLine)
			}
		}
		if strings.Join(calls[1], " ") != "rm -f jidoka-run_111111111111111111111111" ||
			strings.Join(calls[2], " ") != "rm -f jidoka-run_222222222222222222222222" {
			t.Fatalf("rm calls = %v", calls[1:])
		}
		for _, name := range wantRemoved {
			if !strings.Contains(log.String(), "removed orphaned docker container "+name) {
				t.Fatalf("log missing removal of %s: %q", name, log.String())
			}
		}
	})

	t.Run("ignores already-exited container disappearing before rm", func(t *testing.T) {
		var log bytes.Buffer
		c := Connector{
			Config:   fixtureConfig(),
			RunnerID: "runner-scope-a",
			runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
				if args[0] == "ps" {
					return []byte("jidoka-run_gone\n"), nil
				}
				return nil, errors.New("Error response from daemon: No such container: jidoka-run_gone")
			},
		}
		removed, err := c.SweepOrphans(t.Context(), &log)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(removed) != 0 || log.Len() != 0 {
			t.Fatalf("removed=%v log=%q, want empty", removed, log.String())
		}
	})

	t.Run("continues removing remaining orphans after partial rm failure", func(t *testing.T) {
		var log bytes.Buffer
		c := Connector{
			Config:   fixtureConfig(),
			RunnerID: "runner-scope-a",
			runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
				if args[0] == "ps" {
					return []byte("jidoka-run_fail\njidoka-run_ok\n"), nil
				}
				if args[2] == "jidoka-run_fail" {
					return nil, errors.New("permission denied")
				}
				return nil, nil
			},
		}
		removed, err := c.SweepOrphans(t.Context(), &log)
		if err == nil || !strings.Contains(err.Error(), "jidoka-run_fail") {
			t.Fatalf("expected error for jidoka-run_fail, got %v", err)
		}
		if !slices.Equal(removed, []string{"jidoka-run_ok"}) {
			t.Fatalf("removed = %v, want [jidoka-run_ok]", removed)
		}
	})

	t.Run("empty RunnerID is a safe no-op", func(t *testing.T) {
		called := false
		c := Connector{
			Config: fixtureConfig(),
			runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
				called = true
				return nil, nil
			},
		}
		removed, err := c.SweepOrphans(t.Context(), &bytes.Buffer{})
		if err != nil || len(removed) != 0 || called {
			t.Fatalf("removed=%v err=%v called=%v", removed, err, called)
		}
	})

	t.Run("surfaces docker ps failure", func(t *testing.T) {
		c := Connector{
			Config:   fixtureConfig(),
			RunnerID: "runner-scope-a",
			runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
				return nil, errors.New("daemon unreachable")
			},
		}
		if _, err := c.SweepOrphans(t.Context(), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "list orphaned docker containers") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestListenForStepsFindsTheAddressContainersReach(t *testing.T) {
	inspected := func(os, network, answer string) (net.Listener, string, error) {
		config := fixtureConfig()
		config.Network = network
		return Connector{Config: config, goos: os, runCmd: func(_ context.Context, _ []string, _ int, args ...string) ([]byte, error) {
			want := network
			if want == "" {
				want = "bridge"
			}
			if got := strings.Join(args, " "); got != "network inspect --format {{json .}} "+want {
				t.Errorf("docker %s", got)
			}
			return []byte(answer), nil
		}}.ListenForSteps(t.Context(), io.Discard)
	}
	for name, test := range map[string]struct{ os, network, answer, host string }{
		"the default bridge":        {"linux", "", `{"Driver":"bridge","IPAM":{"Config":[{"Subnet":"127.0.0.0/8","Gateway":"127.0.0.1"}]}}`, "127.0.0.1"},
		"an internal network":       {"linux", "closed", `{"Driver":"bridge","Internal":true,"IPAM":{"Config":[{"Subnet":"fd00::/64","Gateway":"fd00::1"},{"Subnet":"127.0.0.0/8","Gateway":"127.0.0.1"}]}}`, "127.0.0.1"},
		"a network with no gateway": {"linux", "plain", `{"Driver":"bridge","IPAM":{"Config":[{"Subnet":"127.0.0.0/8"}]}}`, "127.0.0.1"},
		"the host's network":        {"linux", "host", `{"Driver":"host","IPAM":{"Config":null}}`, "127.0.0.1"},
		"macOS":                     {"darwin", "", `{"Driver":"bridge","IPAM":{"Config":[{"Gateway":"172.17.0.1"}]}}`, "host.docker.internal"},
	} {
		listener, address, err := inspected(test.os, test.network, test.answer)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		_ = listener.Close()
		if host, _, _ := net.SplitHostPort(address); host != test.host {
			t.Errorf("%s: containers are sent to %s, want %s", name, address, test.host)
		}
	}
	for name, test := range map[string]struct{ os, network, answer, want string }{
		"no network":               {"linux", "none", `{"Driver":"null"}`, "reaches nothing"},
		"IPv6 only":                {"linux", "six", `{"Driver":"bridge","IPAM":{"Config":[{"Subnet":"fd00::/64","Gateway":"fd00::1"}]}}`, "no IPv4 gateway"},
		"another machine's Docker": {"linux", "far", `{"Driver":"bridge","IPAM":{"Config":[{"Gateway":"192.0.2.1"}]}}`, "outside a container"},
		"internal on macOS":        {"darwin", "closed", `{"Driver":"bridge","Internal":true}`, "on macOS"},
	} {
		if _, _, err := inspected(test.os, test.network, test.answer); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
}

func TestAllowedHostsWarnOnANetworkThatIsNotInternal(t *testing.T) {
	for internal, warns := range map[bool]bool{true: false, false: true} {
		config := fixtureConfig()
		config.Network, config.AllowedHosts = "steps", []string{"registry.npmjs.org"}
		var log strings.Builder
		listener, _, err := Connector{Config: config, goos: "linux", runCmd: func(context.Context, []string, int, ...string) ([]byte, error) {
			return fmt.Appendf(nil, `{"Driver":"bridge","Internal":%t,"IPAM":{"Config":[{"Gateway":"127.0.0.1"}]}}`, internal), nil
		}}.ListenForSteps(t.Context(), &log)
		if err != nil {
			t.Fatal(err)
		}
		_ = listener.Close()
		if got := strings.Contains(log.String(), "docker.allowed_hosts limits only"); got != warns {
			t.Errorf("internal %v: warned = %v, want %v", internal, got, warns)
		}
	}
}
