package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/dockerrunner"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runner"
)

func writeConfigFile(t *testing.T, directory, name, body string) string {
	t.Helper()
	path := filepath.Join(directory, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeStartConfig(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Test.\nsteps:\n  - name: work\n    run: \"true\"\n")
	return writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: jobs.db\n  factory: factory\n\ngithub:\n  handle: tsune-bot\n")
}

type cancelOnListen struct {
	mu     sync.Mutex
	body   bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnListen) Write(body []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body.Write(body)
	if strings.Contains(w.body.String(), "listening on") {
		w.cancel()
	}
	return len(body), nil
}

func writeTestRSAKey(t *testing.T, directory, name string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return writeConfigFile(t, directory, name, string(block))
}

func runStartUntilListening(t *testing.T, configPath string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	stderr := &cancelOnListen{cancel: cancel}
	exitCode := Execute(ctx, []string{"start", "--config=" + configPath}, strings.NewReader(""), &bytes.Buffer{}, stderr, "test")
	if exitCode != 0 {
		t.Fatalf("start exit code = %d, stderr = %q", exitCode, stderr.body.String())
	}
	return stderr.body.String()
}

func TestStartStartupDiagnostics(t *testing.T) {
	t.Run("warns about missing operator token and missing GitHub auth", func(t *testing.T) {
		fakegh.Install(t, "tsune-bot")
		t.Setenv("GH_TOKEN", "")
		t.Setenv("GITHUB_TOKEN", "")
		logs := runStartUntilListening(t, writeStartConfig(t))
		for _, want := range []string{
			"tsune token create <name>",
			"neither github.app nor GH_TOKEN is configured",
		} {
			if !strings.Contains(logs, want) {
				t.Fatalf("logs missing %q:\n%s", want, logs)
			}
		}
		listening := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z tsune: control plane listening on http://127\.0\.0\.1:\d+$`)
		if !listening.MatchString(logs) {
			t.Fatalf("logs do not say where the control plane listens:\n%s", logs)
		}
	})

	t.Run("runner token and revoked operator token still hint to create operator token", func(t *testing.T) {
		fakegh.Install(t, "tsune-bot")
		t.Setenv("GH_TOKEN", "fixture")
		configPath := writeStartConfig(t)
		db, err := database.Open(filepath.Join(filepath.Dir(configPath), "jobs.db"))
		if err != nil {
			t.Fatal(err)
		}
		store := identityOn(db)
		if _, err := store.CreateToken(t.Context(), "local", identity.RoleRunner); err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateToken(t.Context(), "old-op", identity.RoleOperator); err != nil {
			t.Fatal(err)
		}
		if err := store.RevokeToken(t.Context(), "old-op"); err != nil {
			t.Fatal(err)
		}
		db.Close()

		logs := runStartUntilListening(t, configPath)
		if !strings.Contains(logs, "tsune token create <name>") {
			t.Fatalf("expected missing operator token hint:\n%s", logs)
		}
		if strings.Contains(logs, "neither github.app nor GH_TOKEN") {
			t.Fatalf("unexpected GitHub auth warning when GH_TOKEN is set:\n%s", logs)
		}
	})

	t.Run("active operator token and GH_TOKEN suppress hints", func(t *testing.T) {
		fakegh.Install(t, "tsune-bot")
		t.Setenv("GH_TOKEN", "fixture")
		configPath := writeStartConfig(t)
		db, err := database.Open(filepath.Join(filepath.Dir(configPath), "jobs.db"))
		if err != nil {
			t.Fatal(err)
		}
		store := identityOn(db)
		if _, err := store.CreateToken(t.Context(), "alice", identity.RoleOperator); err != nil {
			t.Fatal(err)
		}
		db.Close()

		logs := runStartUntilListening(t, configPath)
		if strings.Contains(logs, "tsune token create") {
			t.Fatalf("unexpected missing-token hint:\n%s", logs)
		}
		if strings.Contains(logs, "neither github.app nor GH_TOKEN") {
			t.Fatalf("unexpected GitHub auth warning:\n%s", logs)
		}
	})

	t.Run("github.app suppresses missing GH_TOKEN warning", func(t *testing.T) {
		t.Setenv("GH_TOKEN", "")
		t.Setenv("GITHUB_TOKEN", "")
		directory := t.TempDir()
		writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Test.\nsteps:\n  - name: work\n    run: \"true\"\n")
		writeTestRSAKey(t, directory, "app.pem")
		configPath := writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  database: jobs.db\n  factory: factory\n\ngithub:\n  handle: tsune-bot\n  app:\n    id: 12345\n    private_key_file: app.pem\n")

		logs := runStartUntilListening(t, configPath)
		if strings.Contains(logs, "neither github.app nor GH_TOKEN") {
			t.Fatalf("unexpected GitHub auth warning when github.app is configured:\n%s", logs)
		}
	})

	t.Run("warns about a trusted proxy address that every process here can connect from", func(t *testing.T) {
		fakegh.Install(t, "tsune-bot")
		t.Setenv(config.TrustedProxiesEnv, "127.0.0.1")
		logs := runStartUntilListening(t, writeStartConfig(t))
		if !strings.Contains(logs, "tsune: warning: server.trusted_proxies trusts 127.0.0.1, an address of this machine") {
			t.Fatalf("logs missing the trusted address warning:\n%s", logs)
		}
	})

	t.Run("OAuth enabled suppresses missing operator token hint", func(t *testing.T) {
		fakegh.Install(t, "tsune-bot")
		t.Setenv("GH_TOKEN", "fixture")
		t.Setenv("GITHUB_OAUTH_CLIENT_ID", "client-id")
		t.Setenv("GITHUB_OAUTH_CLIENT_SECRET", "client-secret")
		directory := t.TempDir()
		writeConfigFile(t, directory, "factory/pipelines/default.yaml", "description: Test.\nsteps:\n  - name: work\n    run: \"true\"\n")
		configPath := writeConfigFile(t, directory, "config.yaml", "server:\n  listen: 127.0.0.1:0\n  public_url: http://127.0.0.1:7331\n  database: jobs.db\n  factory: factory\n\nauth:\n  github:\n    enabled: true\n\ngithub:\n  handle: tsune-bot\n")

		logs := runStartUntilListening(t, configPath)
		if strings.Contains(logs, "tsune token create") {
			t.Fatalf("unexpected missing-token hint when OAuth is enabled:\n%s", logs)
		}
	})
}

