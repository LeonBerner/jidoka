package controlplane

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

type fakeGitHubOAuth struct {
	mu           sync.Mutex
	server       *httptest.Server
	expectedPKCE string
	user         map[string]any
	emails       []map[string]any
	lastVerifier string
	// accounts are GitHub's users by login, as /users/<login> answers.
	accounts map[string]int64
}

// account makes login the name of GitHub's user id.
func (fg *fakeGitHubOAuth) account(id int64, login string) {
	fg.mu.Lock()
	defer fg.mu.Unlock()
	if fg.accounts == nil {
		fg.accounts = map[string]int64{}
	}
	fg.accounts[strings.ToLower(login)] = id
}

func newFakeGitHubOAuth(t *testing.T) *fakeGitHubOAuth {
	t.Helper()
	fg := &fakeGitHubOAuth{}
	fg.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			fg.mu.Lock()
			verifier := r.FormValue("code_verifier")
			fg.lastVerifier = verifier
			expected := fg.expectedPKCE
			fg.mu.Unlock()
			if expected != "" && pkceS256Challenge(verifier) != expected {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gho_super_secret_ephemeral_token"})
		case "/user":
			if r.Header.Get("Authorization") != "Bearer gho_super_secret_ephemeral_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fg.mu.Lock()
			u := fg.user
			fg.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(u)
		case "/user/emails":
			if r.Header.Get("Authorization") != "Bearer gho_super_secret_ephemeral_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fg.mu.Lock()
			em := fg.emails
			fg.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(em)
		default:
			login, ok := strings.CutPrefix(r.URL.Path, "/users/")
			fg.mu.Lock()
			id, known := fg.accounts[strings.ToLower(login)]
			fg.mu.Unlock()
			if !ok || !known {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "login": login})
		}
	}))
	t.Cleanup(fg.server.Close)
	return fg
}

func (fg *fakeGitHubOAuth) setIdentity(id int64, login, name, avatar string, emails []map[string]any) {
	fg.mu.Lock()
	defer fg.mu.Unlock()
	fg.user = map[string]any{
		"id":         id,
		"login":      login,
		"name":       name,
		"avatar_url": avatar,
		"email":      "unverified-profile-email@evil.example",
	}
	fg.emails = emails
	if fg.accounts == nil {
		fg.accounts = map[string]int64{}
	}
	fg.accounts[strings.ToLower(login)] = id
}

// prepareInvite opens an invite's link, which stages the invite for the next
// GitHub sign-in in the cookie it returns.
func (of *oauthFixture) prepareInvite(t *testing.T, secret string) *http.Cookie {
	t.Helper()
	recorder := of.call(t, http.MethodPost, identityProcedure("PrepareInvite"), "", map[string]string{"token": secret})
	if recorder.Code != http.StatusOK {
		t.Fatalf("PrepareInvite = %d: %s", recorder.Code, recorder.Body)
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == secureOAuthCookie {
			return cookie
		}
	}
	t.Fatal("PrepareInvite set no OAuth cookie")
	return nil
}

