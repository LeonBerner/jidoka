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
	"time"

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
	// home is acme/home, which only homeToken reads and nobody writes to. It does
	// nothing on repository.
	home, homeCommit string
	// projects are acme/storefront, acme/payments and acme/secret, by name. One
	// token, projectsToken, reads the first two and nothing else, nobody writes to
	// them, and no token of a run reads acme/secret.
	projects map[string]string
	// answered, when set, runs after the model API reads a key.
	answered func()
}

func newFakeHosts(t *testing.T) *fakeHosts {
	t.Helper()
	const bare = "init --quiet --bare --initial-branch=main"
	hosts := &fakeHosts{keys: make(chan string, 64), tokens: make(chan string, 64), projects: map[string]string{}}
	root := t.TempDir()
	hosts.repository = filepath.Join(root, "owner", "repo.git")
	hosts.home = filepath.Join(root, "acme", "home.git")
	source := t.TempDir()
	commands := [][]string{
		append(strings.Fields(bare), hosts.repository), {"-C", hosts.repository, "config", "http.receivepack", "true"},
		append(strings.Fields(bare), hosts.home), {"-C", hosts.home, "config", "http.receivepack", "true"},
		{"init", "--quiet", "--initial-branch=main", source},
		{"-C", source, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "--quiet", "--allow-empty", "-m", "shared rules"},
		{"-C", source, "push", "--quiet", hosts.home, "main"},
	}
	for _, name := range []string{"storefront", "payments", "secret"} {
		project := filepath.Join(root, "acme", name+".git")
		hosts.projects[name] = project
		commands = append(commands,
			append(strings.Fields(bare), project), []string{"-C", project, "config", "http.receivepack", "true"},
			[]string{"-C", source, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "--quiet", "--allow-empty", "-m", "the code of " + name},
			[]string{"-C", source, "push", "--quiet", project, "main"},
		)
	}
	for _, args := range commands {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	hosts.homeCommit = remoteLog(t, hosts.home, "main", "%H")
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
	// readOnly serves a repository to the one token that reads it, and to no push.
	readOnly := func(name, token string) {
		mux.HandleFunc("/acme/"+name+".git/", func(w http.ResponseWriter, r *http.Request) {
			_, password, ok := r.BasicAuth()
			if !ok {
				w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			writes := strings.HasSuffix(r.URL.Path, "/git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack"
			if password != token || writes {
				http.Error(w, "this token may only read acme/"+name, http.StatusForbidden)
				return
			}
			backend.ServeHTTP(w, r)
		})
	}
	readOnly("home", homeToken)
	readOnly("storefront", projectsToken)
	readOnly("payments", projectsToken)
	readOnly("secret", "a token no run has")
	mux.HandleFunc("/owner/repo.git/", func(w http.ResponseWriter, r *http.Request) {
		_, password, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if password == homeToken || password == projectsToken {
			http.Error(w, "this token only reads other repositories", http.StatusForbidden)
			return
		}
		if password == agentToken {
			if strings.HasSuffix(r.URL.Path, "/git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack" {
				http.Error(w, "this token may only read owner/repo", http.StatusForbidden)
				return
			}
			backend.ServeHTTP(w, r)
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

const (
	homeToken     = "home-token-81be"
	projectsToken = "projects-token-3c7a"
	// agentToken reads owner/repo and pushes nothing, as the token the control
	// plane makes for a run's agents does.
	agentToken = "agent-token-6e91"
)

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
// control plane, and keeps the one it has when the control plane has none to
// give.
func TestTheProxySendsTheFreshForgeToken(t *testing.T) {
	hosts := newFakeHosts(t)
	asked := 0
	refresh := connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, func(_ context.Context, request *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
		if request.Header().Get("Authorization") != "Bearer runner-token" {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not the runner's token"))
		}
		if asked++; asked > 1 {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("no GitHub App is configured"))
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

// A step starts only when the control plane says the job may go on, so one it
// refuses never runs, with or without a token of its own.
func TestAStepTheControlPlaneRefusesDoesNotRun(t *testing.T) {
	asked := 0
	refresh := connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, func(context.Context, *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
		if asked++; asked > 1 {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("alice may only read it"))
		}
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no GitHub App is configured"))
	}, connect.WithCodec(runnerv1.Codec{}))
	server := httptest.NewServer(http.StripPrefix("/api", refresh))
	t.Cleanup(server.Close)
	local, _ := newLocal(t, config.Runner{ControlPlane: server.URL, TokenFile: tokenFile(t)})
	ran := filepath.Join(t.TempDir(), "pushed")
	result := local.Execute(t.Context(), localRequest(runnerv1.Step{Name: "build", Run: "true"}, runnerv1.Step{Name: "push", Run: "touch " + ran}))
	if result.State != runner.StateFailed || result.FailedStep != "push" || !strings.Contains(result.Error, "alice may only read it") {
		t.Fatalf("result = %+v, want the push step refused", result)
	}
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused step ran: %v", err)
	}
}

// The setup check runs without the control plane, so it asks for no leave.
func TestTheCheckAsksTheControlPlaneNothing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		t.Errorf("the check called %s", request.URL.Path)
	}))
	t.Cleanup(server.Close)
	runnerConfig := config.Runner{ControlPlane: server.URL, TokenFile: tokenFile(t)}
	local, _ := newLocal(t, runnerConfig)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var output strings.Builder
	if err := Check(t.Context(), local, runnerConfig, "owner/repo", &output); err != nil {
		t.Fatalf("%v: %s", err, output.String())
	}
}

// No answer is asked for again, and then is a refusal too.
func TestAStepWaitsForAnAnswerAndThenDoesNotStart(t *testing.T) {
	unavailable := connect.NewError(connect.CodeUnavailable, errors.New("the forge is down"))
	waits := []time.Duration{time.Millisecond, time.Millisecond}
	for _, test := range []struct {
		name    string
		answers []error
		asked   int
		reason  string
	}{
		{"let through", []error{nil}, 1, ""},
		{"no token to give", []error{connect.NewError(connect.CodeNotFound, errors.New("no app"))}, 1, ""},
		{"let through after a while", []error{unavailable, unavailable, nil}, 3, ""},
		{"never answered", []error{unavailable, unavailable, unavailable}, 3, "did not say whether this step may start"},
		{"refused", []error{connect.NewError(connect.CodePermissionDenied, errors.New("no write access"))}, 1, "no write access"},
		{"refused after a while", []error{unavailable, connect.NewError(connect.CodeFailedPrecondition, errors.New("the run ended"))}, 2, "the run ended"},
	} {
		t.Run(test.name, func(t *testing.T) {
			asked := 0
			err := mayStartStep(t.Context(), waits, func(context.Context) error {
				asked++
				return test.answers[asked-1]
			})
			if asked != test.asked || (err == nil) != (test.reason == "") || err != nil && !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("err = %v after %d asks, want %q after %d", err, asked, test.reason, test.asked)
			}
		})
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

// Every runner kind gives a run two tokens the forge tells apart: steps clone the
// home repository, push to the job's own and cannot push to the home, and
// neither token shows in what they print.
func TestARunReadsItsHomeRepositoryAndCannotWriteToIt(t *testing.T) {
	const token = "forge-token-5d20"
	for name, build := range map[string]func(*testing.T, string) (Executor, config.Runner){
		"local": buildLocal, "docker": buildDocker, "kubernetes": buildKubernetes, "e2b": buildE2B,
	} {
		t.Run(name, func(t *testing.T) {
			hosts := newFakeHosts(t)
			data := t.TempDir()
			executor, _ := build(t, data)
			// A local, Docker and Kubernetes run go through the proxy, which holds the
			// tokens, and a sandbox that holds them itself does not trust the fake forge.
			prepare := "export GIT_SSL_NO_VERIFY=1\n"
			if name != "e2b" {
				prepare = "export NO_PROXY= no_proxy=\n"
			}
			home := "https://" + hosts.address + "/acme/home.git"
			request := conformanceRequest(
				runnerv1.Step{Name: "clone", Run: prepare + `git clone --quiet "` + home + `" "$JIDOKA_HOME_REPO_DIR" && git -C "$JIDOKA_HOME_REPO_DIR" log -1 --format="%s at %H"`},
				runnerv1.Step{Name: "show", Run: `env; echo "$JIDOKA_HOME_REPO $JIDOKA_HOME_REPO_SHA"`},
				runnerv1.Step{Name: "push", Run: prepare + `git init --quiet . && git commit --quiet --allow-empty -m 'the work' && git push --quiet "https://` + hosts.address + `/owner/repo.git" HEAD:refs/heads/pushed`},
				runnerv1.Step{Name: "push home", Run: prepare + `if git push "` + home + `" HEAD:refs/heads/pushed 2>&1; then echo "pushed to the home"; exit 1; fi`},
			)
			request.Repository = hosts.address + "/owner/repo"
			request.ForgeKind, request.ForgeAPIURL, request.ForgeToken = "forgejo", "https://"+hosts.address+"/api/v1", token
			request.Read = []runnerv1.ReadRepository{{Repository: hosts.address + "/acme/home", Commit: hosts.homeCommit, Home: true, ForgeKind: "forgejo", ForgeAPIURL: "https://" + hosts.address + "/api/v1", Token: homeToken}}
			result := executor.Execute(t.Context(), request)
			printed := printedBySteps(t, data, request.RunID)
			if result.State != runner.StateSucceeded {
				t.Fatalf("result = %+v, printed = %q", result, printed)
			}
			if want := "shared rules at " + hosts.homeCommit; !strings.Contains(printed["clone"], want) {
				t.Errorf("the clone step printed %q, want %q", printed["clone"], want)
			}
			if want := hosts.address + "/acme/home " + hosts.homeCommit; !strings.Contains(printed["show"], want) {
				t.Errorf("steps see %q, want %q", printed["show"], want)
			}
			if !strings.Contains(printed["push home"], "403") {
				t.Errorf("pushing to the home printed %q, want the forge's 403", printed["push home"])
			}
			if subject := remoteLog(t, hosts.repository, "pushed", "%s"); subject != "the work" {
				t.Errorf("pushed %q", subject)
			}
			if branches, err := exec.Command("git", "-C", hosts.home, "for-each-ref", "--format=%(refname)").Output(); err != nil || strings.TrimSpace(string(branches)) != "refs/heads/main" {
				t.Errorf("the home has %q, %v; want main alone", branches, err)
			}
			for _, secret := range []string{token, homeToken} {
				if strings.Contains(fmt.Sprint(printed, result), secret) {
					t.Errorf("the run shows %s", secret)
				}
			}
		})
	}
}

// Every runner kind lets a run in a home repository read the projects that name
// it, which are private, with the one token their owner has: steps clone two of
// them, can push to neither, and get no credential for a third repository of the
// same owner that does not name the home. The steps are told which they may read
// and which were left out, and the token shows in nothing they print.
func TestARunInAHomeReadsItsProjectsAndCannotWriteToThem(t *testing.T) {
	const token = "forge-token-5d20"
	for name, build := range map[string]func(*testing.T, string) (Executor, config.Runner){
		"local": buildLocal, "docker": buildDocker, "kubernetes": buildKubernetes, "e2b": buildE2B,
	} {
		t.Run(name, func(t *testing.T) {
			hosts := newFakeHosts(t)
			data := t.TempDir()
			executor, _ := build(t, data)
			prepare := "export GIT_SSL_NO_VERIFY=1\n"
			if name != "e2b" {
				prepare = "export NO_PROXY= no_proxy=\n"
			}
			at := "https://" + hosts.address + "/acme/"
			request := conformanceRequest(
				runnerv1.Step{Name: "clone", Run: prepare + `for name in storefront payments; do git clone --quiet "` + at + `$name.git" "$JIDOKA_DIR/repositories/$name" && git -C "$JIDOKA_DIR/repositories/$name" log -1 --format="%s"; done`},
				runnerv1.Step{Name: "show", Run: `env; echo "may read $JIDOKA_READ_REPOS and not $JIDOKA_UNREADABLE_REPOS"`},
				runnerv1.Step{Name: "push", Run: prepare + `git init --quiet . && git commit --quiet --allow-empty -m 'the work'
for name in storefront payments; do if git push "` + at + `$name.git" HEAD:refs/heads/pushed 2>&1; then echo "pushed to $name"; exit 1; fi; done`},
				runnerv1.Step{Name: "other", Run: prepare + `if git ls-remote "` + at + `secret.git" 2>&1; then echo "read acme/secret"; exit 1; fi`},
			)
			request.Repository = hosts.address + "/owner/repo"
			api := "https://" + hosts.address + "/api/v1"
			request.ForgeKind, request.ForgeAPIURL, request.ForgeToken = "forgejo", api, token
			for _, project := range []string{"storefront", "payments"} {
				request.Read = append(request.Read, runnerv1.ReadRepository{Repository: hosts.address + "/acme/" + project, ForgeKind: "forgejo", ForgeAPIURL: api, Token: projectsToken})
			}
			request.Unreadable = []string{hosts.address + "/acme/hidden"}
			result := executor.Execute(t.Context(), request)
			printed := printedBySteps(t, data, request.RunID)
			if result.State != runner.StateSucceeded {
				t.Fatalf("result = %+v, printed = %q", result, printed)
			}
			if !strings.Contains(printed["clone"], "the code of storefront") || !strings.Contains(printed["clone"], "the code of payments") {
				t.Errorf("the clone step printed %q, want both projects", printed["clone"])
			}
			if want := "may read " + hosts.address + "/acme/storefront " + hosts.address + "/acme/payments and not " + hosts.address + "/acme/hidden"; !strings.Contains(printed["show"], want) {
				t.Errorf("steps see %q, want %q", printed["show"], want)
			}
			if strings.Count(printed["push"], "403") < 2 {
				t.Errorf("pushing to the projects printed %q, want the forge's 403 twice", printed["push"])
			}
			if strings.Contains(printed["other"], "refs/heads/main") {
				t.Errorf("a repository that does not name the home was read: %q", printed["other"])
			}
			for name, project := range hosts.projects {
				if branches, err := exec.Command("git", "-C", project, "for-each-ref", "--format=%(refname)").Output(); err != nil || strings.TrimSpace(string(branches)) != "refs/heads/main" {
					t.Errorf("%s has %q, %v; want main alone", name, branches, err)
				}
			}
			for _, secret := range []string{token, projectsToken} {
				if strings.Contains(fmt.Sprint(printed, result), secret) {
					t.Errorf("the run shows %s", secret)
				}
			}
		})
	}
}

// A linked job reads the branch of a sibling whose pull request is open, with
// the token that reads the sibling's project, and cannot push to it. Steps are
// told of the sibling.
func TestALinkedJobReadsASiblingsBranchAndCannotPushToIt(t *testing.T) {
	const branch = "jidoka/j_00112233445566aa"
	hosts := newFakeHosts(t)
	work := t.TempDir()
	for _, args := range [][]string{
		{"clone", "--quiet", hosts.projects["payments"], work},
		{"-C", work, "switch", "--quiet", "-c", branch},
		{"-C", work, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "--quiet", "--allow-empty", "-m", "return the currency"},
		{"-C", work, "push", "--quiet", "origin", branch},
	} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	data := t.TempDir()
	executor, _ := buildLocal(t, data)
	const prepare = "export NO_PROXY= no_proxy=\n"
	at := "https://" + hosts.address + "/acme/payments.git"
	request := conformanceRequest(
		runnerv1.Step{Name: "read", Run: prepare + `git clone --quiet --depth=1 --branch "` + branch + `" "` + at + `" "$JIDOKA_DIR/branches/payments" && git -C "$JIDOKA_DIR/branches/payments" log -1 --format=%s
echo "told $JIDOKA_SIBLINGS"`},
		runnerv1.Step{Name: "push", Run: prepare + `cd "$JIDOKA_DIR/branches/payments" && if git push origin "HEAD:refs/heads/` + branch + `-2" 2>&1; then echo pushed; exit 1; fi`},
	)
	request.Repository = hosts.address + "/acme/storefront"
	api := "https://" + hosts.address + "/api/v1"
	request.ForgeKind, request.ForgeAPIURL, request.ForgeToken = "forgejo", api, "storefront-token"
	request.Read = []runnerv1.ReadRepository{{Repository: hosts.address + "/acme/payments", ForgeKind: "forgejo", ForgeAPIURL: api, Token: projectsToken}}
	request.Siblings = []runnerv1.Sibling{{JobID: "j_00112233445566aa", Repository: hosts.address + "/acme/payments", Title: "Return the currency", State: "waiting", PullRequest: 9, PullRequestState: "open", Branch: branch}}
	result := executor.Execute(t.Context(), request)
	printed := printedBySteps(t, data, request.RunID)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v, printed = %q", result, printed)
	}
	if !strings.Contains(printed["read"], "return the currency") || !strings.Contains(printed["read"], `"branch":"`+branch+`"`) {
		t.Errorf("the read step printed %q, want the sibling's commit and the sibling", printed["read"])
	}
	if !strings.Contains(printed["push"], "403") {
		t.Errorf("pushing to the sibling's project printed %q, want the forge's 403", printed["push"])
	}
}

// A refreshed token to read the home goes to the proxy, as the run's own does.
// One the control plane leaves out stays as it was.
func TestTheProxySendsTheFreshTokenForTheHome(t *testing.T) {
	hosts := newFakeHosts(t)
	asked := 0
	refresh := connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, func(context.Context, *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
		fresh := &runnerv1.RefreshedToken{Token: "fresh"}
		if asked++; asked == 1 {
			fresh.Read = map[string]string{hosts.address + "/acme/home": homeToken}
		}
		return connect.NewResponse(fresh), nil
	}, connect.WithCodec(runnerv1.Codec{}))
	server := httptest.NewServer(http.StripPrefix("/api", refresh))
	t.Cleanup(server.Close)
	local, _ := newLocal(t, config.Runner{ControlPlane: server.URL, TokenFile: tokenFile(t)})
	list := "git ls-remote https://" + hosts.address + "/acme/home.git"
	request := localRequest(runnerv1.Step{Name: "one", Run: list}, runnerv1.Step{Name: "two", Run: list})
	request.Repository, request.ForgeKind, request.ForgeToken = hosts.address+"/owner/repo", "forgejo", "first"
	request.Read = []runnerv1.ReadRepository{{Repository: hosts.address + "/acme/home", Commit: hosts.homeCommit, Home: true, ForgeKind: "forgejo", Token: "expired"}}
	if result := local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
}

// An agent: step gets the token that only reads, so the forge refuses its push
// however it makes one, and it can still fetch. The steps around it keep the
// token that writes, as jidoka push needs.
func TestAnAgentReadsTheRepositoryAndCannotPushToIt(t *testing.T) {
	const token = "forge-token-5d20"
	hosts := newFakeHosts(t)
	data := t.TempDir()
	// The agent is what jidoka agent would start: it fetches, then tries to push.
	agent := filepath.Join(t.TempDir(), "jidoka")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\nexport NO_PROXY= no_proxy=\ngit fetch --quiet origin main && echo fetched\nif git push origin HEAD:refs/heads/by-agent 2>&1; then echo \"the agent pushed\"; exit 1; fi\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	local, err := NewLocal(config.Runner{DataDirectory: data, Slots: 1}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(local.Close)
	local.Jidoka = agent
	const proxied = "export NO_PROXY= no_proxy=\n"
	origin := "https://" + hosts.address + "/owner/repo.git"
	request := conformanceRequest(
		runnerv1.Step{Name: "seed", Run: proxied + `git init --quiet . && git commit --quiet --allow-empty -m 'the work' && git remote add origin "` + origin + `" && git push --quiet origin HEAD:refs/heads/main`},
		runnerv1.Step{Name: "agent", Run: "jidoka agent probe"},
		runnerv1.Step{Name: "publish", Run: proxied + `git push --quiet origin HEAD:refs/heads/published`},
	)
	request.Repository = hosts.address + "/owner/repo"
	request.ForgeKind, request.ForgeAPIURL = "forgejo", "https://"+hosts.address+"/api/v1"
	request.ForgeToken, request.AgentToken = token, agentToken
	result := local.Execute(t.Context(), request)
	printed := printedBySteps(t, data, request.RunID)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v, printed = %q", result, printed)
	}
	if !strings.Contains(printed["agent"], "fetched") || !strings.Contains(printed["agent"], "403") {
		t.Errorf("the agent printed %q, want a fetch and the forge's 403 on its push", printed["agent"])
	}
	if branches, err := exec.Command("git", "-C", hosts.repository, "for-each-ref", "--format=%(refname)").Output(); err != nil || strings.TrimSpace(string(branches)) != "refs/heads/main\nrefs/heads/published" {
		t.Errorf("the repository has %q, %v; want main and published alone", branches, err)
	}
	for _, secret := range []string{token, agentToken} {
		if strings.Contains(fmt.Sprint(printed, result), secret) {
			t.Errorf("the run shows %s", secret)
		}
	}
}