func TestStartRejectsInvalidFactory(t *testing.T) {
	directory := t.TempDir()
	path := writeConfigFile(t, directory, "config.yaml", "server:\n  factory: ours\n  database: jobs.db\n\ngithub:\n  handle: bot\n")
	writeConfigFile(t, directory, "ours/agents/implement.md", "no front matter\n")
	var stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); exitCode != 2 || !strings.Contains(stderr.String(), "load factory") {
		t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
	}
}

const runnerConfigBody = "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\nlogin: true\n"

func TestKubernetesRunnerValidatesItsConfiguration(t *testing.T) {
	path := writeConfigFile(t, t.TempDir(), "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\nenv: [ANTHROPIC_API_KEY]\n\nkubernetes:\n  secret: s\n")
	var stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); exitCode != 2 || !strings.Contains(stderr.String(), "explicit context") {
		t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
	}
}

func fakeContainer(t *testing.T) string {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return binary
}

// TestFakeContainerHelper is a container of the fake docker that succeeds. It
// signs its result with the run's key, as tsune inside docker does.
func TestFakeContainerHelper(t *testing.T) {
	exchange := os.Getenv("TSUNE_TEST_FAKE_CONTAINER")
	if exchange == "" {
		return
	}
	key, err := runner.TakeResultKey(filepath.Join(exchange, "result-key"))
	if err == nil {
		err = runner.WriteResult(filepath.Join(exchange, "result.json"), key, runnerv1.Completion{State: runner.StateSucceeded})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func installFakeDockerCLI(t *testing.T, runtimes string) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
  info)
    printf '%s' '` + runtimes + `'
    exit 0
    ;;
  network)
    printf '{"Driver":"bridge","IPAM":{"Config":[{"Subnet":"127.0.0.0/8","Gateway":"127.0.0.1"}]}}'
    exit 0
    ;;
  run)
    if echo "$*" | grep -q -- "--entrypoint sh"; then
      printf 'claude\n'
      exit 0
    fi
    # Find exchange mount and write a succeeded result.json for runner check.
    exchange=""
    prev=""
    for arg in "$@"; do
      if [ "$prev" = "-v" ]; then
        case "$arg" in
          *:/exchange:rw) exchange="${arg%:/exchange:rw}" ;;
        esac
      fi
      prev="$arg"
    done
    if [ -n "$exchange" ]; then
      TSUNE_TEST_FAKE_CONTAINER="$exchange" "` + fakeContainer(t) + `" -test.run='^TestFakeContainerHelper$'  >/dev/null
    fi
    exit 0
    ;;
  ps)
    exit 0
    ;;
  rm)
    exit 0
    ;;
