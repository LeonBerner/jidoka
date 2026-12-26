//go:build darwin || linux

package agentrunner

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runner"
)

type neighbour struct {
	address string
	asked   atomic.Int64
}

func newNeighbour(t *testing.T) *neighbour {
	t.Helper()
	made := &neighbour{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		made.asked.Add(1)
		if target := r.URL.Query().Get("to"); target != "" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		fmt.Fprint(w, "reached")
	}))
	t.Cleanup(server.Close)
	made.address = server.Listener.Addr().String()
	return made
}

func (n *neighbour) byName() string {
	_, port, _ := net.SplitHostPort(n.address)
	return "localhost:" + port
}

type stepProxy struct {
	credentials *runner.RunCredentials
	client      *http.Client
	proxy       *url.URL
}

func proxyOf(t *testing.T, local *Local, request runnerv1.RunRequest) stepProxy {
	t.Helper()
	credentials, err := local.openCredentials(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(credentials.Close)
	proxy, err := url.Parse(credentials.Access.Proxy)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(credentials.Access.Authority))
	return stepProxy{credentials, &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: roots}}}, proxy}
}

func (p stepProxy) get(t *testing.T, address string) (int, string) {
	t.Helper()
	response, err := p.client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func (p stepProxy) tunnel(t *testing.T, target string) (int, string) {
	t.Helper()
	conn, err := net.Dial("tcp", p.proxy.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	password, _ := p.proxy.User.Password()
	request.SetBasicAuth(p.proxy.User.Username(), password)
	request.Header.Set("Proxy-Authorization", request.Header.Get("Authorization"))
	request.Header.Del("Authorization")
	if err := request.Write(conn); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), request)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Status
}

func TestTheProxyOfASandboxedRunnerOpensOnlyReach(t *testing.T) {
	requireSandbox(t)
	opened, named, closed := newNeighbour(t), newNeighbour(t), newNeighbour(t)
	local, _ := newLocal(t, Settings{ControlPlane: "http://192.0.2.5:4711", Sandbox: Sandbox{Enabled: true, Reach: []string{opened.address, named.byName()}}})
	steps := proxyOf(t, local, localRequest())
	setup := stepProxy{credentials: local.credentials.OpenWithout()}
	t.Cleanup(setup.credentials.Close)
	setup.proxy, _ = url.Parse(setup.credentials.Access.Proxy)
	setup.client = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(setup.proxy)}}
	for who, proxy := range map[string]stepProxy{"a step": steps, "a setup": setup} {
		for _, target := range []string{opened.address, named.byName()} {
			if status, body := proxy.get(t, "http://"+target+"/"); status != http.StatusOK || body != "reached" {
				t.Errorf("%s, %s: %d %q", who, target, status, body)
			}
			if status, shown := proxy.tunnel(t, target); status != http.StatusOK {
				t.Errorf("%s, CONNECT %s: %q", who, target, shown)
			}
		}
		for _, target := range []string{closed.address, closed.byName(), opened.byName(), named.address} {
			host, port, _ := net.SplitHostPort(target)
			before := closed.asked.Load() + opened.asked.Load() + named.asked.Load()
			status, body := proxy.get(t, "http://"+target+"/")
			tunnelled, line := proxy.tunnel(t, target)
			if status != http.StatusForbidden || tunnelled != http.StatusForbidden || closed.asked.Load()+opened.asked.Load()+named.asked.Load() != before {
				t.Errorf("%s, %s: %d %q and CONNECT %q, want both refused", who, target, status, body, line)
			}
			for _, shown := range []string{body, line} {
				if !strings.Contains(shown, host) || !strings.Contains(shown, port) || !strings.Contains(shown, "sandbox.reach") {
					t.Errorf("%s, %s: the step gets %q, want the host, the port and sandbox.reach", who, target, strings.TrimSpace(shown))
				}
			}
		}
		if status, body := proxy.get(t, "http://"+opened.address+"/?to="+url.QueryEscape("http://"+closed.address+"/")); status != http.StatusForbidden || closed.asked.Load() != 0 {
			t.Errorf("%s, a redirect from an open host to a closed one: %d %q", who, status, body)
		}
	}
}

