package agentrunner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// fakeHosts is a model API and a forge on one HTTPS address, which this
// process's SSL_CERT_FILE trusts.
type fakeHosts struct {
	address string
	// keys is each key the model API was sent, and tokens each password the
	// forge was.
	keys, tokens chan string
	repository   string
	// answered, when set, runs after the model API reads a key.
	answered func()
}

func newFakeHosts(t *testing.T) *fakeHosts {
	t.Helper()
	hosts := &fakeHosts{keys: make(chan string, 64), tokens: make(chan string, 64)}
	root := t.TempDir()
	hosts.repository = filepath.Join(root, "owner", "repo.git")
	for _, args := range [][]string{{"init", "--quiet", "--bare", hosts.repository}, {"-C", hosts.repository, "config", "http.receivepack", "true"}} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=bot", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		hosts.keys <- r.Header.Get("X-Api-Key")
		if hosts.answered != nil {
			hosts.answered()
		}
		fmt.Fprintf(w, "you sent %s", r.Header.Get("X-Api-Key"))
	})
	mux.HandleFunc("/owner/repo.git/", func(w http.ResponseWriter, r *http.Request) {
		_, password, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		hosts.tokens <- password
		backend.ServeHTTP(w, r)
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	hosts.address = strings.TrimPrefix(server.URL, "https://")
	roots := filepath.Join(t.TempDir(), "roots.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", roots)
	return hosts
}

// The kinds of runner that keep credentials from their steps. A Kubernetes
// and an E2B runner give theirs to the step (SECURITY.md).
var keepers = map[string]func(t *testing.T, runnerConfig config.Runner) Executor{
	"local": func(t *testing.T, runnerConfig config.Runner) Executor {
		local, err := NewLocal(runnerConfig, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(local.Close)
		return local
	},
	"docker": func(t *testing.T, runnerConfig config.Runner) Executor {
		return keepingDocker(t, runnerConfig, "ghcr.io/leonberner/jidoka-runner:latest")
	},
	"real docker": func(t *testing.T, runnerConfig config.Runner) Executor {
		return keepingDocker(t, runnerConfig, useRealDocker(t))
	},
}

func keepingDocker(t *testing.T, runnerConfig config.Runner, image string) Executor {
	runnerConfig.Docker = &config.Docker{Image: image}
	docker, err := NewDocker(t.Context(), runnerConfig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(docker.Close)
	return docker
}

// These tests set SSL_CERT_FILE for the process, so they run one at a time,
// outside TestConformance.
func TestStepsUseCredentialsTheyCannotRead(t *testing.T) {
	const firstKey, secondKey, token = "model-key-3f1c", "model-key-9a7e", "forge-token-5d20"
	for name, build := range keepers {
		t.Run(name, func(t *testing.T) {
			hosts := newFakeHosts(t)
			data, keyFile := t.TempDir(), filepath.Join(t.TempDir(), "key")
			save := func(key string) {
				if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o600); err != nil {
					t.Error(err)
				}
			}
			save(firstKey)
			// The key changes once it has been used.
			hosts.answered = func() { save(secondKey) }
			executor := build(t, config.Runner{DataDirectory: data, Slots: 1, Credentials: []config.Credential{{Name: "MODEL_KEY", Hosts: []string{hosts.address}, File: keyFile}}})
			// The fake hosts are on a loopback address, which a container
			// reaches without the proxy.
			const proxied = "export NO_PROXY= no_proxy=\n"
			ask := fmt.Sprintf("%scurl -fsS -H \"x-api-key: $MODEL_KEY\" https://%s/v1/messages", proxied, hosts.address)
			request := conformanceRequest(
				// Encoded, so that masking cannot hide a key a step holds.
				runnerv1.Step{Name: "look", Run: "env | base64 | tr -d '\\n'"},
				runnerv1.Step{Name: "ask", Run: ask + " | base64"},
				runnerv1.Step{Name: "ask again", Run: ask},
				runnerv1.Step{Name: "push", Run: proxied + `git init --quiet . && git commit --quiet --allow-empty -m 'pushed through the proxy' && git push --quiet "https://` + hosts.address + `/owner/repo.git" HEAD:refs/heads/pushed`},
			)
			request.Repository = hosts.address + "/owner/repo"
			request.ForgeKind, request.ForgeAPIURL, request.ForgeToken = "forgejo", "https://"+hosts.address+"/api/v1", token
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateSucceeded {
				t.Fatalf("result = %+v", result)
			}
			for _, want := range []string{firstKey, secondKey} {
				if got := <-hosts.keys; got != want {
					t.Errorf("the model API got %q, want %q", got, want)
				}
			}
			if got := <-hosts.tokens; got != token {
				t.Errorf("the forge got %q, want the run's token", got)
			}
			if subject := remoteLog(t, hosts.repository, "pushed", "%s"); subject != "pushed through the proxy" {
				t.Errorf("pushed %q", subject)
			}
			printed := printedBySteps(t, data, request.RunID)
			environment, err := base64.StdEncoding.DecodeString(printed["look"])
			if err != nil {
				t.Fatal(err)
			}
			answer, err := base64.StdEncoding.DecodeString(strings.TrimSpace(printed["ask"]))
			if err != nil || !strings.HasPrefix(string(answer), "you sent jidoka-placeholder-") {
				t.Errorf("the step read %q, %v; want the placeholder in place of the key", answer, err)
			}
			held := map[string]string{}
			for line := range strings.Lines(string(environment)) {
				variable, value, _ := strings.Cut(strings.TrimSpace(line), "=")
				held[variable] = value
			}
			for _, variable := range []string{"MODEL_KEY", "JIDOKA_FORGE_TOKEN"} {
				if !placeholder.MatchString(held[variable]) {
					t.Errorf("a step holds %s=%q, want a placeholder", variable, held[variable])
				}
			}
			for where, text := range map[string]string{"a step's environment": string(environment), "the answer": string(answer), "the output": fmt.Sprint(printed)} {
				for _, secret := range []string{firstKey, secondKey, token} {
					if strings.Contains(text, secret) {
						t.Errorf("%s shows %s", where, secret)
					}
				}
			}
		})
	}
}

// printedBySteps is what each step of a run printed, from its event log.
func printedBySteps(t *testing.T, data, runID string) map[string]string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(data, "runs", runID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	printed, step := map[string]string{}, ""
	for line := range strings.Lines(string(body)) {
		var event runnerv1.RunEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Type == "step.started" {
			step = strings.TrimPrefix(event.Message, "name=")
		}
		output, err := base64.StdEncoding.DecodeString(event.Data)
		if err != nil {
			t.Fatal(err)
		}
		printed[step] += string(output)
	}
	return printed
}

// A run that came with a forge token starts each step with a new one from the
// control plane, and keeps the one it has when it can get none.
func TestTheProxySendsTheFreshForgeToken(t *testing.T) {
	hosts := newFakeHosts(t)
	asked := 0
	refresh := connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, func(_ context.Context, request *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
		if request.Header().Get("Authorization") != "Bearer runner-token" {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not the runner's token"))
		}
		if asked++; asked > 1 {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("no token now"))
		}
		return connect.NewResponse(&runnerv1.RefreshedToken{Token: "fresh-for-" + request.Msg.RunID}), nil
	}, connect.WithCodec(runnerv1.Codec{}))
	server := httptest.NewServer(http.StripPrefix("/api", refresh))
	t.Cleanup(server.Close)
	local, _ := newLocal(t, config.Runner{ControlPlane: server.URL, TokenFile: tokenFile(t)})
	list := "git ls-remote https://" + hosts.address + "/owner/repo.git"
	request := localRequest(runnerv1.Step{Name: "one", Run: list}, runnerv1.Step{Name: "two", Run: list})
	request.Repository = hosts.address + "/owner/repo"
	request.ForgeKind, request.ForgeToken = "forgejo", "first"
	if result := local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	close(hosts.tokens)
	for got := range hosts.tokens {
		if got != "fresh-for-"+localRun {
			t.Errorf("the forge got %q", got)
		}
	}
	if asked != 2 {
		t.Fatalf("asked for %d tokens", asked)
	}
}

func TestARunnerThatCannotReadACredentialDoesNotStart(t *testing.T) {
	runnerConfig := config.Runner{DataDirectory: t.TempDir(), Slots: 1, Credentials: []config.Credential{{Name: "MISSING_KEY", Hosts: []string{"api.example.com"}}}}
	if _, err := NewLocal(runnerConfig, io.Discard); err == nil || !strings.Contains(err.Error(), "MISSING_KEY is not set") {
		t.Fatalf("local: %v", err)
	}
	runnerConfig.Docker = &config.Docker{Image: "img:latest"}
	if _, err := NewDocker(t.Context(), runnerConfig, io.Discard); err == nil || !strings.Contains(err.Error(), "MISSING_KEY is not set") {
		t.Fatalf("docker: %v", err)
	}
}