esac
exit 1
`
	dockerPath := filepath.Join(bin, "docker")
	if err := os.WriteFile(dockerPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestDockerRunnerStartAndCheckValidateRuntimeAndDefaults(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	t.Setenv("GH_TOKEN", "fixture")
	t.Setenv("ANTHROPIC_API_KEY", "fixture-key")

	t.Run("missing runsc fails on start and check", func(t *testing.T) {
		installFakeDockerCLI(t, `{"runc":{"path":"runc"}}`)
		dir := t.TempDir()
		writeConfigFile(t, dir, "runner.token", "token\n")
		path := writeConfigFile(t, dir, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\ndocker:\n  image: ghcr.io/leonberner/tsune-runner:latest\n  runtime: runsc\n  env: [ANTHROPIC_API_KEY]\n")
		for _, args := range [][]string{
			{"runner", "start", "--config=" + path},
			{"runner", "check", "--repo=owner/repo", "--config=" + path},
		} {
			var stderr bytes.Buffer
			if exitCode := Execute(t.Context(), args, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); exitCode != 2 || !strings.Contains(stderr.String(), `"runsc" is not installed`) {
				t.Fatalf("args=%v exit=%d stderr=%q", args, exitCode, stderr.String())
			}
		}
	})

	t.Run("vanilla docker starts and checks with linux runc note", func(t *testing.T) {
		installFakeDockerCLI(t, `{"runc":{"path":"runc"}}`)
		dir := t.TempDir()
		writeConfigFile(t, dir, "runner.token", "token\n")
		path := writeConfigFile(t, dir, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\ndocker:\n  image: ghcr.io/leonberner/tsune-runner:latest\n  env: [ANTHROPIC_API_KEY]\n")

		var stdout, stderr bytes.Buffer
		if exitCode := Execute(t.Context(), []string{"runner", "check", "--repo=owner/repo", "--config=" + path}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
			t.Fatalf("check exit=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "ok: a step reached owner/repo, with 1 variables from env") {
			t.Fatalf("check stdout=%q", stdout.String())
		}
		if runtime.GOOS == "linux" && (!strings.Contains(stderr.String(), "runc") || !strings.Contains(stderr.String(), "runsc")) {
			t.Fatalf("expected Linux runc note in stderr, got %q", stderr.String())
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		startErr := &cancelOnConnect{cancel: cancel}
		if exitCode := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, startErr, "test"); exitCode != 0 {
			t.Fatalf("start exit=%d stderr=%q", exitCode, startErr.String())
		}
	})

	t.Run("installed runsc succeeds on check", func(t *testing.T) {
		installFakeDockerCLI(t, `{"runc":{"path":"runc"},"runsc":{"path":"/usr/bin/runsc"}}`)
		dir := t.TempDir()
		writeConfigFile(t, dir, "runner.token", "token\n")
		path := writeConfigFile(t, dir, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\ndocker:\n  image: ghcr.io/leonberner/tsune-runner:latest\n  runtime: runsc\n  env: [ANTHROPIC_API_KEY]\n")

		var stdout, stderr bytes.Buffer
		if exitCode := Execute(t.Context(), []string{"runner", "check", "--repo=owner/repo", "--config=" + path}, strings.NewReader(""), &stdout, &stderr, "test"); exitCode != 0 {
			t.Fatalf("check exit=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
		}
		if strings.Contains(stderr.String(), "default runtime (runc)") {
			t.Fatalf("unexpected runc note when runsc is configured: %q", stderr.String())
		}
	})
}

func TestDockerRunnerStartSweepsOrphansAndCheckDoesNot(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	t.Setenv("GH_TOKEN", "fixture")
	t.Setenv("ANTHROPIC_API_KEY", "fixture-key")

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "state", "runner")
	runnerID := dockerrunner.RunnerID(dataDir)
	logFile := filepath.Join(t.TempDir(), "docker-calls.log")
	orphanMarker := filepath.Join(t.TempDir(), "orphan-present")
	if err := os.WriteFile(orphanMarker, []byte("alive"), 0o600); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	script := `#!/bin/sh
