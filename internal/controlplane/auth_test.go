package controlplane

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestEveryRouteRequiresAValidToken(t *testing.T) {
	f := newFixture(t)
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api" + runnerv1.ConnectProcedure},
		{http.MethodPost, "/api" + runnerv1.ExchangeProcedure},
		{http.MethodPost, "/api" + runnerv1.RefreshTokenProcedure},
		{http.MethodGet, "/api/jidoka.v1.RunnerService/ListRunners?encoding=json&message=%7B%7D"},
		{http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner"},
		{http.MethodPost, "/api/jidoka.v1.RunService/ListRunEvents"},
		{http.MethodPost, "/api/jidoka.v1.RunService/GetRunOutput"},
		{http.MethodPost, "/api/jidoka.v1.RunService/GetRunPatch"},
		{http.MethodPost, "/api/jidoka.v1.JobService/CreateJob"},
		{http.MethodPost, "/api/jidoka.v1.JobService/ListJobs"},
		{http.MethodPost, "/api/jidoka.v1.JobService/GetJob"},
		{http.MethodPost, "/api/jidoka.v1.JobService/CancelJob"},
		{http.MethodPost, "/api/jidoka.v1.JobService/RerunJob"},
		{http.MethodPost, "/api/jidoka.v1.JobService/ApproveGate"},
		{http.MethodPost, "/api/jidoka.v1.JobService/DenyGate"},
		{http.MethodPost, "/api/jidoka.v1.JobService/DeleteJob"},
		{http.MethodPost, "/api/jidoka.v1.InsightsService/GetLedger"},
		{http.MethodPost, "/api/jidoka.v1.IdentityService/SignOut"},
		{http.MethodPost, "/api/jidoka.v1.SetupService/ListRepositories"},
		{http.MethodPost, "/api/jidoka.v1.AutomationService/ListAutomations"},
		{http.MethodPost, "/api/jidoka.v1.AutomationService/CreateAutomation"},
		{http.MethodPost, "/api/jidoka.v1.AutomationService/UpdateAutomation"},
		{http.MethodPost, "/api/jidoka.v1.AutomationService/DeleteAutomation"},
		{http.MethodPost, "/api/jidoka.v1.AutomationService/RunAutomation"},
		{http.MethodPost, "/api/jidoka.v1.PipelineService/ListPipelines"},
		{http.MethodPost, "/api/jidoka.v1.PipelineService/Reload"},
		{http.MethodPost, "/api/jidoka.v1.AgentService/ListAgents"},
		{http.MethodPost, "/mcp"},
	} {
		for _, token := range []string{"", "wrong"} {
			response, body := f.call(t, route.method, route.path, token, struct{}{})
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s %s with %q = %d: %s", route.method, route.path, token, response.StatusCode, body)
			}
		}
	}
}

func (f *fixture) signInCookie(t *testing.T, token string) *http.Cookie {
	t.Helper()
	_, cookie, err := f.signIn(t, token)
	if err != nil {
		t.Fatalf("sign in failed: %v", err)
	}
	if cookie == nil {
		t.Fatal("sign in returned no session cookie")
	}
	return cookie
}

func (f *fixture) withCookie(t *testing.T, method, path, value string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, f.http.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: value})
	response, err := f.http.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response
}

func findCookie(response *http.Response) *http.Cookie {
	for _, cookie := range response.Cookies() {
		if cookie.Name == sessionCookie || cookie.Name == secureSessionCookie {
			return cookie
		}
	}
	return nil
}

