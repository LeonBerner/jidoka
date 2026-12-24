package controlplane_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

const (
	publicURL     = "https://jidoka.example.com"
	secureOAuth   = "__Host-jidoka_oauth"
	refusedInvite = "/#/sign-in?error=not_invited"
)

func startWithGitHubSignIn(t *testing.T, bootstrapAdmin string) (*planetest.Plane, *planetest.GitHubAPI) {
	t.Helper()
	github := planetest.NewGitHubAPI(t)
	p := planetest.Start(t, planetest.Options{GitHubAPI: github, Config: func(settings *config.Config) {
		settings.Server.PublicURL = publicURL
		settings.Auth.BootstrapAdmin = bootstrapAdmin
		settings.Auth.GitHub.Enabled = true
		settings.Auth.GitHub.ClientID, settings.Auth.GitHub.ClientSecret = "gh-client-id", "gh-client-secret"
	}})
	p.Stores.Identity.SetSignInAttempts(1000)
	return p, github
}

func oauthCookieIn(t *testing.T, header http.Header) *http.Cookie {
	t.Helper()
	for _, cookie := range (&http.Response{Header: header}).Cookies() {
		if cookie.Name == secureOAuth && cookie.Secure && cookie.HttpOnly {
			return cookie
		}
	}
	t.Fatalf("no secure %s cookie in %v", secureOAuth, header.Values("Set-Cookie"))
	return nil
}

func startGitHubSignIn(t *testing.T, p *planetest.Plane, github *planetest.GitHubAPI, returnTo string, prepared *http.Cookie) (*planetest.Client, url.Values) {
	t.Helper()
	browser := p.Anyone()
	if prepared != nil {
		browser = p.WithSession(prepared)
	}
	answer := browser.Get(t, "/auth/github/start?return_to="+url.QueryEscape(returnTo))
	page, sent, _ := strings.Cut(answer.Header.Get("Location"), "?")
	query, err := url.ParseQuery(sent)
	if err != nil {
		t.Fatal(err)
	}
	if answer.Status != http.StatusFound || page != github.URL+"/login/oauth/authorize" || query.Get("state") == "" || query.Get("code_challenge") == "" ||
		query.Get("code_challenge_method") != "S256" || query.Get("scope") != "read:user user:email" || query.Get("redirect_uri") != publicURL+"/auth/github/callback" {
		t.Fatalf("start = %d: %s, Location = %q", answer.Status, answer.Body, answer.Header.Get("Location"))
	}
	return p.WithSession(oauthCookieIn(t, answer.Header)), query
}

func signInWithGitHub(t *testing.T, p *planetest.Plane, github *planetest.GitHubAPI, returnTo string, prepared *http.Cookie) (location string, session *http.Cookie) {
	t.Helper()
	browser, query := startGitHubSignIn(t, p, github, returnTo, prepared)
	answer := browser.Get(t, "/auth/github/callback?code=code123&state="+url.QueryEscape(query.Get("state")))
	if answer.Status != http.StatusFound {
		t.Fatalf("callback = %d: %s", answer.Status, answer.Body)
	}
	if hashed := sha256.Sum256([]byte(github.Verifier())); base64.RawURLEncoding.EncodeToString(hashed[:]) != query.Get("code_challenge") {
		t.Fatalf("the verifier %q does not answer the challenge %q", github.Verifier(), query.Get("code_challenge"))
	}
	return answer.Header.Get("Location"), sessionIn(answer.Header)
}

func signedInWithGitHub(t *testing.T, p *planetest.Plane, github *planetest.GitHubAPI, prepared *http.Cookie) *planetest.Client {
	t.Helper()
	location, session := signInWithGitHub(t, p, github, "/", prepared)
	if location != "/" || session == nil {
		t.Fatalf("sign-in went to %q with the cookie %v", location, session)
	}
	return p.WithSession(session)
}

func me(t *testing.T, by *planetest.Client) (*jidokav1.GetMeResponse, error) {
	t.Helper()
	return planetest.Call(t, by.Identity.GetMe, &jidokav1.GetMeRequest{})
}

func prepareInvite(t *testing.T, p *planetest.Plane, secret string) (*jidokav1.PrepareInviteResponse, *http.Cookie) {
	t.Helper()
	response, err := p.Anyone().Identity.PrepareInvite(t.Context(), connect.NewRequest(&jidokav1.PrepareInviteRequest{Token: secret}))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg, oauthCookieIn(t, response.Header())
}

func secretOf(t *testing.T, inviteURL string) string {
	t.Helper()
	_, secret, found := strings.Cut(inviteURL, "/#/invite#")
	if !found {
		t.Fatalf("invite URL = %q", inviteURL)
	}
	return secret
}

