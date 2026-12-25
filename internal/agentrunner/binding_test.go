package agentrunner

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/LeonBerner/jidoka/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/kuberunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// echoHosts are HTTPS hosts that keep what each request says it is and the
// value that it carries.
type echoHosts struct {
	addresses map[string]string
	mu        sync.Mutex
	got       map[string]string
}

func newEchoHosts(t *testing.T, names ...string) *echoHosts {
	t.Helper()
	hosts := &echoHosts{addresses: map[string]string{}, got: map[string]string{}}
	var roots []byte
	for _, name := range names {
		server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			hosts.mu.Lock()
			defer hosts.mu.Unlock()
			hosts.got[strings.TrimPrefix(r.URL.Path, "/")+" at "+name] = r.Header.Get("X-Credential")
		}))
		t.Cleanup(server.Close)
		hosts.addresses[name] = strings.TrimPrefix(server.URL, "https://")
		roots = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	}
	// Every server of httptest has the same certificate.
	file := filepath.Join(t.TempDir(), "roots.pem")
	if err := os.WriteFile(file, roots, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", file)
	return hosts
}

func kubernetesKeeping(t *testing.T, credentials []config.Credential) sdk.Executor {
	t.Helper()
	_, runnerConfig := buildKubernetes(t, t.TempDir())
	runnerConfig.Env, runnerConfig.Credentials = nil, credentials
	for _, object := range (kuberunner.Connector{Config: *runnerConfig.Kubernetes, Credentials: credentials}).InstallObjects() {
		if object["kind"] != "Deployment" {
			continue
		}
		object["status"] = map[string]any{"availableReplicas": 1}
		body, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runnerConfig.Kubernetes.Context, "deployment"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	executor, err := NewKubernetes(runnerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return executor
}

// The local and Docker runners bind a run's placeholders in runner.Credentials,
// and the Kubernetes runner binds them in its registration.
func TestEveryRunnerBindsTheSamePlaceholdersToTheSameHosts(t *testing.T) {
	const modelKey, ownToken = "fixture-anthropic", "fixture-github"
	variables := []string{"ANTHROPIC_API_KEY", "JIDOKA_FORGE_TOKEN", "JIDOKA_FORGE_AGENT_TOKEN", "JIDOKA_FORGE_READ_TOKEN_0", "JIDOKA_FORGE_READ_TOKEN_1"}
	for name, test := range map[string]struct {
		kind, forge, agent string
		reads              [2]string
		// want is the value that each host gets for each variable. A host gets
		// no other request.
		want map[string]string
	}{
		"its own tokens": {
			kind: "forgejo", forge: "run-token-1a", agent: "agent-token-2b", reads: [2]string{"read-token-3c", "read-token-4d"},
			want: map[string]string{
				"ANTHROPIC_API_KEY at model":         modelKey,
				"JIDOKA_FORGE_TOKEN at forge":        "run-token-1a",
				"JIDOKA_FORGE_AGENT_TOKEN at forge":  "agent-token-2b",
				"JIDOKA_FORGE_READ_TOKEN_0 at forge": "read-token-3c",
				"JIDOKA_FORGE_READ_TOKEN_1 at other": "read-token-4d",
			},
		},
		"the runner's token": {
			kind: "github",
			want: map[string]string{
				"ANTHROPIC_API_KEY at model":         modelKey,
				"JIDOKA_FORGE_TOKEN at forge":        ownToken,
				"JIDOKA_FORGE_READ_TOKEN_0 at forge": ownToken,
				"JIDOKA_FORGE_READ_TOKEN_1 at other": ownToken,
			},
		},
	} {
		for _, kind := range []string{"local", "docker", "kubernetes"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				hosts := newEchoHosts(t, "model", "forge", "other")
				credentials := []config.Credential{{Name: "ANTHROPIC_API_KEY", Hosts: []string{hosts.addresses["model"]}}}
				var executor sdk.Executor
				if kind == "kubernetes" {
					executor = kubernetesKeeping(t, credentials)
				} else {
					executor = keepers[kind](t, config.Runner{DataDirectory: t.TempDir(), Slots: 1, Credentials: credentials})
				}

				held := filepath.Join(t.TempDir(), "held")
				script := "export NO_PROXY= no_proxy=\nenv | base64 > " + held + "\n"
				for _, variable := range variables {
					for _, address := range hosts.addresses {
						script += fmt.Sprintf("curl -sS -o /dev/null -H \"X-Credential: $%[1]s\" https://%[2]s/%[1]s\n", variable, address)
					}
				}
				request := conformanceRequest(runnerv1.Step{Name: "ask", Run: script})
				request.Repository, request.ForgeKind, request.ForgeToken, request.AgentToken = hosts.addresses["forge"]+"/owner/repo", test.kind, test.forge, test.agent
				for index, host := range []string{"forge", "other"} {
					request.Read = append(request.Read, runnerv1.ReadRepository{Repository: hosts.addresses[host] + "/acme/docs", ForgeKind: test.kind, Token: test.reads[index]})
				}
				if result := executor.Execute(t.Context(), request); result.State != runner.StateSucceeded {
					t.Fatalf("result = %+v", result)
				}

				maps.DeleteFunc(hosts.got, func(_, value string) bool { return value == "" })
				if !maps.Equal(hosts.got, test.want) {
					t.Errorf("the hosts got %v\nwant %v", hosts.got, test.want)
				}
				body, err := os.ReadFile(held)
				if err != nil {
					t.Fatal(err)
				}
				environment, err := base64.StdEncoding.DecodeString(string(body))
				if err != nil {
					t.Fatal(err)
				}
				seen := map[string]string{}
				for line := range strings.Lines(string(environment)) {
					variable, value, _ := strings.Cut(strings.TrimSpace(line), "=")
					if !slices.Contains(variables, variable) {
						continue
					}
					if other := seen[value]; other != "" || !placeholder.MatchString(value) {
						t.Errorf("a step holds %s=%q and %s has the same value", variable, value, other)
					}
					seen[value] = variable
				}
				if len(seen) != len(test.want) {
					t.Errorf("a step holds %d placeholders, want %d", len(seen), len(test.want))
				}
				for _, value := range test.want {
					if strings.Contains(string(environment), value) {
						t.Errorf("a step holds %s", value)
					}
				}
			})
		}
	}
}

func TestNoRunnerStartsARunThatCannotReadARepository(t *testing.T) {
	for _, target := range runnerTypes {
		t.Run(target.name, func(t *testing.T) {
			executor, _ := target.build(t, t.TempDir())
			ran := filepath.Join(t.TempDir(), "ran")
			request := conformanceRequest(runnerv1.Step{Name: "work", Run: "touch " + ran})
			request.Read = []runnerv1.ReadRepository{{Repository: "git.example.com/acme/docs", ForgeKind: "forgejo"}}
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateFailed || !strings.Contains(result.Error, "no token to read git.example.com/acme/docs") {
				t.Errorf("result = %+v", result)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Error("a step ran")
			}
		})
	}
}
