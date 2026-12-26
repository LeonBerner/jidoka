package controlplane_test

import (
	"bufio"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/web"
)

const (
	getServer   = "/api/tsune.v1.ServerService/GetServer"
	inQuery     = "?encoding=json&message=%7B%7D"
	forgeAPI    = "/forge/forgejo.test/api/v1/repos/owner/app/pulls"
	forgeClone  = "/forge/forgejo.test/owner/app.git/info/refs?service=git-upload-pack"
	otherOrigin = "https://other.example"
)

var runnerProcedures = []string{runnerv1.ConnectProcedure, runnerv1.ExchangeProcedure, runnerv1.RefreshTokenProcedure}

var fromAnotherOrigin = map[string]http.Header{
	"another origin":               {"Origin": {otherOrigin}},
	"another port of this machine": {"Origin": {"http://127.0.0.1:1"}},
	"an origin with no name":       {"Origin": {"null"}},
	"another site":                 {"Sec-Fetch-Site": {"cross-site"}},
	"another origin of this site":  {"Sec-Fetch-Site": {"same-site"}},
}

func callWith(t *testing.T, p *planetest.Plane, by *planetest.Client, method, path string, header http.Header) planetest.Answer {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, p.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header = header.Clone()
	if method == http.MethodPost {
		request.Body = io.NopCloser(strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
	}
	return by.Do(t, request)
}

func refusedAsCrossOrigin(answer planetest.Answer) bool {
	return answer.Status == http.StatusForbidden && strings.Contains(answer.Body, "cross-origin")
}

func TestNoMethodAnswersAPageOfAnotherOrigin(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.Stores.Identity.SetSignInAttempts(100_000)
	callers := map[string]*planetest.Client{
		"no credential": p.Anyone(),
		"a token":       p.Operator,
		"a session":     p.SignIn(t, p.Operator.Token),
	}
	methods := planetest.Methods()
	for from, header := range fromAnotherOrigin {
		for name, caller := range callers {
			t.Run(name+" from "+from, func(t *testing.T) {
				var answered []string
				for _, method := range methods {
					for verb, path := range map[string]string{http.MethodPost: planetest.PathOf(method), http.MethodGet: planetest.PathOf(method) + inQuery} {
						if !refusedAsCrossOrigin(callWith(t, p, caller, verb, path, header)) {
							answered = append(answered, verb+" "+string(method.Name()))
						}
					}
				}
				if len(answered) != 0 {
					slices.Sort(answered)
					t.Errorf("%d of %d calls got past the check of the origin: %s", len(answered), 2*len(methods), strings.Join(answered, ", "))
				}
			})
		}
	}
}

func TestAReadFromAnotherSiteIsRefusedThroughTheProxy(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	for site, want := range map[string]int{"cross-site": http.StatusForbidden, "same-origin": http.StatusOK} {
		r := httptest.NewRequest(http.MethodGet, listJobs, nil)
		r.Host, r.RemoteAddr = "127.0.0.1", "10.0.0.2:4000"
		r.Header = named("X-Forwarded-Email", "alice@example.com", proxySecret)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		if b.handler.ServeHTTP(w, r); w.Code != want {
			t.Errorf("a %s read = %d, want %d", site, w.Code, want)
		}
	}
}

func TestTheRunnerProtocolRefusesAPageOfAnotherOrigin(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.WithToken(p.NewRunner(t, "runner-1").Token)
	if answer := runner.Post(t, planetest.ExchangePath, struct{}{}); answer.Status != http.StatusOK {
		t.Fatalf("a runner, which names no origin, got %d: %s", answer.Status, answer.Body)
	}
	for from, header := range fromAnotherOrigin {
		for _, procedure := range runnerProcedures {
			if answer := callWith(t, p, runner, http.MethodPost, "/api"+procedure, header); !refusedAsCrossOrigin(answer) {
				t.Errorf("%s from %s = %d: %s, want a refusal of the origin", procedure, from, answer.Status, answer.Body)
			}
		}
	}
}

func TestAReadOfAForgeIsRefusedToAPageOfAnotherOrigin(t *testing.T) {
	forgejo := newForgejo(t)
	p := planetest.Start(t, planetest.Options{Config: onForgejo(forgejo)})
	boss := p.NewTeam(t).Admin
	forgejo.AddAccount("bossy")
	link(t, p, boss, "bossy")
	secret := newForgeToken(t, p, boss, "forgejo.test/owner/app")
	asGit := func(header http.Header) http.Header {
		request := http.Request{Header: header.Clone()}
		request.SetBasicAuth("tsune", secret)
		return request.Header
	}
	if answer := p.WithToken(secret).Get(t, forgeAPI); answer.Status != http.StatusOK {
		t.Fatalf("a helper, which names no origin, got %d: %s", answer.Status, answer.Body)
	}
	if answer := callWith(t, p, p.Anyone(), http.MethodGet, forgeAPI, asGit(http.Header{})); answer.Status != http.StatusOK {
		t.Fatalf("git, which names no origin, got %d: %s", answer.Status, answer.Body)
	}
	before := len(forgejo.Calls())
	for from, header := range fromAnotherOrigin {
		for name, answer := range map[string]planetest.Answer{
			"a token":    callWith(t, p, p.WithToken(secret), http.MethodGet, forgeAPI, header),
			"a password": callWith(t, p, p.Anyone(), http.MethodGet, forgeAPI, asGit(header)),
		} {
			if !refusedAsCrossOrigin(answer) {
				t.Errorf("a read with %s from %s = %d, want a refusal of the origin", name, from, answer.Status)
			}
		}
	}
	if calls := forgejo.Calls()[before:]; len(calls) != 0 {
		t.Errorf("the refused reads reached the forge %d times, first with %s", len(calls), calls[0])
	}
}

func TestAPreflightAllowsNoOtherOrigin(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for _, path := range []string{getServer, "/api/tsune.v1.JobService/ListJobs", planetest.ExchangePath, forgeAPI} {
		answer := callWith(t, p, p.Anyone(), http.MethodOptions, path, http.Header{
			"Origin": {otherOrigin}, "Access-Control-Request-Method": {http.MethodPost}, "Access-Control-Request-Headers": {"authorization"},
		})
		if answer.Status < http.StatusBadRequest || answer.Header.Get("Access-Control-Allow-Origin") != "" || answer.Header.Get("Access-Control-Allow-Headers") != "" {
			t.Errorf("a preflight of %s = %d %v", path, answer.Status, answer.Header)
		}
	}
}

func TestTheWebAppCallsTheAPIFromItsOwnOrigin(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: onPublicURL})
	browser := p.WithSession(signIn(t, p, p.Operator.Token))
	for name, header := range map[string]http.Header{
		"the page":                            {"Origin": {p.URL}, "Sec-Fetch-Site": {"same-origin"}},
		"the page over plain HTTP":            {"Origin": {p.URL}},
		"a page behind a proxy that names us": {"Origin": {publicURL}, "Sec-Fetch-Site": {"same-origin"}},
		"the address bar":                     {"Sec-Fetch-Site": {"none"}},
	} {
		if answer := callWith(t, p, browser, http.MethodPost, "/api/tsune.v1.JobService/ListJobs", header); answer.Status != http.StatusOK {
			t.Errorf("a POST from %s = %d: %s", name, answer.Status, answer.Body)
		}
		if answer := callWith(t, p, browser, http.MethodGet, listJobs, header); answer.Status != http.StatusOK {
			t.Errorf("a GET from %s = %d: %s", name, answer.Status, answer.Body)
		}
	}
}