// An invite is for the GitHub account its login named when it was made, and
// only its link redeems it.
func TestAnInviteNeedsItsLinkAndTheAccountItNamed(t *testing.T) {
	of := newOAuthFixture(t, "")
	token, err := of.identity.CreateToken(t.Context(), "admin", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	of.gh.account(42, "alice")
	var created jidokav1.CreateInviteResponse
	decodeCall(t, of.call(t, http.MethodPost, "/api/jidoka.v1.TeamService/CreateInvite", token, map[string]string{"role": "USER_ROLE_MEMBER", "githubLogin": "alice"}), &created)
	_, secret, _ := strings.Cut(created.InviteUrl, "#/invite#")
	signIn := func(id int64, login string, cookie *http.Cookie) string {
		t.Helper()
		of.gh.setIdentity(id, login, login, "", nil)
		resp, _ := of.doOAuthLogin(t, "/", cookie)
		return resp.Header.Get("Location")
	}

	if location := signIn(42, "alice", nil); location != "/#/sign-in?error=not_invited" {
		t.Fatalf("alice signed in without her invite's link: %q", location)
	}
	// Someone else holds the login now, and has the link.
	if location := signIn(99, "alice", of.prepareInvite(t, secret)); location != "/#/sign-in?error=not_invited" {
		t.Fatalf("another account with the invited login redeemed the invite: %q", location)
	}
	// The invited account renamed itself, and still redeems it.
	if location := signIn(42, "alice-renamed", of.prepareInvite(t, secret)); location != "/" {
		t.Fatalf("the invited account could not redeem its invite: %q", location)
	}
}

type oauthFixture struct {
	server   *Server
	store    *jobstore.Store
	identity *identity.Store
	h        http.Handler
	gh       *fakeGitHubOAuth
	logs     *bytes.Buffer
	github   *fakegh.GitHub
}

func newOAuthFixture(t *testing.T, bootstrapAdmin string) *oauthFixture {
	t.Helper()
	github := fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	store := stores.Jobs

	gh := newFakeGitHubOAuth(t)
	logs := &bytes.Buffer{}
	cfg := testConfig()
	cfg.Server.PublicURL = "https://jidoka.example.com"
	cfg.Auth.BootstrapAdmin = bootstrapAdmin
	cfg.Auth.GitHub.Enabled = true
	cfg.Auth.GitHub.ClientID = "gh-client-id"
	cfg.Auth.GitHub.ClientSecret = "gh-client-secret"

	srv, err := New(cfg, stores, testFactory(), "v1.2.3", logs)
	if err != nil {
		t.Fatal(err)
	}
	srv.githubOAuthBase = gh.server.URL
	srv.githubAPIBase = gh.server.URL
	srv.oauthHTTPClient = gh.server.Client()
	stores.Identity.SetSignInAttempts(1000)

	return &oauthFixture{server: srv, store: store, identity: stores.Identity, h: srv.Handler(), gh: gh, logs: logs, github: github}
}

func (of *oauthFixture) doOAuthLogin(t *testing.T, returnTo string, preCookie *http.Cookie) (*http.Response, *http.Cookie) {
	t.Helper()
	startPath := "/auth/github/start"
	if returnTo != "" {
		startPath += "?return_to=" + url.QueryEscape(returnTo)
	}
	startReq := httptest.NewRequest(http.MethodGet, startPath, nil)
	startReq.Host = "jidoka.example.com"
	if preCookie != nil {
		startReq.AddCookie(preCookie)
	}
	startRec := httptest.NewRecorder()
	of.h.ServeHTTP(startRec, startReq)
	startResp := startRec.Result()
	if startResp.StatusCode != http.StatusFound {
		t.Fatalf("start status = %d: %s", startResp.StatusCode, startRec.Body.String())
	}
	loc, err := url.Parse(startResp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	state := loc.Query().Get("state")
	challenge := loc.Query().Get("code_challenge")
	if state == "" || challenge == "" || loc.Query().Get("code_challenge_method") != "S256" || loc.Query().Get("scope") != "read:user user:email" {
		t.Fatalf("authorize URL = %s", loc)
	}
	of.gh.mu.Lock()
	of.gh.expectedPKCE = challenge
	of.gh.mu.Unlock()

	var oauthC *http.Cookie
	for _, c := range startResp.Cookies() {
		if c.Name == secureOAuthCookie {
			oauthC = c
			break
		}
	}
	if oauthC == nil || !oauthC.Secure || !oauthC.HttpOnly {
		t.Fatalf("missing secure __Host- oauth cookie: %v", startResp.Cookies())
	}

	cbReq := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=code123&state="+url.QueryEscape(state), nil)
	cbReq.Host = "jidoka.example.com"
	cbReq.AddCookie(oauthC)
	cbRec := httptest.NewRecorder()
	of.h.ServeHTTP(cbRec, cbReq)
	cbResp := cbRec.Result()
	return cbResp, findCookie(cbResp)
}

func TestFailClosedPublicStartupValidation(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)

	// 1. Non-loopback public_url without auth.github.enabled fails closed.
	cfg := testConfig()
	cfg.Server.PublicURL = "https://jidoka.example.com"
	if _, err := New(cfg, stores, testFactory(), "v1", io.Discard); err == nil || !strings.Contains(err.Error(), "allow_token_only_public") {
		t.Fatalf("expected fail-closed startup error, got %v", err)
	}

	// 2. Explicit allow_token_only_public: true allows starting.
	cfg.Auth.AllowTokenOnlyPublic = true
	if _, err := New(cfg, stores, testFactory(), "v1", io.Discard); err != nil {
		t.Fatalf("explicit allow_token_only_public failed: %v", err)
	}

	// A public address must be HTTPS, or tokens and sessions cross the
	// internet in the clear.
	cfg.Server.PublicURL = "http://jidoka.example.com"
	if _, err := New(cfg, stores, testFactory(), "v1", io.Discard); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("a public http:// address started: %v", err)
	}

	// 3. auth.github.enabled requires public_url and OAuth env secrets.
	cfg = testConfig()
	cfg.Auth.GitHub.Enabled = true
	if _, err := New(cfg, stores, testFactory(), "v1", io.Discard); err == nil || !strings.Contains(err.Error(), "public_url") {
		t.Fatalf("expected public_url error, got %v", err)
	}
	cfg.Server.PublicURL = "https://jidoka.example.com"
	if _, err := New(cfg, stores, testFactory(), "v1", io.Discard); err == nil || !strings.Contains(err.Error(), "GITHUB_OAUTH_CLIENT_ID") {
		t.Fatalf("expected OAuth credentials error, got %v", err)
	}
}

