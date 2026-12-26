package controlplane_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
)

const (
	listJobs    = "/api/tsune.v1.JobService/ListJobs?encoding=json&message=%7B%7D"
	signInPath  = "/api/tsune.v1.IdentityService/SignIn"
	createToken = "/api/tsune.v1.TokenService/CreateToken"
)

func onPublicURL(settings *config.Config) {
	settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = publicURL, true
}

func publicCall(handler http.Handler, method, path, token, body string) *http.Response {
	request := httptest.NewRequest(method, publicURL+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Result()
}

func TestProxyAwareHostCookieAndSecurityHeaders(t *testing.T) {
	server, stores := newServer(t, onPublicURL, io.Discard)
	token, err := stores.Identity.CreateToken(t.Context(), "alice", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	response := publicCall(server.Handler(controlplane.RoleAll), http.MethodPost, signInPath, "", `{"token":"`+token+`"}`)
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	cookie := sessionIn(response.Header)
	if cookie == nil || cookie.Name != secureSession || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("cookie = %+v, want __Host- Secure HttpOnly Lax Path=/", cookie)
	}
	if !strings.HasPrefix(cookie.Value, identity.SessionPrefix) {
		t.Fatalf("cookie value = %q, want mses_ prefix", cookie.Value)
	}
	if got := response.Header.Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=31536000") {
		t.Fatalf("HSTS = %q", got)
	}
	if got := response.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	csp := response.Header.Get("Content-Security-Policy")
	for _, want := range []string{"base-uri 'none'", "frame-ancestors 'none'", "https://avatars.githubusercontent.com", "blob:"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP missing %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "form-action") {
		t.Fatalf("CSP should not contain form-action: %s", csp)
	}
}

func TestHealthzOmitsVersionOnPublicNonLoopback(t *testing.T) {
	answer := serveWithHost(handlerOf(t, onPublicURL), "/healthz", "tsune.example.com")
	if answer.Code != http.StatusOK || strings.Contains(answer.Body.String(), planetest.Version) || !strings.Contains(answer.Body.String(), `"ok":true`) {
		t.Fatalf("public healthz = %d: %s", answer.Code, answer.Body)
	}
}

func TestCanonicalHostAndLoopbackProxyHost(t *testing.T) {
	on := func(listen string) http.Handler {
		return handlerOf(t, func(settings *config.Config) {
			onPublicURL(settings)
			settings.Server.Listen = listen
		})
	}
	loopback, wildcard := on("127.0.0.1:7331"), on("0.0.0.0:8080")
	for _, test := range []struct {
		name       string
		handler    http.Handler
		path, host string
		want       int
	}{
		{"public_url host on loopback proxy", loopback, "/", "tsune.example.com", http.StatusOK},
		{"loopback host on loopback proxy", loopback, "/healthz", "127.0.0.1:7331", http.StatusOK},
		{"evil host on loopback proxy", loopback, "/", "evil.example", http.StatusMisdirectedRequest},
		{"healthz on an alias", wildcard, "/healthz", "tsune.alias.example", http.StatusOK},
		{"the web app on an alias", wildcard, "/?foo=bar", "tsune.alias.example", http.StatusTemporaryRedirect},
		{"API on an alias", wildcard, listJobs, "tsune.alias.example", http.StatusMisdirectedRequest},
		{"OAuth callback on an alias", wildcard, "/auth/github/callback", "tsune.alias.example", http.StatusMisdirectedRequest},
		{"loopback API on a wildcard listener reaches the sign-in check", wildcard, listJobs, "127.0.0.1:8080", http.StatusUnauthorized},
	} {
		answer := serveWithHost(test.handler, test.path, test.host)
		if answer.Code != test.want {
			t.Errorf("%s = %d, want %d", test.name, answer.Code, test.want)
		}
		if location := answer.Header().Get("Location"); test.want == http.StatusTemporaryRedirect && location != publicURL+"/?foo=bar" {
			t.Errorf("%s goes to %q", test.name, location)
		}
	}
}

