package controlplane

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestProxyAwareHostCookieAndSecurityHeaders(t *testing.T) {
	f := newFixture(t)
	opToken := f.newToken(t, "alice", identity.RoleOperator)
	f.server.config.Server.PublicURL = "https://jidoka.example.com"

	// Over a plain-HTTP backend connection (like Cloud Run behind TLS termination),
	// https:// public_url still produces __Host-jidoka_session with Secure=true and HSTS.
	req := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", bytes.NewBufferString(`{"token":"`+opToken+`"}`))
	req.Host = "jidoka.example.com"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rec, req)
	resp := rec.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	cookie := findCookie(resp)
	if cookie == nil || cookie.Name != secureSessionCookie || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("cookie = %+v, want __Host- Secure HttpOnly Lax Path=/", cookie)
	}
	if !strings.HasPrefix(cookie.Value, identity.SessionPrefix) {
		t.Fatalf("cookie value = %q, want mses_ prefix", cookie.Value)
	}
	if got := resp.Header.Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=31536000") {
		t.Fatalf("HSTS = %q", got)
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	csp := resp.Header.Get("Content-Security-Policy")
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
	f := newFixture(t)
	f.server.config.Server.PublicURL = "https://jidoka.example.com"

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Host = "jidoka.example.com"
	rec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "v1.2.3") || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("public healthz = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCanonicalHostAndLoopbackProxyHost(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)

	// 1. Loopback listener behind local Caddy/nginx proxy: allows BOTH loopback and public_url host.
	cfg := testConfig()
	cfg.Server.Listen = "127.0.0.1:7331"
	cfg.Server.PublicURL = "https://jidoka.example.com"
	cfg.Auth.AllowTokenOnlyPublic = true
	srv, err := New(cfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	if rec := serveWithHost(h, "/", "jidoka.example.com"); rec.Code != http.StatusOK {
		t.Fatalf("public_url host on loopback proxy = %d, want 200", rec.Code)
	}
	if rec := serveWithHost(h, "/healthz", "127.0.0.1:7331"); rec.Code != http.StatusOK {
		t.Fatalf("loopback host on loopback proxy = %d, want 200", rec.Code)
	}
	if rec := serveWithHost(h, "/", "evil.example"); rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("evil host on loopback proxy = %d, want 421", rec.Code)
	}

	// 2. Non-loopback listener (Cloud Run) with public_url: redirects *.run.app on GET /,
	// rejects *.run.app on /api/v1/* and /auth/github/callback, exempts /healthz.
	cfg.Server.Listen = "0.0.0.0:8080"
	srv2, err := New(cfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	h2 := srv2.Handler()
	if rec := serveWithHost(h2, "/healthz", "jidoka-abc.a.run.app"); rec.Code != http.StatusOK {
		t.Fatalf("healthz on run.app alias = %d, want 200", rec.Code)
	}
	rec := serveWithHost(h2, "/?foo=bar", "jidoka-abc.a.run.app")
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "https://jidoka.example.com/?foo=bar" {
		t.Fatalf("GET / on run.app = %d, Location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := serveWithHost(h2, listJobsPath, "jidoka-abc.a.run.app"); rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("API on run.app = %d, want 421", rec.Code)
	}
	if rec := serveWithHost(h2, "/auth/github/callback", "jidoka-abc.a.run.app"); rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("OAuth callback on run.app = %d, want 421", rec.Code)
	}
	// Local loopback access (e.g. jidoka reload on 127.0.0.1:8080) still works on wildcard listeners.
	if rec := serveWithHost(h2, listJobsPath, "127.0.0.1:8080"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("loopback API on wildcard listener = %d, want 401 (reached auth, not 421)", rec.Code)
	}
}

func TestCSRFProtectionBlocksCrossOriginAndAllowsBearer(t *testing.T) {
	f := newFixture(t)
	cookie := f.signInCookie(t, f.token)
	const createToken = "/api/jidoka.v1.TokenService/CreateToken"
	const newToken = `{"name":"x","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_READ"}`
	do := func(request *http.Request) int {
		t.Helper()
		response, err := f.http.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	post := func(path, body string) *http.Request {
		t.Helper()
		request, err := http.NewRequest(http.MethodPost, f.http.URL+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		return request
	}

	// 1. Sec-Fetch-Site: cross-site on a cookie mutation is refused.
	request := post("/api/jidoka.v1.IdentityService/SignOut", `{}`)
	request.AddCookie(cookie)
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	if got := do(request); got != http.StatusForbidden {
		t.Fatalf("cross-site cookie mutation = %d, want 403", got)
	}

	// 2. Origin: null on SignIn (login CSRF) is refused.
	request = post("/api/jidoka.v1.IdentityService/SignIn", `{"token":"`+f.token+`"}`)
	request.Header.Set("Origin", "null")
	if got := do(request); got != http.StatusForbidden {
		t.Fatalf("Origin: null login = %d, want 403", got)
	}

	// 3. A cross-origin Origin header on a cookie call, with no Sec-Fetch-Site, is refused.
	request = post(createToken, newToken)
	request.AddCookie(cookie)
	request.Header.Set("Origin", "https://evil.example")
	if got := do(request); got != http.StatusForbidden {
		t.Fatalf("cross-origin cookie POST = %d, want 403", got)
	}
	if tokens, err := f.listTokens(f.token); err != nil || tokenByName(tokens, "x") != nil {
		t.Fatalf("the refused call made a token: %v, err = %v", tokens, err)
	}

	// 4. A form content type on a cookie call is refused.
	request = post(createToken, newToken)
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", "text/plain")
	if got := do(request); got != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain cookie POST = %d, want 415", got)
	}

	// 5. Authorization: Bearer bypasses CSRF, and an invalid Bearer does NOT fall back to the cookie.
	request = post(createToken, `{"name":"ci-bot","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_READ"}`)
	request.Header.Set("Authorization", "Bearer "+f.token)
	request.Header.Set("Origin", "https://evil.example")
	if got := do(request); got != http.StatusOK {
		t.Fatalf("valid Bearer with cross-origin = %d, want 200", got)
	}
	request, err := http.NewRequest(http.MethodGet, f.http.URL+listJobsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer invalid-token")
	request.AddCookie(cookie)
	if got := do(request); got != http.StatusUnauthorized {
		t.Fatalf("invalid Bearer with valid cookie = %d, want 401 (no cookie fallback)", got)
	}
}

func TestRunnerRoutesIgnoreSessionCookies(t *testing.T) {
	f := newFixture(t)
	cookie := f.signInCookie(t, f.token)

	for _, path := range []string{
		"/api/v1/runners/poll",
		"/api/v1/runs/run_1/heartbeat",
		"/api/v1/runs/run_1/events",
		"/api/v1/runs/run_1/complete",
		"/api/v1/runs/run_1/github-token",
	} {
		req, _ := http.NewRequest(http.MethodPost, f.http.URL+path, bytes.NewBufferString(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		resp, err := f.http.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("cookie-only POST %s = %d, want 401", path, resp.StatusCode)
		}
	}
}

func TestRoleAllRejectedOnPublicDeploymentsWithWarning(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)

	legacyToken, err := stores.Identity.CreateToken(t.Context(), "legacy", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	opToken, err := stores.Identity.CreateToken(t.Context(), "alice", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	runToken, err := stores.Identity.CreateToken(t.Context(), "vm-1", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	cfg := testConfig()
	cfg.Server.PublicURL = "https://jidoka.example.com"
	cfg.Auth.AllowTokenOnlyPublic = true
	srv, err := New(cfg, stores, testFactory(), "v1.2.3", &logs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "legacy role-less token") {
		t.Fatalf("expected startup warning for RoleAll token, got logs: %q", logs.String())
	}

	h := srv.Handler()
	call := func(method, path, bearer string, body string) int {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "jidoka.example.com"
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := call(http.MethodGet, listJobsPath, legacyToken, ""); code != http.StatusForbidden {
		t.Fatalf("legacy operator route = %d, want 403", code)
	}
	if code := call(http.MethodPost, "/api/v1/runners/poll", legacyToken, `{}`); code != http.StatusForbidden {
		t.Fatalf("legacy runner route = %d, want 403", code)
	}
	if code := call(http.MethodPost, "/mcp", legacyToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); code != http.StatusForbidden {
		t.Fatalf("legacy MCP route = %d, want 403", code)
	}
	if code := call(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", "", `{"token":"`+legacyToken+`"}`); code != http.StatusForbidden {
		t.Fatalf("legacy signIn = %d, want 403", code)
	}
	// Typed tokens continue to work cleanly.
	if code := call(http.MethodGet, listJobsPath, opToken, ""); code != http.StatusOK {
		t.Fatalf("typed operator = %d, want 200", code)
	}
	if code := call(http.MethodPost, "/api/v1/runners/poll", runToken, `{}`); code != http.StatusNoContent {
		t.Fatalf("typed runner = %d, want 204", code)
	}
}

func TestDisableTokenSigninBlocksSignIn(t *testing.T) {
	f := newFixture(t)
	disabled := true
	f.server.config.Auth.DisableTokenSignin = &disabled
	_, cookie, err := f.signIn(t, f.token)
	if codeOf(err) != connect.CodePermissionDenied || cookie != nil {
		t.Fatalf("disabled token sign-in = %v, want permission_denied", err)
	}
	// The sign-in page is told so, and leaves out the token method.
	status, err := f.identityClient().GetAuthStatus(t.Context(), connect.NewRequest(&jidokav1.GetAuthStatusRequest{}))
	if err != nil || slices.Contains(status.Msg.Methods, jidokav1.AuthMethod_AUTH_METHOD_TOKEN) {
		t.Fatalf("status = %v, err = %v", status, err)
	}
}

func TestSignOutAllowedForReadScopedToken(t *testing.T) {
	f := newFixture(t)
	readToken := f.newScopedToken(t, "viewer-tok", identity.ScopeRead)
	_, err := f.identityClient().SignOut(t.Context(), withToken(connect.NewRequest(&jidokav1.SignOutRequest{}), readToken))
	if err != nil {
		t.Fatalf("read-scoped sign-out: %v", err)
	}
}

func TestRateLimiterAndClientIPExtraction(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", nil)
	req.RemoteAddr = "198.51.100.1:4321"
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1, 10.0.0.2")

	if got := clientIP(req, 0); got != "198.51.100.1" {
		t.Fatalf("hops=0 got %q, want 198.51.100.1", got)
	}
	if got := clientIP(req, 1); got != "10.0.0.2" {
		t.Fatalf("hops=1 got %q, want 10.0.0.2", got)
	}
	if got := clientIP(req, 2); got != "10.0.0.1" {
		t.Fatalf("hops=2 got %q, want 10.0.0.1", got)
	}
	if got := clientIP(req, 3); got != "203.0.113.9" {
		t.Fatalf("hops=3 got %q, want 203.0.113.9", got)
	}

	// Bounded LRU eviction & burst enforcement.
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	limiter := newIPRateLimiter(2, authRateLimitPerSec, 2, func() time.Time { return now })
	if !limiter.Allow("1.1.1.1") {
		t.Fatal("1st request within burst should pass")
	}
	if !limiter.Allow("1.1.1.1") {
		t.Fatal("2nd request within burst should pass")
	}
	if limiter.Allow("1.1.1.1") {
		t.Fatal("3rd request exceeding burst should be rejected")
	}
	if !limiter.Allow("2.2.2.2") || !limiter.Allow("3.3.3.3") {
		t.Fatal("new IPs should pass")
	}
	if len(limiter.entries) != 2 {
		t.Fatalf("entries = %d, want capped at 2", len(limiter.entries))
	}

	// End-to-end resource_exhausted on SignIn after the burst, with a Retry-After.
	f := newFixture(t)
	for i := 0; i < int(authRateLimitBurst); i++ {
		if _, _, err := f.signIn(t, "wrong"); codeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("attempt %d = %v, want unauthenticated", i+1, err)
		}
	}
	_, _, err := f.signIn(t, "wrong")
	var coded *connect.Error
	if !errors.As(err, &coded) || coded.Code() != connect.CodeResourceExhausted || coded.Meta().Get("Retry-After") == "" {
		t.Fatalf("rate limited response = %v", err)
	}
	// The limit is on the address, so a right token from it waits as well.
	if _, _, err := f.signIn(t, f.token); codeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("a right token from a limited address = %v", err)
	}
}

// Asking what an invite link is counts against the same limit as signing in, so
// a guess at a link's secret is as slow as a guess at a token.
func TestPrepareInviteIsRateLimitedByAddress(t *testing.T) {
	f := newFixture(t)
	prepare := func() error {
		_, err := f.identityClient().PrepareInvite(t.Context(), connect.NewRequest(&jidokav1.PrepareInviteRequest{Token: "mjv_wrong"}))
		return err
	}
	for i := 0; i < int(authRateLimitBurst); i++ {
		if err := prepare(); codeOf(err) != connect.CodeNotFound {
			t.Fatalf("attempt %d = %v, want not_found", i+1, err)
		}
	}
	err := prepare()
	var coded *connect.Error
	if !errors.As(err, &coded) || coded.Code() != connect.CodeResourceExhausted || coded.Meta().Get("Retry-After") == "" {
		t.Fatalf("rate limited response = %v", err)
	}
}

func TestClientIPCombinesMultipleXForwardedForHeaders(t *testing.T) {
	t.Run("multiple header lines select rightmost trusted hop", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", nil)
		req.RemoteAddr = "192.0.2.1:4321"
		req.Header.Add("X-Forwarded-For", "198.51.100.99")
		req.Header.Add("X-Forwarded-For", "203.0.113.5")

		if got := clientIP(req, 0); got != "192.0.2.1" {
			t.Fatalf("hops=0 got %q, want 192.0.2.1", got)
		}
		if got := clientIP(req, 1); got != "203.0.113.5" {
			t.Fatalf("hops=1 got %q, want 203.0.113.5", got)
		}
		if got := clientIP(req, 2); got != "198.51.100.99" {
			t.Fatalf("hops=2 got %q, want 198.51.100.99", got)
		}
	})

	t.Run("comma-separated values across multiple header lines preserve order", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", nil)
		req.RemoteAddr = "192.0.2.1:4321"
		req.Header.Add("X-Forwarded-For", "198.51.100.1, 198.51.100.2")
		req.Header.Add("X-Forwarded-For", "203.0.113.5, 10.0.0.1")

		if got := clientIP(req, 1); got != "10.0.0.1" {
			t.Fatalf("hops=1 got %q, want 10.0.0.1", got)
		}
		if got := clientIP(req, 2); got != "203.0.113.5" {
			t.Fatalf("hops=2 got %q, want 203.0.113.5", got)
		}
		if got := clientIP(req, 3); got != "198.51.100.2" {
			t.Fatalf("hops=3 got %q, want 198.51.100.2", got)
		}
		if got := clientIP(req, 4); got != "198.51.100.1" {
			t.Fatalf("hops=4 got %q, want 198.51.100.1", got)
		}
	})

	t.Run("empty first header does not mask subsequent real client IP", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", nil)
		req.RemoteAddr = "192.0.2.1:4321"
		req.Header.Add("X-Forwarded-For", "")
		req.Header.Add("X-Forwarded-For", "203.0.113.5")

		if got := clientIP(req, 1); got != "203.0.113.5" {
			t.Fatalf("hops=1 with empty first header got %q, want 203.0.113.5", got)
		}
	})

	t.Run("authLimiter enforces burst despite rotating spoofed first header", func(t *testing.T) {
		fakegh.Install(t, testConfig().GitHub.Handle)
		stores := openTestStores(t)
		cfg := testConfig()
		cfg.Server.TrustedProxyHops = 1
		srv, err := New(cfg, stores, testFactory(), "v1.2.3", io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		h := srv.Handler()

		send := func(spoofed string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", bytes.NewBufferString(`{"token":"wrong"}`))
			req.Host = "127.0.0.1"
			req.RemoteAddr = "192.0.2.1:4321"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Add("X-Forwarded-For", spoofed)
			req.Header.Add("X-Forwarded-For", "203.0.113.5")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}

		for i := range int(authRateLimitBurst) {
			rec := send(fmt.Sprintf("198.51.100.%d", i+1))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d = %d, want 401", i+1, rec.Code)
			}
		}
		rec := send("198.51.100.250")
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("rate limited response = %d, Retry-After=%q, want 429 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
		}
	})
}

func TestReloadTreatsPublicURLProxyHopsAndAuthAsRestartOnly(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	if err := os.MkdirAll(filepath.Join(factoryDir, "pipelines"), 0o755); err != nil {
		t.Fatal(err)
	}
	pipelineYAML := "description: test pipeline\nsteps:\n  - name: work\n    run: \"true\"\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "pipelines", "default.yaml"), []byte(pipelineYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	initial := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\n  public_url: http://127.0.0.1:7331\n  trusted_proxy_hops: 0\ngithub:\n  handle: jidoka-bot\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedCfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(filepath.Join(dir, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	runners := fleet.New(db, runs)
	stores := Stores{Workflows: filepath.Join(dir, "jobs.db"), Jobs: store, Runs: runs, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, store)}
	t.Cleanup(func() { _ = db.Close() })
	srv, err := New(loadedCfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	// Mutate public_url, trusted_proxy_hops, and auth in config.yaml and reload.
	updated := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\n  public_url: https://jidoka.example.com\n  trusted_proxy_hops: 1\nauth:\n  disable_token_signin: true\n  github:\n    enabled: true\ngithub:\n  handle: jidoka-bot\n"
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := srv.Reload(t.Context())
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	joined := strings.Join(res.RestartNeeded, ",")
	for _, want := range []string{"server.public_url", "server.trusted_proxy_hops", "auth"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("RestartNeeded = %v, missing %q", res.RestartNeeded, want)
		}
	}
	effective := srv.state().config
	if effective.Server.PublicURL != "http://127.0.0.1:7331" || effective.Server.TrustedProxyHops != 0 || effective.Auth.GitHub.Enabled || !effective.Auth.TokenSigninEnabled() {
		t.Fatalf("restart-only auth/proxy settings leaked into effective config: %+v", effective)
	}
}

func TestRunnerPollStillRequiresTypedTokenWithBearer(t *testing.T) {
	f := newFixture(t)
	runnerTok := f.newToken(t, "vm-2", identity.RoleRunner)
	resp, _ := f.call(t, http.MethodPost, "/api/v1/runners/poll", runnerTok, runnerv1.PollRequest{})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("runner poll = %d, want 204", resp.StatusCode)
	}
}