func TestTheForgeAndTheHostsOfCredentialsNeedNoReach(t *testing.T) {
	requireSandbox(t)
	hosts, closed := newEchoHosts(t, "model", "forge", "read"), newNeighbour(t)
	t.Setenv("MODEL_KEY", "fixture-model")
	local, _ := newLocal(t, Settings{Credentials: []runner.Credential{{Name: "MODEL_KEY", Hosts: []string{hosts.addresses["model"]}}}, Sandbox: Sandbox{Enabled: true}})
	request := localRequest()
	request.Repository, request.ForgeKind, request.ForgeToken = hosts.addresses["forge"]+"/owner/repo", "forgejo", "run-token"
	request.Read = []runnerv1.ReadRepository{{Repository: hosts.addresses["read"] + "/acme/docs", ForgeKind: "forgejo", Token: "read-token"}}
	steps := proxyOf(t, local, request)
	for _, name := range []string{"model", "forge", "read"} {
		if status, body := steps.get(t, "https://"+hosts.addresses[name]+"/asked"); status != http.StatusOK {
			t.Errorf("%s: %d %q", name, status, body)
		}
		hosts.mu.Lock()
		_, asked := hosts.got["asked at "+name]
		hosts.mu.Unlock()
		if !asked {
			t.Errorf("%s was not asked", name)
		}
		if status, body := steps.get(t, "http://"+hosts.addresses[name]+"/"); status != http.StatusForbidden {
			t.Errorf("%s over plain HTTP, which no credential names: %d %q", name, status, body)
		}
	}
	if status, body := steps.get(t, "http://"+closed.address+"/"); status != http.StatusForbidden || closed.asked.Load() != 0 {
		t.Errorf("another port of the same address: %d %q", status, body)
	}
}

func TestWithoutTheSandboxTheProxyRefusesNoAddress(t *testing.T) {
	open := newNeighbour(t)
	local, _ := newLocal(t, Settings{ControlPlane: "http://" + open.address})
	steps := proxyOf(t, local, localRequest())
	for _, target := range []string{open.address, open.byName()} {
		if status, body := steps.get(t, "http://"+target+"/"); status != http.StatusOK || body != "reached" {
			t.Errorf("%s: %d %q", target, status, body)
		}
		if status, shown := steps.tunnel(t, target); status != http.StatusOK {
			t.Errorf("CONNECT %s: %q", target, shown)
		}
	}
}

func TestASandboxedStepLearnsWhichSettingOpensAnAddress(t *testing.T) {
	s, closed := newSandboxedRunner(t, Sandbox{}, ""), newNeighbour(t)
	// Another NO_PROXY makes curl ask the proxy for an address of this machine.
	output := s.mustSucceed(t, "curl -sS --noproxy none.invalid http://"+closed.address+"/")
	host, port, _ := net.SplitHostPort(closed.address)
	if !strings.Contains(output, host) || !strings.Contains(output, port) || !strings.Contains(output, "sandbox.reach") || closed.asked.Load() != 0 {
		t.Fatalf("the step reads %q, and the address was asked %d times", output, closed.asked.Load())
	}
}

func variables(output string) map[string]string {
	held := map[string]string{}
	for line := range strings.Lines(output) {
		name, value, _ := strings.Cut(strings.TrimRight(line, "\n"), "=")
		held[name] = value
	}
	return held
}

func checkToolVariables(t *testing.T, who string, held map[string]string, direct ...string) {
	t.Helper()
	proxy, err := url.Parse(held["HTTPS_PROXY"])
	if err != nil || proxy.User == nil || !strings.HasPrefix(proxy.Host, "127.0.0.1:") {
		t.Fatalf("%s: HTTPS_PROXY=%q is not the proxy of the runner", who, held["HTTPS_PROXY"])
	}
	for _, name := range []string{"https_proxy", "HTTP_PROXY", "http_proxy"} {
		if held[name] != held["HTTPS_PROXY"] {
			t.Errorf("%s: %s=%q, want the proxy of the runner", who, name, held[name])
		}
	}
	if held["NODE_USE_ENV_PROXY"] != "1" {
		t.Errorf("%s: NODE_USE_ENV_PROXY=%q, want 1", who, held["NODE_USE_ENV_PROXY"])
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		var got []string
		for entry := range strings.SplitSeq(held[name], ",") {
			// Python reads the form with brackets, and Go and curl the other one.
			entry = strings.Trim(strings.TrimSpace(entry), "[]")
			// Node needs this form for the names below localhost.
			below := entry == ".localhost" && slices.Contains(direct, "localhost")
			if entry != "" && !below && !slices.Contains(got, entry) {
				got = append(got, entry)
			}
		}
		slices.Sort(got)
		slices.Sort(direct)
		if !slices.Equal(got, direct) {
			t.Errorf("%s: %s=%q, want %q", who, name, held[name], direct)
		}
	}
}

