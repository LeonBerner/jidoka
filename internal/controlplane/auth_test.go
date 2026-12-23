package controlplane_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const secureSession = "__Host-jidoka_session"

func sessionIn(header http.Header) *http.Cookie {
	for _, cookie := range (&http.Response{Header: header}).Cookies() {
		if cookie.Name == planetest.SessionCookie || cookie.Name == secureSession {
			return cookie
		}
	}
	return nil
}

func signIn(t *testing.T, p *planetest.Plane, token string) *http.Cookie {
	t.Helper()
	response, err := p.Anyone().Identity.SignIn(t.Context(), connect.NewRequest(&jidokav1.SignInRequest{Token: token}))
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionIn(response.Header())
	if cookie == nil {
		t.Fatal("the sign-in set no session cookie")
	}
	return cookie
}

func beside(t *testing.T, p *planetest.Plane, change func(*config.Config)) *planetest.Plane {
	t.Helper()
	settings := planetest.Config()
	change(&settings)
	server, err := controlplane.New(settings, planetest.StoresOn(p.Stores.Database, p.Stores.Workflows), planetest.Steps(), planetest.Version, p.Log)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	t.Cleanup(web.Close)
	other := *p
	other.Server, other.URL = server, web.URL
	return &other
}

func TestSignInSetsAnOpaqueSessionCookie(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	response, err := p.Anyone().Identity.SignIn(t.Context(), connect.NewRequest(&jidokav1.SignInRequest{Token: p.Operator.Token}))
	if err != nil || response.Msg.TokenName != planetest.OperatorName {
		t.Fatalf("response = %v, err = %v", response, err)
	}
	cookie := sessionIn(response.Header())
	if cookie == nil || cookie.Name != planetest.SessionCookie || !strings.HasPrefix(cookie.Value, identity.SessionPrefix) || cookie.Value == p.Operator.Token {
		t.Fatalf("cookie = %+v", cookie)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure || cookie.Path != "/" || cookie.Domain != "" || cookie.MaxAge != int(identity.SessionAbsoluteTTL.Seconds()) {
		t.Fatalf("cookie attributes = %+v", cookie)
	}
	if err := reads(t, p.WithSession(cookie)); err != nil {
		t.Fatal(err)
	}
	if err := reads(t, p.WithSession(&http.Cookie{Name: planetest.SessionCookie, Value: p.Operator.Token})); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("raw token in cookie: err = %v, want UNAUTHENTICATED", err)
	}
}

func TestSignInCookieIsSecureUnderTLS(t *testing.T) {
	p := beside(t, planetest.Start(t, planetest.Options{}), func(settings *config.Config) { settings.Server.TLSCert = "cert.pem" })
	if cookie := signIn(t, p, p.Operator.Token); !cookie.Secure || cookie.Name != secureSession {
		t.Fatalf("cookie = %+v, want Secure __Host- cookie", cookie)
	}
}

func TestSignInCookieNameFollowsThePublicURL(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for _, test := range []struct {
		publicURL string
		name      string
		secure    bool
	}{
		{"https://jidoka.example.com", secureSession, true},
		{"http://127.0.0.1:7331", planetest.SessionCookie, false},
		{"", planetest.SessionCookie, false},
	} {
		served := beside(t, p, func(settings *config.Config) {
			settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = test.publicURL, true
		})
		if cookie := signIn(t, served, p.Operator.Token); cookie.Name != test.name || cookie.Secure != test.secure {
			t.Errorf("public_url %q: cookie = %+v, want %s secure=%v", test.publicURL, cookie, test.name, test.secure)
		}
	}
}

func TestSessionCookieIsSecureWhenRequestUsesTLSWithoutConfigTLSCert(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	web := httptest.NewTLSServer(p.Server.Handler())
	t.Cleanup(web.Close)
	client := jidokav1connect.NewIdentityServiceClient(web.Client(), web.URL+"/api")

	response, err := client.SignIn(t.Context(), connect.NewRequest(&jidokav1.SignInRequest{Token: p.Operator.Token}))
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionIn(response.Header())
	if cookie == nil || !cookie.Secure || cookie.Name != secureSession {
		t.Fatalf("sign-in cookie over TLS = %+v, want Secure __Host- cookie", cookie)
	}

	signOut := connect.NewRequest(&jidokav1.SignOutRequest{})
	signOut.Header().Set("Cookie", (&http.Cookie{Name: cookie.Name, Value: cookie.Value}).String())
	signedOut, err := client.SignOut(t.Context(), signOut)
	if err != nil {
		t.Fatal(err)
	}
	if cleared := sessionIn(signedOut.Header()); cleared == nil || !cleared.Secure || cleared.Name != secureSession || cleared.MaxAge >= 0 {
		t.Fatalf("sign-out cookie over TLS = %+v, want Secure __Host- cookie and cleared", cleared)
	}
}

func TestSignInRejectsABadToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	answer := p.Anyone().Post(t, "/api/jidoka.v1.IdentityService/SignIn", map[string]string{"token": "wrong"})
	if answer.Status != http.StatusUnauthorized || answer.Field("code") != "unauthenticated" || sessionIn(answer.Header) != nil {
		t.Fatalf("answer = %d: %s, cookie = %+v", answer.Status, answer.Body, sessionIn(answer.Header))
	}
}

func TestSignOutClearsAndRevokesTheSession(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	browser := p.SignIn(t, p.Operator.Token)
	response, err := browser.Identity.SignOut(t.Context(), connect.NewRequest(&jidokav1.SignOutRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if cookie := sessionIn(response.Header()); cookie == nil || cookie.Value != "" || cookie.MaxAge >= 0 || !cookie.HttpOnly || cookie.Path != "/" {
		t.Fatalf("cookie = %+v", cookie)
	}
	if err := reads(t, browser); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the session after its sign-out: %v", err)
	}
}

func TestRevokingATokenEndsItsSignIn(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	secret := newOperator(t, p, "bob").Secret
	token, browser := p.WithToken(secret), p.SignIn(t, secret)
	if _, err := revoke(t, p.Operator, "bob"); err != nil {
		t.Fatal(err)
	}
	for name, by := range map[string]*planetest.Client{"session": browser, "token": token} {
		if err := reads(t, by); planetest.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("the %s after the token was revoked: %v", name, err)
		}
	}
}

func TestTurningTokenSignInOffEndsTheSessionsTokensSignedIn(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	signedIn := signIn(t, p, p.Operator.Token)
	restarted := beside(t, p, func(settings *config.Config) { settings.Auth.DisableTokenSignin = new(true) })
	if err := reads(t, restarted.WithSession(signedIn)); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a token's session after token sign-in was turned off: err = %v", err)
	}
	if err := reads(t, restarted.WithToken(p.Operator.Token)); err != nil {
		t.Fatalf("the token as a bearer: %v", err)
	}
}

func TestGetMeNamesTheTokenAndHowItSignedIn(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	me := planetest.Must(t, p.Operator.Identity.GetMe, &jidokav1.GetMeRequest{})
	if me.GetTokenName() != planetest.OperatorName || me.GetUser() != nil || me.Version != planetest.Version || me.Role != jidokav1.UserRole_USER_ROLE_ADMIN {
		t.Fatalf("me = %v", me)
	}
	me = planetest.Must(t, p.SignIn(t, p.Operator.Token).Identity.GetMe, &jidokav1.GetMeRequest{})
	if me.GetTokenName() != planetest.OperatorName || me.AuthMethod != jidokav1.AuthMethod_AUTH_METHOD_TOKEN {
		t.Fatalf("me with a cookie = %v", me)
	}
}

func TestGetAuthStatusSaysHowToSignInAndWhetherYouHave(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	status := func(by *planetest.Client) *connect.Response[jidokav1.GetAuthStatusResponse] {
		t.Helper()
		response, err := by.Identity.GetAuthStatus(t.Context(), connect.NewRequest(&jidokav1.GetAuthStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	signedOut := status(p.Anyone())
	if signedOut.Msg.Authenticated || !slices.Equal(signedOut.Msg.Methods, []jidokav1.AuthMethod{jidokav1.AuthMethod_AUTH_METHOD_TOKEN}) || signedOut.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("signed out = %v, Cache-Control = %q", signedOut.Msg, signedOut.Header().Get("Cache-Control"))
	}
	if !status(p.Operator).Msg.Authenticated {
		t.Fatal("a valid token is not authenticated")
	}
	if status(p.WithToken("wrong")).Msg.Authenticated {
		t.Fatal("a wrong token is authenticated")
	}
}