func TestSignInSetsAnOpaqueSessionCookie(t *testing.T) {
	f := newFixture(t)
	response, cookie, err := f.signIn(t, f.token)
	if err != nil || response.Msg.TokenName != "runner-1" {
		t.Fatalf("response = %v, err = %v", response, err)
	}
	if cookie == nil || cookie.Name != sessionCookie || !strings.HasPrefix(cookie.Value, identity.SessionPrefix) || cookie.Value == f.token {
		t.Fatalf("cookie = %+v", cookie)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure || cookie.Path != "/" || cookie.Domain != "" || cookie.MaxAge != int(sessionMaxAge.Seconds()) {
		t.Fatalf("cookie attributes = %+v", cookie)
	}
	if got := f.withCookie(t, http.MethodGet, listJobsPath, cookie.Value); got.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", got.StatusCode)
	}
	// Stuffing the raw bearer token directly into the session cookie must not work.
	if got := f.withCookie(t, http.MethodGet, listJobsPath, f.token); got.StatusCode != http.StatusUnauthorized {
		t.Fatalf("raw token in cookie = %d, want 401", got.StatusCode)
	}
}

func TestSignInCookieIsSecureUnderTLS(t *testing.T) {
	f := newFixture(t)
	f.server.config.Server.TLSCert = "cert.pem"
	_, cookie, err := f.signIn(t, f.token)
	if err != nil || cookie == nil || !cookie.Secure || cookie.Name != secureSessionCookie {
		t.Fatalf("cookie = %+v, err = %v, want Secure __Host- cookie", cookie, err)
	}
}

// Over a public https URL the cookie is the __Host- one, and a plain cookie
// name is used for plain http, so a sign-in never sets the wrong one.
func TestSignInCookieNameFollowsThePublicURL(t *testing.T) {
	for _, test := range []struct {
		publicURL string
		name      string
		secure    bool
	}{
		{"https://jidoka.example.com", secureSessionCookie, true},
		{"http://127.0.0.1:7331", sessionCookie, false},
		{"", sessionCookie, false},
	} {
		f := newFixture(t)
		f.server.config.Server.PublicURL = test.publicURL
		_, cookie, err := f.signIn(t, f.newToken(t, "alice", identity.RoleOperator))
		if err != nil || cookie == nil || cookie.Name != test.name || cookie.Secure != test.secure {
			t.Errorf("public_url %q: cookie = %+v, err = %v, want %s secure=%v", test.publicURL, cookie, err, test.name, test.secure)
		}
	}
}

func TestSessionCookieIsSecureWhenRequestUsesTLSWithoutConfigTLSCert(t *testing.T) {
	f := newFixture(t)
	tlsServer := httptest.NewTLSServer(f.server.Handler())
	t.Cleanup(tlsServer.Close)
	client := jidokav1connect.NewIdentityServiceClient(tlsServer.Client(), tlsServer.URL+"/api")

	response, err := client.SignIn(t.Context(), connect.NewRequest(&jidokav1.SignInRequest{Token: f.token}))
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookieIn(response.Header())
	if cookie == nil || !cookie.Secure || cookie.Name != secureSessionCookie {
		t.Fatalf("sign-in cookie over TLS = %+v, want Secure __Host- cookie", cookie)
	}

	signOut := connect.NewRequest(&jidokav1.SignOutRequest{})
	asSession(signOut, cookie)
	signedOut, err := client.SignOut(t.Context(), signOut)
	if err != nil {
		t.Fatal(err)
	}
	cleared := sessionCookieIn(signedOut.Header())
	if cleared == nil || !cleared.Secure || cleared.Name != secureSessionCookie || cleared.MaxAge >= 0 {
		t.Fatalf("sign-out cookie over TLS = %+v, want Secure __Host- cookie and cleared", cleared)
	}
}

func TestSignInRejectsABadToken(t *testing.T) {
	f := newFixture(t)
	response, cookie, err := f.signIn(t, "wrong")
	if codeOf(err) != connect.CodeUnauthenticated || cookie != nil || response != nil {
		t.Fatalf("err = %v, cookie = %+v", err, cookie)
	}
}