func TestAnInviteNeedsItsLinkAndTheAccountItNamed(t *testing.T) {
	p, github := startWithGitHubSignIn(t, "")
	github.AddAccount(42, "alice")
	created := planetest.Must(t, p.Operator.Team.CreateInvite, &jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, GithubLogin: "alice"})
	prepared := func() *http.Cookie {
		_, cookie := prepareInvite(t, p, secretOf(t, created.InviteUrl))
		return cookie
	}

	github.SignsIn(42, "alice")
	if location, _ := signInWithGitHub(t, p, github, "/", nil); location != refusedInvite {
		t.Fatalf("alice signed in without her invite's link: %q", location)
	}
	github.SignsIn(99, "alice")
	if location, _ := signInWithGitHub(t, p, github, "/", prepared()); location != refusedInvite {
		t.Fatalf("another account with the invited login redeemed the invite: %q", location)
	}
	github.SignsIn(42, "alice-renamed")
	if location, _ := signInWithGitHub(t, p, github, "/", prepared()); location != "/" {
		t.Fatalf("the invited account could not redeem its invite: %q", location)
	}
}

func TestFailClosedPublicStartupValidation(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for _, test := range []struct {
		name   string
		change func(*config.Config)
		want   string
	}{
		{"a public address with token sign-in only", func(settings *config.Config) { settings.Server.PublicURL = publicURL }, "allow_token_only_public"},
		{"the same, allowed", func(settings *config.Config) {
			settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = publicURL, true
		}, ""},
		{"a public http:// address", func(settings *config.Config) {
			settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = "http://jidoka.example.com", true
		}, "https://"},
		{"GitHub sign-in with no address", func(settings *config.Config) { settings.Auth.GitHub.Enabled = true }, "public_url"},
		{"GitHub sign-in with no credentials", func(settings *config.Config) {
			settings.Server.PublicURL, settings.Auth.GitHub.Enabled = publicURL, true
		}, "GITHUB_OAUTH_CLIENT_ID"},
	} {
		settings := planetest.Config()
		test.change(&settings)
		_, err := controlplane.New(settings, planetest.StoresOn(p.Stores.Database, p.Stores.Workflows), planetest.Steps(), planetest.Version, p.Log)
		if (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: err = %v, want %q", test.name, err, test.want)
		}
	}
}

func TestGitHubOAuthBootstrapInvitesRenameAndSecurity(t *testing.T) {
	p, github := startWithGitHubSignIn(t, "github-id:101")
	status, err := p.Anyone().Identity.GetAuthStatus(t.Context(), connect.NewRequest(&jidokav1.GetAuthStatusRequest{}))
	if err != nil || status.Msg.Authenticated || !slices.Equal(status.Msg.Methods, []jidokav1.AuthMethod{jidokav1.AuthMethod_AUTH_METHOD_GITHUB}) || status.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GetAuthStatus = %v, err = %v", status, err)
	}

	octo := planetest.Email{Address: "octo@example.com", Verified: true}
	github.SignsIn(101, "OctoCat", octo)
	location, first := signInWithGitHub(t, p, github, "/#/jobs", nil)
	if location != "/#/jobs" || first == nil || first.Name != secureSession {
		t.Fatalf("bootstrap login went to %q with the cookie %+v", location, first)
	}
	if strings.Contains(p.Log.String(), "gho_super_secret") {
		t.Fatalf("ephemeral GitHub access token leaked to logs: %s", p.Log)
	}
	if len(p.Log.Audit("member.bootstrapped")) != 1 || len(p.Log.Audit("auth.login.succeeded")) != 1 {
		t.Fatalf("missing bootstrap audit logs: %s", p.Log)
	}

	admin := p.WithSession(first)
	her, err := me(t, admin)
	if err != nil || her.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_GITHUB || her.Role != jidokav1.UserRole_USER_ROLE_ADMIN || her.Version != planetest.Version ||
		her.GetUser().GetGithubLogin() != "OctoCat" || her.GetUser().GetEmail() != "octo@example.com" || her.GetTokenName() != "" {
		t.Fatalf("GetMe = %v, err = %v", her, err)
	}
	if accounts := her.GetUser().GetAccounts(); len(accounts) != 1 || accounts[0].Host != "github.com" || accounts[0].AccountId != "101" || accounts[0].Login != "OctoCat" {
		t.Fatalf("GetMe accounts = %v, want the github.com account signed in with", accounts)
	}

	newOperator(t, p, "OctoCat")
	if response, err := regenerate(t, admin, "OctoCat"); err != nil || sessionIn(response.Header()) != nil {
		t.Fatalf("RegenerateToken by a GitHub session: %v, err = %v, want no cookie", response, err)
	}
	if response, err := revoke(t, admin, "OctoCat"); err != nil || sessionIn(response.Header()) != nil {
		t.Fatalf("RevokeToken by a GitHub session: %v, err = %v, want no cookie", response, err)
	}

	github.SignsIn(101, "octo-new", octo)
	location, second := signInWithGitHub(t, p, github, "//evil.example/steal", nil)
	if location != "/" || second == nil {
		t.Fatalf("renamed admin login went to %q with the cookie %v", location, second)
	}
	github.SignsIn(999, "octocat", planetest.Email{Address: "imposter@example.com", Verified: true})
	if location, session := signInWithGitHub(t, p, github, "/", nil); location != refusedInvite || session != nil {
		t.Fatalf("imposter login went to %q with the cookie %v", location, session)
	}
	if len(p.Log.Audit("auth.login.denied")) != 1 {
		t.Fatalf("missing denied audit log: %s", p.Log)
	}

	invited := planetest.Must(t, p.Operator.Team.CreateInvite, &jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, Email: "alice@team.example"})
	secret := secretOf(t, invited.InviteUrl)
	prepared, cookie := prepareInvite(t, p, secret)
	if prepared.Role != jidokav1.UserRole_USER_ROLE_MEMBER || prepared.TargetHint != "alice@team.example" || prepared.StartUrl != "/auth/github/start" {
		t.Fatalf("prepare invite = %v", prepared)
	}
	github.SignsIn(202, "bob", planetest.Email{Address: "alice@team.example"})
	if location, session := signInWithGitHub(t, p, github, "/", cookie); location != refusedInvite || session != nil {
		t.Fatalf("an unverified email went to %q with the cookie %v", location, session)
	}
	github.SignsIn(203, "alice", planetest.Email{Address: "alice@team.example", Verified: true})
	_, cookie = prepareInvite(t, p, secret)
	alice := signedInWithGitHub(t, p, github, cookie)

	renamed := p.WithSession(second)
	listed := planetest.Must(t, renamed.Identity.ListMySessions, &jidokav1.ListMySessionsRequest{})
	var current, other string
	for _, session := range listed.Sessions {
		if session.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_GITHUB || session.CreatedAt == nil {
			t.Fatalf("session = %v", session)
		}
		if session.Current {
			current = session.Id
		} else {
			other = session.Id
		}
	}
	if len(listed.Sessions) != 2 || current == "" || other == "" {
		t.Fatalf("want one current and one other session: %v", listed)
	}
	end := func(by *planetest.Client, id string) (*http.Cookie, error) {
		response, err := by.Identity.RevokeMySession(t.Context(), connect.NewRequest(&jidokav1.RevokeMySessionRequest{Id: id}))
		if err != nil {
			return nil, err
		}
		return sessionIn(response.Header()), nil
	}
	if _, err := end(alice, other); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("cross-user session revoke: %v, want NOT_FOUND", err)
	}
	if cookie, err := end(renamed, other); err != nil || cookie != nil {
		t.Fatalf("own session revoke: %v, cookie = %v, want no cookie", err, cookie)
	}
	if _, err := me(t, admin); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the revoked session still worked: %v", err)
	}
	if cleared, err := end(renamed, current); err != nil || cleared == nil || cleared.Name != secureSession || cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("revoking the current session: %v, cookie = %+v, want a cleared cookie", err, cleared)
	}
	if _, err := me(t, renamed); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the revoked current session still worked: %v", err)
	}
}