func TestGitHubOAuthBootstrapInvitesRenameAndSecurity(t *testing.T) {
	of := newOAuthFixture(t, "github-id:101")

	// Unauthenticated GetAuthStatus leaks nothing and shows GitHub only.
	var status jidokav1.GetAuthStatusResponse
	statusRec := of.call(t, http.MethodPost, identityProcedure("GetAuthStatus"), "", map[string]any{})
	decodeCall(t, statusRec, &status)
	if status.Authenticated || !slices.Equal(status.Methods, []jidokav1.AuthMethod{jidokav1.AuthMethod_AUTH_METHOD_GITHUB}) || statusRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GetAuthStatus = %v, Cache-Control = %q", &status, statusRec.Header().Get("Cache-Control"))
	}

	// 1. Bootstrap admin signs in once, gets admin role + session cookie + audit JSON.
	of.gh.setIdentity(101, "OctoCat", "Octo Cat", "https://avatars.githubusercontent.com/u/101", []map[string]any{
		{"email": "octo@example.com", "primary": true, "verified": true},
	})
	resp, adminCookie := of.doOAuthLogin(t, "/#/jobs", nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/#/jobs" || adminCookie == nil || adminCookie.Name != secureSessionCookie {
		t.Fatalf("bootstrap login = %d loc=%q cookie=%+v", resp.StatusCode, resp.Header.Get("Location"), adminCookie)
	}
	// GitHub ephemeral token must never be logged.
	if strings.Contains(of.logs.String(), "gho_super_secret") {
		t.Fatalf("ephemeral GitHub access token leaked to logs: %s", of.logs.String())
	}
	if !strings.Contains(of.logs.String(), `"action":"member.bootstrapped"`) || !strings.Contains(of.logs.String(), `"action":"auth.login.succeeded"`) {
		t.Fatalf("missing bootstrap audit logs: %s", of.logs.String())
	}

	// GetMe returns the user's profile and role.
	var me jidokav1.GetMeResponse
	decodeCall(t, of.call(t, http.MethodPost, identityProcedure("GetMe"), "", map[string]any{}, adminCookie), &me)
	if me.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_GITHUB || me.Role != jidokav1.UserRole_USER_ROLE_ADMIN || me.Version != "v1.2.3" ||
		me.GetUser().GetGithubLogin() != "OctoCat" || me.GetUser().GetEmail() != "octo@example.com" || me.GetTokenName() != "" {
		t.Fatalf("GetMe = %v", &me)
	}
	if accounts := me.GetUser().GetAccounts(); len(accounts) != 1 || accounts[0].Host != "github.com" || accounts[0].AccountId != "101" || accounts[0].Login != "OctoCat" {
		t.Fatalf("GetMe accounts = %v, want the github.com account signed in with", accounts)
	}

	// 2. Regenerating/revoking a workspace token with the SAME name as the OAuth admin
	// must NEVER clobber the admin's OAuth session cookie!
	if _, err := of.identity.CreateToken(t.Context(), "OctoCat", identity.RoleOperator); err != nil {
		t.Fatal(err)
	}
	regenRec := of.call(t, http.MethodPost, "/api/jidoka.v1.TokenService/RegenerateToken", "", map[string]string{"name": "OctoCat"}, adminCookie)
	if regenRec.Code != http.StatusOK || findCookie(regenRec.Result()) != nil {
		t.Fatalf("OAuth admin RegenerateToken touched cookie: status=%d cookies=%v", regenRec.Code, regenRec.Result().Cookies())
	}
	revRec := of.call(t, http.MethodPost, "/api/jidoka.v1.TokenService/RevokeToken", "", map[string]string{"name": "OctoCat"}, adminCookie)
	if revRec.Code != http.StatusOK || findCookie(revRec.Result()) != nil {
		t.Fatalf("OAuth admin RevokeToken touched cookie: status=%d cookies=%v", revRec.Code, revRec.Result().Cookies())
	}

	// 3. Handle rename safety: admin renames handle to "octo-new", and an attacker
	// registers "octocat" with a different numeric github_id (999).
	// Admin still logs in via github_id=101 (handle refreshed), attacker is denied (bootstrap never re-arms!).
	of.gh.setIdentity(101, "octo-new", "Octo Cat", "https://avatars.githubusercontent.com/u/101", []map[string]any{
		{"email": "octo@example.com", "primary": true, "verified": true},
	})
	resp, adminCookie2 := of.doOAuthLogin(t, "//evil.example/steal", nil)
	// Open redirect return_to="//evil.example/steal" must sanitize to "/".
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" || adminCookie2 == nil {
		t.Fatalf("renamed admin login / open redirect = %d loc=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	of.gh.setIdentity(999, "octocat", "Imposter", "https://avatars.githubusercontent.com/u/999", []map[string]any{
		{"email": "imposter@example.com", "primary": true, "verified": true},
	})
	resp, imposterCookie := of.doOAuthLogin(t, "/", nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/#/sign-in?error=not_invited" || imposterCookie != nil {
		t.Fatalf("imposter login = %d loc=%q cookie=%+v", resp.StatusCode, resp.Header.Get("Location"), imposterCookie)
	}
	if !strings.Contains(of.logs.String(), `"action":"auth.login.denied"`) {
		t.Fatalf("missing denied audit log: %s", of.logs.String())
	}

	// 4. Targeted invite via email (verified only) + fragment prepare flow.
	_, secret, err := of.identity.CreateInvite(t.Context(), identity.UserRoleMember, identity.GitHubAccount{}, "alice@team.example", "cli")
	if err != nil {
		t.Fatal(err)
	}
	prepRec := of.call(t, http.MethodPost, identityProcedure("PrepareInvite"), "", map[string]string{"token": secret})
	var prepared jidokav1.PrepareInviteResponse
	decodeCall(t, prepRec, &prepared)
	if prepared.Role != jidokav1.UserRole_USER_ROLE_MEMBER || prepared.TargetHint != "alice@team.example" || prepared.StartUrl != "/auth/github/start" {
		t.Fatalf("prepare invite = %v", &prepared)
	}
	var prepCookie *http.Cookie
	for _, c := range prepRec.Result().Cookies() {
		if c.Name == secureOAuthCookie {
			prepCookie = c
		}
	}
	if prepCookie == nil || !prepCookie.HttpOnly || !prepCookie.Secure {
		t.Fatalf("prepare invite did not set the oauth cookie: %+v", prepCookie)
	}

	// Wrong user (unverified email only) trying to redeem alice's invite is rejected!
	of.gh.setIdentity(202, "bob", "Bob", "https://avatars.githubusercontent.com/u/202", []map[string]any{
		{"email": "alice@team.example", "primary": true, "verified": false},
	})
	resp, bobCookie := of.doOAuthLogin(t, "/", prepCookie)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/#/sign-in?error=not_invited" || bobCookie != nil {
		t.Fatalf("unverified email redeem = %d loc=%q cookie=%+v", resp.StatusCode, resp.Header.Get("Location"), bobCookie)
	}

	// Real Alice with verified email redeems the invite through its link.
	of.gh.setIdentity(203, "alice", "Alice", "https://avatars.githubusercontent.com/u/203", []map[string]any{
		{"email": "alice@team.example", "primary": true, "verified": true},
	})
	resp, aliceCookie := of.doOAuthLogin(t, "/", of.prepareInvite(t, secret))
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" || aliceCookie == nil {
		t.Fatalf("alice invite login = %d loc=%q cookie=%+v", resp.StatusCode, resp.Header.Get("Location"), aliceCookie)
	}

	// 5. ListMySessions: admin lists 2 active sessions, revokes 1, cannot revoke alice's session.
	var sessList jidokav1.ListMySessionsResponse
	decodeCall(t, of.call(t, http.MethodPost, identityProcedure("ListMySessions"), "", map[string]any{}, adminCookie2), &sessList)
	if len(sessList.Sessions) != 2 {
		t.Fatalf("ListMySessions = %v", &sessList)
	}
	var currentID, otherID string
	for _, s := range sessList.Sessions {
		if s.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_GITHUB || s.CreatedAt == nil {
			t.Fatalf("session = %v", s)
		}
		if s.Current {
			currentID = s.Id
		} else {
			otherID = s.Id
		}
	}
	if currentID == "" || otherID == "" {
		t.Fatalf("want one current and one other session: %v", &sessList)
	}
	// Alice cannot revoke admin's session (not found).
	if rec := of.call(t, http.MethodPost, identityProcedure("RevokeMySession"), "", map[string]string{"id": otherID}, aliceCookie); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-user session revoke = %d, want 404", rec.Code)
	}
	// Admin revokes their other session. It is not the one in use, so the cookie stays.
	revoked := of.call(t, http.MethodPost, identityProcedure("RevokeMySession"), "", map[string]string{"id": otherID}, adminCookie2)
	if revoked.Code != http.StatusOK || findCookie(revoked.Result()) != nil {
		t.Fatalf("own session revoke = %d, cookies = %v, want 200 and no cookie", revoked.Code, revoked.Result().Cookies())
	}
	// Revoked adminCookie no longer authenticates.
	if rec := of.call(t, http.MethodPost, identityProcedure("GetMe"), "", map[string]any{}, adminCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session still worked = %d, want 401", rec.Code)
	}
	// Revoking the session in use signs this browser out and clears its cookie.
	revoked = of.call(t, http.MethodPost, identityProcedure("RevokeMySession"), "", map[string]string{"id": currentID}, adminCookie2)
	if cleared := findCookie(revoked.Result()); revoked.Code != http.StatusOK || cleared == nil || cleared.Name != secureSessionCookie || cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("revoking the current session = %d, cookie = %+v, want 200 and a cleared cookie", revoked.Code, cleared)
	}
	if rec := of.call(t, http.MethodPost, identityProcedure("GetMe"), "", map[string]any{}, adminCookie2); rec.Code != http.StatusUnauthorized {
		t.Fatalf("the revoked current session still worked = %d, want 401", rec.Code)
	}
}