var followedALink = http.Header{"Sec-Fetch-Site": {"cross-site"}, "Sec-Fetch-Mode": {"navigate"}, "Sec-Fetch-Dest": {"document"}}

func TestGitHubSendsAPersonBackFromItsOwnSite(t *testing.T) {
	p, github := startWithGitHubSignIn(t, "github-id:42")
	github.AddAccount(42, "alice")
	github.SignsIn(42, "alice")
	started := callWith(t, p, p.Anyone(), http.MethodGet, "/auth/github/start", followedALink)
	target, err := url.Parse(started.Header.Get("Location"))
	if err != nil || started.Status != http.StatusFound {
		t.Fatalf("start = %d: %s, err = %v", started.Status, started.Body, err)
	}
	browser := p.WithSession(oauthCookieIn(t, started.Header))
	back := "/auth/github/callback?code=code123&state=" + url.QueryEscape(target.Query().Get("state"))
	answer := callWith(t, p, browser, http.MethodGet, back, followedALink)
	if answer.Status != http.StatusFound || answer.Header.Get("Location") != "/" || sessionIn(answer.Header) == nil {
		t.Fatalf("callback = %d to %q: %s, want a session", answer.Status, answer.Header.Get("Location"), answer.Body)
	}
}

func TestALinkOnAnotherSiteOpensTheWebApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for _, path := range []string{"/", "/healthz"} {
		if answer := callWith(t, p, p.Anyone(), http.MethodGet, path, followedALink); answer.Status != http.StatusOK {
			t.Errorf("%s = %d: %s", path, answer.Status, answer.Body)
		}
	}
}

var (
	ourHosts = []string{
		"tsune.example.com", "TSUNE.EXAMPLE.COM", "tsune.example.com:8080",
		"localhost:8080", "127.0.0.1:8080", "[::1]:8080",
		"10.0.0.5:8080", "10.0.0.5", "203.0.113.7:8080", "[2001:db8::7]:8080", "[2001:db8::7]",
	}
	otherHosts = []string{
		"tsune.alias.example", "tsune.alias.example:8080", "tsune", "",
		"tsune.example.com.other.example", "other-tsune.example.com", "10.0.0.5.other.example:8080", "localhost.other.example",
	}
)