func useCompanyProxy(t *testing.T) {
	t.Helper()
	for name, value := range map[string]string{"HTTP_PROXY": "http://company:secret@proxy.example.test:3128", "HTTPS_PROXY": "http://company:secret@proxy.example.test:3128", "NO_PROXY": ".corp.example.test,192.0.2.0/24"} {
		t.Setenv(name, value)
		t.Setenv(strings.ToLower(name), value)
	}
}

func TestASandboxedStepGetsTheVariablesThatItsToolsNeed(t *testing.T) {
	useCompanyProxy(t)
	s := newSandboxedRunner(t, Sandbox{}, "")
	warm, err := runner.OpenWarmStore(s.data, "local", s.local.environment(environmentAllowlist))
	if err != nil {
		t.Fatal(err)
	}
	s.local.warm = warm
	step, setup := filepath.Join(s.output, "step"), filepath.Join(s.output, "setup")
	request := sandboxedRequest("env > " + quote(step))
	request.Repository, request.Vars = "", nil
	request.Warm = &runnerv1.Warm{Key: strings.Repeat("e", 64), Run: "env > " + quote(setup)}
	if result := s.local.Execute(t.Context(), request); result.State != runner.StateSucceeded || result.Warm != runnerv1.WarmBuilt {
		t.Fatalf("result = %+v", result)
	}
	for who, path := range map[string]string{"a step": step, "a setup": setup} {
		held := variables(readFile(t, path))
		if strings.Contains(fmt.Sprint(held), "company:secret") {
			t.Errorf("%s holds the password of the company proxy", who)
		}
		checkToolVariables(t, who, held, "localhost", "127.0.0.1", "0.0.0.0", "::1")
	}
}

func TestAStepAsksTheProxyForAForgeOnThisMachine(t *testing.T) {
	got := make(chan string, 8)
	forge := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r.Header.Get("Authorization") }))
	t.Cleanup(forge.Close)
	_, port, _ := net.SplitHostPort(forge.Listener.Addr().String())
	s := newSandboxedRunner(t, Sandbox{}, "")
	for host, direct := range map[string][]string{
		"127.0.0.1":     {"localhost", "0.0.0.0", "::1"},
		"git.localhost": {"127.0.0.1", "0.0.0.0", "::1"},
	} {
		t.Run(host, func(t *testing.T) {
			if host == "git.localhost" {
				if runtime.GOOS != "darwin" {
					t.Skip("the resolver may ask the network for a name below localhost")
				}
				if _, err := net.DefaultResolver.LookupHost(t.Context(), host); err != nil {
					t.Skipf("this version of macOS does not know a name below localhost: %v", err)
				}
			}
			address := host + ":" + port
			path := filepath.Join(s.output, "step")
			request := sandboxedRequest("env > " + quote(path) + "\ncurl -fsS -H \"Authorization: token $TSUNE_FORGE_TOKEN\" http://" + address + "/api/v1/user")
			request.Repository, request.ForgeKind, request.ForgeToken = address+"/owner/repo", "forgejo", "run-token"
			request.ForgeAPIURL = "http://" + address + "/api/v1"
			if result := s.local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
				t.Fatalf("result = %+v", result)
			}
			if token := <-got; token != "token run-token" {
				t.Errorf("the forge got %q, want the token of the run", token)
			}
			checkToolVariables(t, "a step", variables(readFile(t, path)), direct...)
		})
	}
}