// Sessions are a browser's: a token in the Authorization header has none to list.
func TestMySessionsAreOnlyForBrowserSessions(t *testing.T) {
	f := newFixture(t)
	_, err := f.identityClient().ListMySessions(t.Context(), withToken(connect.NewRequest(&jidokav1.ListMySessionsRequest{}), f.token))
	if codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("ListMySessions with a bearer token = %v", err)
	}
	_, err = f.identityClient().RevokeMySession(t.Context(), withToken(connect.NewRequest(&jidokav1.RevokeMySessionRequest{Id: "x"}), f.token))
	if codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("RevokeMySession with a bearer token = %v", err)
	}

	// A signed-in token sees its own sessions and which one is this browser's.
	first := f.signInCookie(t, f.token)
	f.signInCookie(t, f.token)
	list, err := f.identityClient().ListMySessions(t.Context(), asSession(connect.NewRequest(&jidokav1.ListMySessionsRequest{}), first))
	if err != nil || len(list.Msg.Sessions) != 2 || list.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("sessions = %v, err = %v", list, err)
	}
	current := 0
	for _, session := range list.Msg.Sessions {
		if session.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_TOKEN {
			t.Fatalf("session = %v", session)
		}
		if session.Current {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("%d sessions are current, want 1", current)
	}
}