printf '%s\n' "$*" >> "` + logFile + `"
case "$1" in
  info)
    printf '%s' '{"runc":{"path":"runc"}}'
    exit 0
    ;;
  network)
    printf '{"Driver":"bridge","IPAM":{"Config":[{"Subnet":"127.0.0.0/8","Gateway":"127.0.0.1"}]}}'
    exit 0
    ;;
  ps)
    if [ -f "` + orphanMarker + `" ] && echo "$*" | grep -q -- "label=tsune.managed-by=tsune" && echo "$*" | grep -q -- "label=tsune.runner-id=` + runnerID + `"; then
      printf 'tsune-run_111111111111111111111111\n'
    fi
    exit 0
    ;;
  rm)
    if [ "$3" = "tsune-run_111111111111111111111111" ]; then
      rm -f "` + orphanMarker + `"
    fi
    exit 0
    ;;
  run)
    if echo "$*" | grep -q -- "--entrypoint sh"; then
      printf 'claude\n'
      exit 0
    fi
    exchange=""
    prev=""
    for arg in "$@"; do
      if [ "$prev" = "-v" ]; then
        case "$arg" in
          *:/exchange:rw) exchange="${arg%:/exchange:rw}" ;;
        esac
      fi
      prev="$arg"
    done
    if [ -n "$exchange" ]; then
      TSUNE_TEST_FAKE_CONTAINER="$exchange" "` + fakeContainer(t) + `" -test.run='^TestFakeContainerHelper$'  >/dev/null
    fi
    exit 0
    ;;
esac
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var (
		mu                sync.Mutex
		sweptBeforeAsking bool
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api"+runnerv1.ServicePath) {
			_, err := os.Stat(orphanMarker)
			mu.Lock()
			sweptBeforeAsking = os.IsNotExist(err)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			cancel()
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	writeConfigFile(t, dir, "runner.token", "token\n")
	cfgPath := writeConfigFile(t, dir, "runner.yaml", "control_plane: "+server.URL+"\ntoken_file: runner.token\ndocker:\n  image: ghcr.io/leonberner/tsune-runner:latest\n  env: [ANTHROPIC_API_KEY]\n")

	var checkOut, checkErr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"runner", "check", "--repo=owner/repo", "--config=" + cfgPath}, strings.NewReader(""), &checkOut, &checkErr, "test"); exitCode != 0 {
		t.Fatalf("check exit=%d stdout=%q stderr=%q", exitCode, checkOut.String(), checkErr.String())
	}
	if _, err := os.Stat(orphanMarker); err != nil {
		t.Fatalf("runner check removed existing orphan container: %v", err)
	}
	callsAfterCheck, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(callsAfterCheck), "\nps ") || strings.HasPrefix(string(callsAfterCheck), "ps ") || strings.Contains(string(callsAfterCheck), "rm -f tsune-run_111111111111111111111111") {
		t.Fatalf("runner check invoked orphan sweep:\n%s", callsAfterCheck)
	}

	var startErr bytes.Buffer
	if exitCode := Execute(ctx, []string{"runner", "start", "--config=" + cfgPath}, strings.NewReader(""), &bytes.Buffer{}, &startErr, "test"); exitCode != 0 {
		t.Fatalf("start exit=%d stderr=%q", exitCode, startErr.String())
	}
	mu.Lock()
	gotSwept := sweptBeforeAsking
	mu.Unlock()
	if !gotSwept {
		t.Fatal("runner start did not sweep the orphan container before it first asked for a run")
	}
	if !strings.Contains(startErr.String(), "removed orphaned docker container tsune-run_111111111111111111111111") {
		t.Fatalf("runner start stderr missing sweep log:\n%s", startErr.String())
	}
}