type hosted struct {
	handler          http.Handler
	operator, runner string
}

func servedOn(t *testing.T, listen string) hosted {
	t.Helper()
	server, stores := newServer(t, func(settings *config.Config) {
		onPublicURL(settings)
		settings.Server.Listen = listen
	}, io.Discard)
	tokenOf := func(role string) string {
		secret, err := stores.Identity.CreateToken(t.Context(), role, role)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	return hosted{server.Handler(controlplane.RoleAll), tokenOf(identity.RoleOperator), tokenOf(identity.RoleRunner)}
}

func (h hosted) call(method, path, host, secret string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	if method == http.MethodPost {
		request = httptest.NewRequest(method, path, strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
	}
	request.Host = host
	if secret != "" {
		request.Header.Set("Authorization", "Bearer "+secret)
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	return recorder
}

func TestATokenWorksOnlyUnderOurNameOrAnAddress(t *testing.T) {
	h := servedOn(t, "0.0.0.0:8080")
	for _, host := range ourHosts {
		if answer := h.call(http.MethodGet, listJobs, host, h.operator); answer.Code != http.StatusOK {
			t.Errorf("Host %q = %d: %s, want 200", host, answer.Code, answer.Body)
		}
	}
	for _, host := range otherHosts {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if answer := h.call(method, listJobs, host, h.operator); answer.Code != http.StatusMisdirectedRequest || !strings.Contains(answer.Body.String(), "server.public_url") {
				t.Errorf("%s with Host %q = %d: %.80s, want 421 that names server.public_url", method, host, answer.Code, answer.Body)
			}
		}
	}
}

func TestARunnerTokenWorksOnlyUnderOurNameOrAnAddress(t *testing.T) {
	h := servedOn(t, "0.0.0.0:8080")
	for _, host := range ourHosts {
		if answer := h.call(http.MethodPost, planetest.ExchangePath, host, h.runner); answer.Code != http.StatusOK {
			t.Errorf("Host %q = %d: %s, want 200", host, answer.Code, answer.Body)
		}
	}
	for _, host := range otherHosts {
		for _, procedure := range runnerProcedures {
			if answer := h.call(http.MethodPost, "/api"+procedure, host, h.runner); answer.Code != http.StatusMisdirectedRequest {
				t.Errorf("%s with Host %q = %d, want 421", procedure, host, answer.Code)
			}
		}
	}
}

func TestARunnerThatUsesAnotherNameLogsWhatToFix(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:8080", "127.0.0.1:8080"} {
		t.Run(listen, func(t *testing.T) {
			h := servedOn(t, listen)
			underAnotherName := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Host = "tsune.alias.example"
				h.handler.ServeHTTP(w, r)
			})
			log := logOfARunner(t, startHTTP2(t, underAnotherName).URL, h.runner)
			if !log.Scan() || !strings.Contains(log.Text(), "server.public_url") {
				t.Errorf("log = %q, want it to name server.public_url", log.Text())
			}
		})
	}
}

func startHTTP2(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetHTTP1(true)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	t.Cleanup(server.Close)
	return server
}