func TestSignOutClearsAndRevokesTheSession(t *testing.T) {
	f := newFixture(t)
	signedIn := f.signInCookie(t, f.token)
	request := asSession(connect.NewRequest(&jidokav1.SignOutRequest{}), signedIn)
	response, err := f.identityClient().SignOut(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookieIn(response.Header())
	if cookie == nil || cookie.Value != "" || cookie.MaxAge >= 0 || !cookie.HttpOnly || cookie.Path != "/" {
		t.Fatalf("cookie = %+v", cookie)
	}
	// Reusing the revoked session cookie must fail.
	if got := f.withCookie(t, http.MethodGet, listJobsPath, signedIn.Value); got.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked session still worked: %d", got.StatusCode)
	}
}

func TestRevokingATokenEndsItsSignIn(t *testing.T) {
	f := newFixture(t)
	signedIn := f.signInCookie(t, f.token)
	if err := f.identity.RevokeToken(t.Context(), "runner-1"); err != nil {
		t.Fatal(err)
	}
	if got := f.withCookie(t, http.MethodGet, listJobsPath, signedIn.Value); got.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", got.StatusCode)
	}
	if response, _ := f.call(t, http.MethodGet, listJobsPath, f.token, nil); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

// A browser session a token signed in ends when the control plane restarts
// with token sign-in turned off. The token itself still works as a bearer.
func TestTurningTokenSignInOffEndsTheSessionsTokensSignedIn(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	token, err := stores.Identity.CreateToken(t.Context(), "alice", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	serve := func(cfg config.Config) *fixture {
		server, err := New(cfg, stores, testFactory(), "v1.2.3", io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		web := httptest.NewServer(server.Handler())
		t.Cleanup(web.Close)
		return &fixture{server: server, store: stores.Jobs, runs: stores.Runs, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token}
	}
	signedIn := serve(testConfig()).signInCookie(t, token)

	off := testConfig()
	disabled := true
	off.Auth.DisableTokenSignin = &disabled
	restarted := serve(off)
	if _, err := restarted.me("", signedIn); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a token's session after token sign-in was turned off: err = %v", err)
	}
	if _, err := restarted.me(token, nil); err != nil {
		t.Fatalf("the token as a bearer: %v", err)
	}
}

// GetMe says who is calling: a token by its name, and how it came.
func TestGetMeNamesTheTokenAndHowItSignedIn(t *testing.T) {
	f := newFixture(t)
	me, err := f.me(f.token, nil)
	if err != nil || me.GetTokenName() != "runner-1" || me.GetUser() != nil || me.Version != "v1.2.3" || me.Role != jidokav1.UserRole_USER_ROLE_ADMIN {
		t.Fatalf("me = %v, err = %v", me, err)
	}
	cookie := f.signInCookie(t, f.token)
	me, err = f.me("", cookie)
	if err != nil || me.GetTokenName() != "runner-1" || me.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_TOKEN {
		t.Fatalf("me with a cookie = %v, err = %v", me, err)
	}
	if _, err := f.me("", nil); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("me with nothing = %v", err)
	}
}

// GetAuthStatus is the one call a signed-out page makes. It says how to sign in,
// and whether the browser already has.
func TestGetAuthStatusSaysHowToSignInAndWhetherYouHave(t *testing.T) {
	f := newFixture(t)
	status := func(token string) *connect.Response[jidokav1.GetAuthStatusResponse] {
		t.Helper()
		response, err := f.identityClient().GetAuthStatus(t.Context(), withToken(connect.NewRequest(&jidokav1.GetAuthStatusRequest{}), token))
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	signedOut := status("")
	if signedOut.Msg.Authenticated || !slices.Equal(signedOut.Msg.Methods, []jidokav1.AuthMethod{jidokav1.AuthMethod_AUTH_METHOD_TOKEN}) || signedOut.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("signed out = %v, Cache-Control = %q", signedOut.Msg, signedOut.Header().Get("Cache-Control"))
	}
	if !status(f.token).Msg.Authenticated {
		t.Fatal("a valid token is not authenticated")
	}
	if status("wrong").Msg.Authenticated {
		t.Fatal("a wrong token is authenticated")
	}
}