func TestRunnerStartReadsTokenFileAndStopsOnCancellation(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	t.Setenv("GH_TOKEN", "fixture")
	directory := t.TempDir()
	path := writeConfigFile(t, directory, "runner.yaml", runnerConfigBody+"\n")
	var stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); exitCode != 2 || !strings.Contains(stderr.String(), "runner.token") {
		t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
	}
	writeConfigFile(t, directory, "runner.token", "token\n")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stderr.Reset()
	if exitCode := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
	}
}

func TestRunnerCheckRequiresRepository(t *testing.T) {
	var stderr bytes.Buffer
	if exitCode := Execute(t.Context(), []string{"runner", "check"}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test"); exitCode != 2 || !strings.Contains(stderr.String(), "repo") {
		t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
	}
}

type cancelOnConnect struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnConnect) Write(body []byte) (int, error) {
	n, err := w.Buffer.Write(body)
	if strings.Contains(w.String(), "runner connecting to") {
		w.cancel()
	}
	return n, err
}

func TestATokensScopesDecideItsWarnings(t *testing.T) {
	const noWorkflow = "tsune: warning: the GitHub token has no workflow scope, so jobs cannot push changes to .github/workflows/; run gh auth refresh -s workflow\n"
	for _, test := range []struct {
		name   string
		scopes []string
		want   string
	}{
		{"wide", []string{"repo", "workflow", "delete_repo", "admin:public_key"}, "tsune: warning: the GitHub token has extra scopes: delete_repo, admin:public_key; use a token limited to the repositories the bot works on\n"},
		{"narrow", []string{"repo", "workflow"}, ""},
		{"public", []string{"public_repo", "workflow"}, ""},
		{"no workflow", []string{"repo"}, noWorkflow},
		{"fine-grained", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var warnings bytes.Buffer
			if warnAboutTokenScopes(&warnings, test.scopes); warnings.String() != test.want {
				t.Fatalf("warnings = %q, want %q", warnings.String(), test.want)
			}
		})
	}
}