func TestAWriteOfAnotherOriginIsRefusedWithACookieOrAToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	browser := p.SignIn(t, p.Operator.Token)
	const newToken = `{"name":"x","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_READ"}`
	send := func(by *planetest.Client, method, path, body string, headers ...string) int {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), method, p.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		for i := 0; i < len(headers); i += 2 {
			request.Header.Set(headers[i], headers[i+1])
		}
		return by.Do(t, request).Status
	}

	if got := send(browser, http.MethodPost, "/api/tsune.v1.IdentityService/SignOut", `{}`, "Sec-Fetch-Site", "cross-site"); got != http.StatusForbidden {
		t.Fatalf("cross-site cookie mutation = %d, want 403", got)
	}
	if got := send(p.Anyone(), http.MethodPost, signInPath, `{"token":"`+p.Operator.Token+`"}`, "Origin", "null"); got != http.StatusForbidden {
		t.Fatalf("Origin: null login = %d, want 403", got)
	}
	if got := send(browser, http.MethodPost, createToken, newToken, "Origin", "https://evil.example"); got != http.StatusForbidden {
		t.Fatalf("cross-origin cookie POST = %d, want 403", got)
	}
	if tokens := planetest.Must(t, p.Operator.Tokens.ListTokens, &tsunev1.ListTokensRequest{}).Tokens; tokenNamed(tokens, "x") != nil {
		t.Fatalf("the refused call made a token: %v", tokens)
	}
	if got := send(browser, http.MethodPost, createToken, newToken, "Content-Type", "text/plain"); got != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain cookie POST = %d, want 415", got)
	}
	if got := send(p.Operator, http.MethodPost, createToken, `{"name":"ci-bot","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_READ"}`, "Origin", "https://evil.example"); got != http.StatusForbidden {
		t.Errorf("valid Bearer with cross-origin = %d, want 403", got)
	}
	if tokens := planetest.Must(t, p.Operator.Tokens.ListTokens, &tsunev1.ListTokensRequest{}).Tokens; tokenNamed(tokens, "ci-bot") != nil {
		t.Errorf("the refused call made a token: %v", tokens)
	}
	if got := send(browser, http.MethodGet, listJobs, "", "Authorization", "Bearer invalid-token"); got != http.StatusUnauthorized {
		t.Fatalf("invalid Bearer with valid cookie = %d, want 401 (no cookie fallback)", got)
	}
}

func TestRunnerRoutesNeedATokenAndIgnoreSessionCookies(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	browser := p.SignIn(t, p.Operator.Token)
	for _, path := range []string{
		"/api" + runnerv1.ConnectProcedure,
		"/api" + runnerv1.ExchangeProcedure,
		"/api" + runnerv1.RefreshTokenProcedure,
	} {
		for name, by := range map[string]*planetest.Client{"no token": p.Anyone(), "a wrong token": p.WithToken("wrong"), "only a cookie": browser} {
			if answer := by.Post(t, path, map[string]any{}); answer.Status != http.StatusUnauthorized {
				t.Errorf("%s with %s = %d, want 401: %s", path, name, answer.Status, answer.Body)
			}
		}
	}
}