func TestCloudRunRefusesSQLiteDatabase(t *testing.T) {
	t.Setenv("K_SERVICE", "jidoka-prod")
	cfg := testConfig()
	cfg.Server.Database = filepath.Join(t.TempDir(), "jobs.db")
	if _, err := New(cfg, Stores{}, testFactory(), "v1.0.0", io.Discard); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("expected Cloud Run SQLite guardrail error, got: %v", err)
	}
	// With PostgreSQL URL but empty public_url and allow_token_only_public=false, refuse startup.
	cfg.Server.Database = "postgres://jidoka:secret@db.example.com:5432/jidoka?sslmode=require"
	if _, err := New(cfg, Stores{}, testFactory(), "v1.0.0", io.Discard); err == nil || !strings.Contains(err.Error(), "server.public_url") {
		t.Fatalf("expected Cloud Run empty public_url guardrail error, got: %v", err)
	}
	// With Postgres + explicit allow_token_only_public, startup succeeds and redacts DSN in logs.
	cfg.Auth.AllowTokenOnlyPublic = true
	var logs bytes.Buffer
	if _, err := New(cfg, Stores{Workflows: databasetest.SQLitePath(t)}, testFactory(), "v1.0.0", &logs); err != nil {
		t.Fatalf("unexpected error with postgres URL: %v", err)
	}
	if strings.Contains(logs.String(), "secret") || !strings.Contains(logs.String(), "storage backend: postgres") {
		t.Fatalf("unexpected startup log: %q", logs.String())
	}
}