func TestRunnerTokenScopeWarning(t *testing.T) {
	const noWorkflowWarning = "tsune: warning: the GitHub token has no workflow scope, so jobs cannot push changes to .github/workflows/; run gh auth refresh -s workflow\n"
	const noSandboxWarning = "steps run as this runner's own user without a sandbox"
	for _, command := range []string{"check", "start"} {
		for _, test := range []struct{ name, scopes, want string }{
			{"wide-no-workflow", "repo, delete_repo", "tsune: warning: the GitHub token has extra scopes: delete_repo; use a token limited to the repositories the bot works on\n" + noWorkflowWarning},
			{"lookup-failure", "", ""},
		} {
			t.Run(command+"/"+test.name, func(t *testing.T) {
				github := fakegh.Install(t, "bot")
				if test.scopes != "" {
					github.SetScopes(test.scopes)
				}
				token := "ghp_secretNeverPrintThis"
				t.Setenv("GH_TOKEN", token)
				t.Setenv("TSUNE_READ_TOKEN", "github_pat_readOnly")
				if test.name == "lookup-failure" {
					github.Fail("bad credentials: " + token)
				}
				directory := t.TempDir()
				path := writeConfigFile(t, directory, "runner.yaml", runnerConfigBody)
				writeConfigFile(t, directory, "runner.token", "runner-token\n")
				// Fail git locally so check cannot reach GitHub, and provide a fake
				// claude stub so host PATH differences do not add a zero-harness warning.
				git := writeConfigFile(t, directory, "bin/git", "#!/bin/sh\nexit 1\n")
				if err := os.Chmod(git, 0o700); err != nil {
					t.Fatal(err)
				}
				claude := writeConfigFile(t, directory, "bin/claude", "#!/bin/sh\nexit 0\n")
				if err := os.Chmod(claude, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", filepath.Dir(git)+string(os.PathListSeparator)+os.Getenv("PATH"))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				stderr := &cancelOnConnect{cancel: cancel}
				var stdout bytes.Buffer
				args := []string{"runner", command, "--config=" + path}
				if command == "check" {
					args = append(args, "--repo=owner/repo")
				}
				exitCode := Execute(ctx, args, strings.NewReader(""), &stdout, stderr, "test")
				if command == "start" && exitCode != 0 {
					t.Fatalf("exit = %d, stderr = %s", exitCode, stderr.String())
				}
				var warnings string
				for _, line := range strings.Split(stderr.String(), "\n") {
					if strings.Contains(line, "warning:") && !strings.Contains(line, noSandboxWarning) {
						warnings += line + "\n"
					}
				}
				if warnings != test.want {
					t.Fatalf("warnings = %q, want %q", warnings, test.want)
				}
				if strings.Contains(stderr.String()+stdout.String(), token) {
					t.Fatal("token printed")
				}
			})
		}
	}
}

func TestARunnerWithoutAReadTokenWarnsThatAgentsCanPush(t *testing.T) {
	for _, test := range []struct {
		name string
		env  map[string]string
		warn bool
	}{
		{"GH_TOKEN alone", map[string]string{"GH_TOKEN": "ghp_writes"}, true},
		{"with TSUNE_READ_TOKEN", map[string]string{"GH_TOKEN": "ghp_writes", "TSUNE_READ_TOKEN": "github_pat_reads"}, false},
		{"no GH_TOKEN", map[string]string{}, false},
	} {
		var stderr bytes.Buffer
		warnAboutAgentToken(&stderr, func(name string) string { return test.env[name] })
		if warned := strings.Contains(stderr.String(), "agents of a run on GH_TOKEN can push"); warned != test.warn {
			t.Errorf("%s: stderr = %q, want a warning: %v", test.name, stderr.String(), test.warn)
		}
		if strings.Contains(stderr.String(), "ghp_writes") {
			t.Errorf("%s: the token was printed", test.name)
		}
	}
}

func TestRunnerStartDiagnosticsAndMissingEnv(t *testing.T) {
	t.Run("logs discovered harnesses and labels on startup", func(t *testing.T) {
		t.Setenv("GH_TOKEN", "fixture")
		directory := t.TempDir()
		bin := filepath.Join(directory, "bin")
		for _, name := range []string{"claude", "codex"} {
			tool := writeConfigFile(t, directory, "bin/"+name, "#!/bin/sh\nexit 0\n")
			if err := os.Chmod(tool, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin)
		path := writeConfigFile(t, directory, "runner.yaml", runnerConfigBody+"labels: [macos, gpu]\n")
		writeConfigFile(t, directory, "runner.token", "token\n")

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stderr := &cancelOnConnect{cancel: cancel}
		if exitCode := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, stderr, "test"); exitCode != 0 {
			t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
		}
		out := stderr.String()
		if !strings.Contains(out, "tsune: runner harnesses: claude, codex; labels: gpu, macos") {
			t.Fatalf("stderr = %q", out)
		}
		if strings.Contains(out, "no agent harnesses found") {
			t.Fatalf("unexpected zero-harness warning:\n%s", out)
		}
	})

	t.Run("warns when zero harnesses are found on PATH", func(t *testing.T) {
		t.Setenv("GH_TOKEN", "fixture")
		directory := t.TempDir()
		t.Setenv("PATH", t.TempDir())
		path := writeConfigFile(t, directory, "runner.yaml", runnerConfigBody)
		writeConfigFile(t, directory, "runner.token", "token\n")

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stderr := &cancelOnConnect{cancel: cancel}
		if exitCode := Execute(ctx, []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, stderr, "test"); exitCode != 0 {
			t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
		}
		out := stderr.String()
		for _, want := range []string{
			"tsune: runner harnesses: none; labels: none",
			"tsune: warning: no agent harnesses found on PATH (checked: agy, claude, codex, pi)",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("stderr missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("missing env variable error is actionable", func(t *testing.T) {
		t.Setenv("ANTHROPIC_API_KEY", "")
		directory := t.TempDir()
		path := writeConfigFile(t, directory, "runner.yaml", "control_plane: http://127.0.0.1:1\ntoken_file: runner.token\nenv: [ANTHROPIC_API_KEY]\n")
		writeConfigFile(t, directory, "runner.token", "token\n")

		var stderr bytes.Buffer
		exitCode := Execute(t.Context(), []string{"runner", "start", "--config=" + path}, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
		if exitCode != 2 {
			t.Fatalf("exit code = %d, stderr = %q", exitCode, stderr.String())
		}
		for _, want := range []string{"ANTHROPIC_API_KEY", "runner.yaml", "login: true"} {
			if !strings.Contains(stderr.String(), want) {
				t.Fatalf("stderr missing %q:\n%s", want, stderr.String())
			}
		}
	})
}