func TestRoleAllRejectedOnPublicDeploymentsWithWarning(t *testing.T) {
	settings, stores := planetest.Config(), planetest.OpenStores(t)
	onPublicURL(&settings)
	tokens := map[string]string{}
	for name, role := range map[string]string{"legacy": identity.RoleAll, "alice": identity.RoleOperator, "vm-1": identity.RoleRunner} {
		token, err := stores.Identity.CreateToken(t.Context(), name, role)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = token
	}
	var log planetest.Log
	server, err := controlplane.New(settings, stores, planetest.Steps(), planetest.Version, &log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "legacy role-less token") {
		t.Fatalf("expected startup warning for RoleAll token, got logs: %q", log.String())
	}
	for _, test := range []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"legacy operator route", http.MethodGet, listJobs, tokens["legacy"], "", http.StatusForbidden},
		{"legacy runner route", http.MethodPost, planetest.ExchangePath, tokens["legacy"], `{}`, http.StatusForbidden},
		{"legacy sign-in", http.MethodPost, signInPath, "", `{"token":"` + tokens["legacy"] + `"}`, http.StatusForbidden},
		{"typed operator", http.MethodGet, listJobs, tokens["alice"], "", http.StatusOK},
		{"typed runner", http.MethodPost, planetest.ExchangePath, tokens["vm-1"], `{}`, http.StatusOK},
	} {
		if response := publicCall(server.Handler(controlplane.RoleAll), test.method, test.path, test.token, test.body); response.StatusCode != test.want {
			t.Errorf("%s = %d, want %d", test.name, response.StatusCode, test.want)
		}
	}
}

func TestDisableTokenSigninBlocksSignIn(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) { settings.Auth.DisableTokenSignin = new(true) }})
	answer := p.Anyone().Post(t, signInPath, map[string]string{"token": p.Operator.Token})
	if answer.Status != http.StatusForbidden || sessionIn(answer.Header) != nil {
		t.Fatalf("disabled token sign-in = %d: %s", answer.Status, answer.Body)
	}
	if status := planetest.Must(t, p.Anyone().Identity.GetAuthStatus, &tsunev1.GetAuthStatusRequest{}); slices.Contains(status.Methods, tsunev1.AuthMethod_AUTH_METHOD_TOKEN) {
		t.Fatalf("status = %v", status)
	}
}

func TestSignOutAllowedForReadScopedToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	planetest.Must(t, p.HostToken(t, "viewer-tok", identity.ScopeRead).Identity.SignOut, &tsunev1.SignOutRequest{})
}

func limitedAfter(t *testing.T, call func() error, refused connect.Code) {
	t.Helper()
	for i := range identity.DefaultSignInAttempts {
		if err := call(); planetest.CodeOf(err) != refused {
			t.Fatalf("attempt %d = %v, want %s", i+1, err, refused)
		}
	}
	err := call()
	var coded *connect.Error
	if !errors.As(err, &coded) || coded.Code() != connect.CodeResourceExhausted || coded.Meta().Get("Retry-After") == "" {
		t.Fatalf("rate limited response = %v", err)
	}
}

func TestSignInIsLimitedByClientAddress(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	with := func(token string) error {
		_, err := planetest.Call(t, p.Anyone().Identity.SignIn, &tsunev1.SignInRequest{Token: token})
		return err
	}
	limitedAfter(t, func() error { return with("wrong") }, connect.CodeUnauthenticated)
	if err := with(p.Operator.Token); planetest.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("a right token from a limited address = %v", err)
	}
}

func TestPrepareInviteIsRateLimitedByAddress(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	limitedAfter(t, func() error {
		_, err := planetest.Call(t, p.Anyone().Identity.PrepareInvite, &tsunev1.PrepareInviteRequest{Token: "mjv_wrong"})
		return err
	}, connect.CodeNotFound)
}

func TestAWildcardListenerNeedsPublicURLAndLogsNoDatabaseSecret(t *testing.T) {
	settings := planetest.Config()
	settings.Server.Listen = ":8080"
	settings.Server.Database = "postgres://tsune:secret@db.example.com:5432/tsune?sslmode=require"
	if _, err := controlplane.New(settings, controlplane.Stores{}, planetest.Steps(), planetest.Version, io.Discard); err == nil || !strings.Contains(err.Error(), "server.public_url") {
		t.Fatalf("expected empty public_url guardrail error, got: %v", err)
	}
	var log planetest.Log
	newServer(t, func(changed *config.Config) {
		*changed = settings
		changed.Auth.AllowTokenOnlyPublic = true
	}, &log)
	if strings.Contains(log.String(), "secret") || !strings.Contains(log.String(), "storage backend: postgres") {
		t.Fatalf("unexpected startup log: %q", log.String())
	}
}