func TestOnlyAHostThatGetsACredentialLosesItsDirectWay(t *testing.T) {
	requireSandbox(t)
	t.Setenv("MODEL_KEY", "fixture-model")
	open := func(t *testing.T, credentials []runner.Credential, change func(*runnerv1.RunRequest)) []string {
		local, _ := newLocal(t, Settings{Credentials: credentials, Sandbox: Sandbox{Enabled: true}})
		request := localRequest()
		request.Repository, request.ForgeKind, request.ForgeToken = "git.example.test/owner/repo", "forgejo", "run-token"
		if change != nil {
			change(&request)
		}
		opened, err := local.openCredentials(request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(opened.Close)
		return strings.Split(opened.Access.Direct, ",")
	}
	model := func(host string) []runner.Credential {
		return []runner.Credential{{Name: "MODEL_KEY", Hosts: []string{host}}}
	}
	for name, test := range map[string]struct {
		credentials []runner.Credential
		change      func(*runnerv1.RunRequest)
		lost        string
	}{
		"no host of this machine":             {},
		"names that only look like localhost": {credentials: model("notlocalhost.example.test"), change: func(r *runnerv1.RunRequest) { r.Repository = "localhost.example.test/owner/repo" }},
		"a forge below localhost":             {change: func(r *runnerv1.RunRequest) { r.Repository = "git.localhost:3000/owner/repo" }, lost: "localhost"},
		"a forge two names below localhost":   {change: func(r *runnerv1.RunRequest) { r.Repository = "a.git.localhost/owner/repo" }, lost: "localhost"},
		"an API below localhost":              {change: func(r *runnerv1.RunRequest) { r.ForgeAPIURL = "http://api.localhost:3000/api/v1" }, lost: "localhost"},
		"an API at localhost":                 {change: func(r *runnerv1.RunRequest) { r.ForgeAPIURL = "http://localhost:3000/api/v1" }, lost: "localhost"},
		"a repository to read below localhost": {change: func(r *runnerv1.RunRequest) {
			r.Read = []runnerv1.ReadRepository{{Repository: "docs.localhost:3000/acme/docs", ForgeKind: "forgejo", Token: "read-token"}}
		}, lost: "localhost"},
		"a credential below localhost": {credentials: model("model.localhost:8443"), lost: "localhost"},
		"a credential at 127.0.0.1":    {credentials: model("127.0.0.1:8443"), lost: "127.0.0.1"},
		"a credential at 0.0.0.0":      {credentials: model("0.0.0.0:8443"), lost: "0.0.0.0"},
	} {
		t.Run(name, func(t *testing.T) {
			direct := open(t, test.credentials, test.change)
			for _, host := range []string{"localhost", "127.0.0.1", "0.0.0.0", "::1"} {
				if got, want := slices.Contains(direct, host), host != test.lost; got != want {
					t.Errorf("NO_PROXY=%q: %s in it is %v, want %v", direct, host, got, want)
				}
			}
			if test.lost == "localhost" && slices.Contains(direct, ".localhost") {
				t.Errorf("NO_PROXY=%q sends a name below localhost around the proxy", direct)
			}
		})
	}
}

func TestWithoutTheSandboxAStepGetsNoNewVariable(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "NODE_USE_ENV_PROXY"} {
		t.Setenv(name, "")
	}
	local, _ := newLocal(t, Settings{Sandbox: Sandbox{Reach: []string{"forge.home:3000"}}})
	path := filepath.Join(t.TempDir(), "step")
	if result := local.Execute(t.Context(), localRequest(runnerv1.Step{Name: "look", Run: "env > " + quote(path)})); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	held := variables(readFile(t, path))
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "NODE_USE_ENV_PROXY"} {
		if value, set := held[name]; set {
			t.Errorf("a step holds %s=%q", name, value)
		}
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		if value, set := held[name]; !set || value != "" {
			t.Errorf("a step holds %s=%q, want it empty", name, value)
		}
	}
	if !strings.HasPrefix(held["HTTPS_PROXY"], "http://run:") {
		t.Errorf("a step holds HTTPS_PROXY=%q", held["HTTPS_PROXY"])
	}
}