// logOfARunner ends after 20 seconds, and with the test.
func logOfARunner(t *testing.T, url, secret string) *bufio.Scanner {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	read, write := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- sdk.Run(ctx, sdk.Config{
			ControlPlane: url, Token: secret, DataDirectory: t.TempDir(), Log: write,
			Hello: runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "local", Slots: 1},
		}, nil)
		_ = write.Close()
	}()
	t.Cleanup(func() {
		stop()
		_ = read.Close()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	return bufio.NewScanner(read)
}

func TestACommandCanAskForTheRevisionWhereverItsTokenWorks(t *testing.T) {
	h := servedOn(t, "0.0.0.0:8080")
	for _, host := range ourHosts {
		if answer := h.call(http.MethodPost, getServer, host, ""); answer.Code != http.StatusOK {
			t.Errorf("GetServer with Host %q = %d: %s, want 200", host, answer.Code, answer.Body)
		}
	}
	for _, host := range otherHosts {
		if answer := h.call(http.MethodPost, getServer, host, ""); answer.Code != http.StatusMisdirectedRequest {
			t.Errorf("GetServer with Host %q = %d, want 421", host, answer.Code)
		}
	}
}

func TestAReadOfAForgeNeverAnswersUnderAnotherName(t *testing.T) {
	h := servedOn(t, "0.0.0.0:8080")
	for _, host := range otherHosts {
		read := h.call(http.MethodGet, forgeClone, host, h.operator)
		if location := read.Header().Get("Location"); read.Code != http.StatusTemporaryRedirect || location != publicURL+forgeClone {
			t.Errorf("a GET with Host %q = %d to %q, want it sent to %s", host, read.Code, location, publicURL)
		}
		if fetch := h.call(http.MethodPost, "/forge/forgejo.test/owner/app.git/git-upload-pack", host, h.operator); fetch.Code != http.StatusMisdirectedRequest {
			t.Errorf("a POST with Host %q = %d, want 421", host, fetch.Code)
		}
	}
}

func TestOnLoopbackATokenOpensNoOtherHost(t *testing.T) {
	h := servedOn(t, "127.0.0.1:8080")
	for host, want := range map[string]int{
		"tsune.example.com": http.StatusOK, "127.0.0.1:8080": http.StatusOK, "localhost:8080": http.StatusOK,
		"tsune.example.com:8080": http.StatusMisdirectedRequest, "10.0.0.5:8080": http.StatusMisdirectedRequest, "tsune.alias.example": http.StatusMisdirectedRequest,
	} {
		if answer := h.call(http.MethodGet, listJobs, host, h.operator); answer.Code != want {
			t.Errorf("Host %q = %d, want %d", host, answer.Code, want)
		}
	}
}

func TestOnlyThePublicMethodsAnswerWithoutACredential(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for _, method := range planetest.Methods() {
		if _, public := publicAnswers[string(method.FullName())]; public {
			continue
		}
		for name, answer := range map[string]planetest.Answer{
			"POST": p.Anyone().Post(t, planetest.PathOf(method), struct{}{}),
			"GET":  p.Anyone().Get(t, planetest.PathOf(method)+inQuery),
		} {
			if answer.Status != http.StatusUnauthorized || answer.Field("code") != "unauthenticated" {
				t.Errorf("%s %s = %d: %s, want 401", name, method.FullName(), answer.Status, answer.Body)
			}
		}
	}
	for _, procedure := range runnerProcedures {
		if answer := p.Anyone().Post(t, "/api"+procedure, struct{}{}); answer.Status != http.StatusUnauthorized {
			t.Errorf("%s = %d: %s, want 401", procedure, answer.Status, answer.Body)
		}
	}
}

func TestOnlyTheOpenRoutesAnswerWithoutACredential(t *testing.T) {
	const testedByMethod = -1
	routes := map[string]map[string]int{
		`"GET /healthz"`:                             {"/healthz": http.StatusOK},
		`"GET /auth/github/start"`:                   {"/auth/github/start": http.StatusNotFound},
		`"GET /auth/github/callback"`:                {"/auth/github/callback": http.StatusNotFound},
		`forgeReadRoute`:                             {"/forge/": http.StatusUnauthorized, forgeAPI: http.StatusUnauthorized, forgeClone: http.StatusUnauthorized},
		`"/api" + path`:                              {"": testedByMethod},
		`"/api" + procedure`:                         {"": testedByMethod},
		`"/api" + runnerv1.ReplacedServicePath`:      {"/api" + runnerv1.ReplacedServicePath + "Exchange": http.StatusUnauthorized},
		`"/api" + runnerv1.ReplacedConnectProcedure`: {"/api" + runnerv1.ReplacedConnectProcedure: http.StatusUnauthorized},
		`"/"`: {
			"/": http.StatusOK, "/api": http.StatusNotFound, "/api/": http.StatusNotFound, "/auth/": http.StatusNotFound,
			"/metrics": http.StatusNotFound, "/debug/pprof/": http.StatusNotFound, "/config.yaml": http.StatusNotFound,
		},
	}
	if got, want := routesInTheCode(t), slices.Sorted(maps.Keys(routes)); !slices.Equal(got, want) {
		t.Errorf("the control plane has the routes %v, and this table has %v, so say here what a new route answers without a credential", got, want)
	}
	p := planetest.Start(t, planetest.Options{})
	for pattern, paths := range routes {
		for path, want := range paths {
			if want == testedByMethod {
				continue
			}
			if answer := p.Anyone().Get(t, path); answer.Status != want {
				t.Errorf("%s of %s = %d: %s, want %d", path, pattern, answer.Status, answer.Body, want)
			}
		}
	}
	files := web.Files()
	if err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path == "index.html" {
			return err
		}
		if answer := p.Anyone().Get(t, "/"+path); answer.Status != http.StatusOK {
			t.Errorf("/%s of the web app = %d", path, answer.Status)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func routesInTheCode(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			if method, ok := call.Fun.(*ast.SelectorExpr); ok && (method.Sel.Name == "Handle" || method.Sel.Name == "HandleFunc") {
				routes = append(routes, types.ExprString(call.Args[0]))
			}
			return true
		})
	}
	slices.Sort(routes)
	return slices.Compact(routes)
}