func TestReloadTreatsNotifyWebhookAsRestartOnly(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	if err := os.MkdirAll(filepath.Join(factoryDir, "pipelines"), 0o755); err != nil {
		t.Fatal(err)
	}
	pipelineYAML := "description: test pipeline\nsteps:\n  - name: work\n    run: \"true\"\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "pipelines", "default.yaml"), []byte(pipelineYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	initial := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\ngithub:\n  handle: jidoka-bot\nnotify:\n  webhook: https://hooks.example.com/old-secret\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedCfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	stores := openTestStores(t)
	srv, err := New(loadedCfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	updated := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\ngithub:\n  handle: jidoka-bot\nnotify:\n  webhook: https://hooks.example.com/new-secret\n"
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := srv.Reload(t.Context())
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	joined := strings.Join(res.RestartNeeded, ",")
	if !strings.Contains(joined, "notify.webhook") || strings.Contains(joined, "new-secret") {
		t.Fatalf("RestartNeeded = %v, want notify.webhook without URL", res.RestartNeeded)
	}
	if srv.state().config.Notify.Webhook != "https://hooks.example.com/old-secret" {
		t.Fatalf("effective Notify.Webhook changed on reload: %q", srv.state().config.Notify.Webhook)
	}
}

func TestGitHubSemBypassedOnCacheHitAndRespectsContext(t *testing.T) {
	f := newFixture(t)
	// Seed cache with an installed repo entry.
	f.server.githubCache.setInstalled("owner/repo", f.server.currentTime().Add(githubCacheTTL), f.server.githubCache.generation())

	// Saturate githubSem completely.
	for range cap(f.server.githubSem) {
		f.server.githubSem <- struct{}{}
	}
	defer func() {
		for range cap(f.server.githubSem) {
			<-f.server.githubSem
		}
	}()

	// Cache hit must succeed immediately even when githubSem is saturated.
	if err := f.server.appInstalled(t.Context(), nil, "owner/repo", false); err != nil {
		t.Fatalf("cached appInstalled blocked or failed: %v", err)
	}

	// Cache miss (refresh=true) must wait on githubSem and bail immediately on ctx cancellation.
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if err := f.server.appInstalled(ctx, nil, "owner/repo", true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("uncached appInstalled = %v, want context.DeadlineExceeded", err)
	}
}