func TestMySessionsAreOnlyForBrowserSessions(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if _, err := planetest.Call(t, p.Operator.Identity.ListMySessions, &jidokav1.ListMySessionsRequest{}); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("ListMySessions with a bearer token = %v", err)
	}
	if _, err := planetest.Call(t, p.Operator.Identity.RevokeMySession, &jidokav1.RevokeMySessionRequest{Id: "x"}); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("RevokeMySession with a bearer token = %v", err)
	}

	first := p.SignIn(t, p.Operator.Token)
	p.SignIn(t, p.Operator.Token)
	list, err := first.Identity.ListMySessions(t.Context(), connect.NewRequest(&jidokav1.ListMySessionsRequest{}))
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

func TestOAuthCallbackRejectsReplayAndStateMismatch(t *testing.T) {
	p, github := startWithGitHubSignIn(t, "github-id:101")
	github.SignsIn(101, "octocat")
	browser, query := startGitHubSignIn(t, p, github, "", nil)
	for _, test := range []struct{ name, state string }{{"a wrong state", "wrong-state"}, {"the right state after that", query.Get("state")}} {
		answer := browser.Get(t, "/auth/github/callback?code=c1&state="+url.QueryEscape(test.state))
		if answer.Status != http.StatusFound || answer.Header.Get("Location") != "/#/sign-in?error=oauth_failed" || sessionIn(answer.Header) != nil {
			t.Fatalf("%s = %d, Location = %q", test.name, answer.Status, answer.Header.Get("Location"))
		}
	}
}

func TestGitHubSignInKeepsAnEmailsOtherLetters(t *testing.T) {
	p, github := startWithGitHubSignIn(t, "github-id:101")
	github.SignsIn(101, "OctoCat", planetest.Email{Address: "\u212aate@Example.com", Verified: true})
	her, err := me(t, signedInWithGitHub(t, p, github, nil))
	if err != nil || her.GetUser().GetEmail() != "\u212aate@example.com" {
		t.Fatalf("GetMe = %v, err = %v, want the Kelvin sign in the email", her, err)
	}
}