// identityProcedure is the path of an IdentityService method, for a plain JSON call.
func identityProcedure(method string) string { return "/api/jidoka.v1.IdentityService/" + method }

func TestOAuthCallbackRejectsReplayAndStateMismatch(t *testing.T) {
	of := newOAuthFixture(t, "github-id:101")
	of.gh.setIdentity(101, "octocat", "Octo", "https://avatars.githubusercontent.com/u/101", nil)

	startReq := httptest.NewRequest(http.MethodGet, "/auth/github/start", nil)
	startReq.Host = "jidoka.example.com"
	startRec := httptest.NewRecorder()
	of.h.ServeHTTP(startRec, startReq)
	loc, _ := url.Parse(startRec.Header().Get("Location"))
	state := loc.Query().Get("state")
	var oauthC *http.Cookie
	for _, c := range startRec.Result().Cookies() {
		if c.Name == secureOAuthCookie {
			oauthC = c
		}
	}

	// Wrong state fails AND consumes the transaction (so subsequent replay with right state ALSO fails!).
	badReq := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=c1&state=wrong-state", nil)
	badReq.Host = "jidoka.example.com"
	badReq.AddCookie(oauthC)
	badRec := httptest.NewRecorder()
	of.h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusFound || badRec.Header().Get("Location") != "/#/sign-in?error=oauth_failed" {
		t.Fatalf("wrong state = %d loc=%q", badRec.Code, badRec.Header().Get("Location"))
	}

	// Replaying with the original state must also fail because the transaction was consumed.
	replayReq := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=c1&state="+url.QueryEscape(state), nil)
	replayReq.Host = "jidoka.example.com"
	replayReq.AddCookie(oauthC)
	replayRec := httptest.NewRecorder()
	of.h.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusFound || replayRec.Header().Get("Location") != "/#/sign-in?error=oauth_failed" {
		t.Fatalf("replay = %d loc=%q", replayRec.Code, replayRec.Header().Get("Location"))
	}
}

// GitHub sign-in stores a verified email with only A to Z lowered, so an
// address written with a lookalike letter, such as the Kelvin sign, never
// becomes the plain address another person holds.
func TestGitHubSignInKeepsAnEmailsOtherLetters(t *testing.T) {
	of := newOAuthFixture(t, "github-id:101")
	of.gh.setIdentity(101, "OctoCat", "Octo Cat", "https://avatars.githubusercontent.com/u/101", []map[string]any{
		{"email": "Kate@Example.com", "primary": true, "verified": true},
	})
	if resp, cookie := of.doOAuthLogin(t, "/#/jobs", nil); resp.StatusCode != http.StatusFound || cookie == nil {
		t.Fatalf("sign-in = %d, cookie %v", resp.StatusCode, cookie)
	}
	if _, err := of.identity.UserByEmail(t.Context(), "kate@example.com"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("UserByEmail(kate@example.com) = %v, want not found: the Kelvin sign was folded into k", err)
	}
	if user, err := of.identity.UserByEmail(t.Context(), "Kate@example.com"); err != nil || user.Accounts[0].ID != "101" {
		t.Fatalf("UserByEmail of the stored address = %+v, %v", user, err)
	}
}
