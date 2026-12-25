package controlplane_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

var proxySecret = strings.Repeat("p", config.MinProxySecretLength)

type behindProxy struct {
	handler http.Handler
	people  *identity.Store
	alice   identity.User
	log     *planetest.Log
}

func newBehindProxy(t *testing.T, header string, match config.ProxyMatch) behindProxy {
	t.Helper()
	log := &planetest.Log{}
	server, stores := newServer(t, func(settings *config.Config) {
		settings.Server.TrustedProxies = proxiesOf("10.0.0.2/32", "127.0.0.1/32")
		settings.Auth.Proxy = config.ProxySignIn{Header: header, Match: match, Secret: proxySecret}
	}, log)
	alice, err := stores.Identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "101", Login: "alice", PrimaryEmail: "alice@example.com", VerifiedEmails: []string{"alice@example.com"}}, "github-id:101", "")
	if err != nil {
		t.Fatal(err)
	}
	return behindProxy{handler: server.Handler(controlplane.RoleAll), people: stores.Identity, alice: alice.User, log: log}
}

func (b behindProxy) call(t *testing.T, remote, method string, header http.Header) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/"+method, strings.NewReader("{}"))
	r.Host = "127.0.0.1"
	r.RemoteAddr = remote
	r.Header.Set("Content-Type", "application/json")
	for name, values := range header {
		for _, value := range values {
			r.Header.Add(name, value)
		}
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, r)
	var answer map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &answer)
	return w.Code, answer
}

func (b behindProxy) audited() [][3]string {
	var lines [][3]string
	for _, record := range b.log.AuditRecords() {
		lines = append(lines, [3]string{record.Action, record.Reason, record.ActorID})
	}
	b.log.Forget()
	return lines
}

func named(header, value string, secrets ...string) http.Header {
	h := http.Header{}
	h.Set(header, value)
	for _, secret := range secrets {
		h.Add(config.ProxySecretHeader, secret)
	}
	return h
}

func TestATrustedProxySignsInTheMemberItNames(t *testing.T) {
	for _, tc := range []struct {
		match         config.ProxyMatch
		header, value string
	}{
		{config.MatchEmail, "X-Forwarded-Email", "Alice@Example.com"},
		{config.MatchGitHubID, "X-Person-Id", "101"},
	} {
		t.Run(string(tc.match), func(t *testing.T) {
			b := newBehindProxy(t, tc.header, tc.match)
			code, me := b.call(t, "10.0.0.2:4000", "GetMe", named(tc.header, tc.value, proxySecret))
			user, _ := me["user"].(map[string]any)
			if code != http.StatusOK || me["authMethod"] != "AUTH_METHOD_PROXY" || me["role"] != "USER_ROLE_ADMIN" || user["id"] != b.alice.ID || user["githubLogin"] != "alice" {
				t.Fatalf("GetMe = %d %v, want alice, signed in by the proxy", code, me)
			}
			if code, sessions := b.call(t, "10.0.0.2:4000", "ListMySessions", named(tc.header, tc.value, proxySecret)); code != http.StatusOK {
				t.Fatalf("ListMySessions = %d %v, want alice's sessions", code, sessions)
			}
			b.audited()

			code, status := b.call(t, "10.0.0.2:4000", "GetAuthStatus", named(tc.header, tc.value, proxySecret))
			if code != http.StatusOK || status["authenticated"] != true || status["proxyRefusal"] != nil {
				t.Fatalf("GetAuthStatus = %d %v, want signed in", code, status)
			}
			if got := b.audited(); len(got) != 1 || got[0] != [3]string{"auth.login.succeeded", "", b.alice.ID} {
				t.Fatalf("audit = %v, want alice's sign-in", got)
			}
		})
	}
}

func TestTheProxysHeaderFromAnyoneElseIsIgnored(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	for _, tc := range []struct {
		name, remote string
		secrets      []string
		reason       string
	}{
		{"a sender that is not a proxy, with the secret", "192.0.2.1:4000", []string{proxySecret}, "untrusted_sender"},
		{"the proxy's address without the secret", "10.0.0.2:4000", nil, "wrong_secret"},
		{"the proxy's address with a wrong secret", "10.0.0.2:4000", []string{proxySecret + "x"}, "wrong_secret"},
		{"the proxy's address with a second secret", "10.0.0.2:4000", []string{"guess", proxySecret}, "wrong_secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, me := b.call(t, tc.remote, "GetMe", named("X-Forwarded-Email", "alice@example.com", tc.secrets...))
			if code != http.StatusUnauthorized {
				t.Fatalf("GetMe = %d %v, want 401", code, me)
			}
			if got := b.audited(); len(got) != 1 || got[0] != [3]string{"auth.login.denied", tc.reason, ""} {
				t.Fatalf("audit = %v, want one denial for %s", got, tc.reason)
			}
		})
	}
}

func TestAForgedHeaderFromTheProxysOwnAddressSignsInNobody(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	if code, me := b.call(t, "127.0.0.1:51000", "GetMe", named("X-Forwarded-Email", "alice@example.com")); code != http.StatusUnauthorized {
		t.Fatalf("a forged header from 127.0.0.1: GetMe = %d %v, want 401", code, me)
	}
	if code, me := b.call(t, "127.0.0.1:51001", "GetMe", named("X-Forwarded-Email", "alice@example.com", proxySecret)); code != http.StatusOK || me["authMethod"] != "AUTH_METHOD_PROXY" {
		t.Fatalf("the proxy on 127.0.0.1: GetMe = %d %v, want alice", code, me)
	}
}

func TestAPersonTheProxyNamesIsThatMemberOrNobody(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	ctx := t.Context()
	session, _, err := b.people.CreateUserSession(ctx, b.alice.ID, "test", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	withAlicesSession := func(h http.Header) http.Header {
		h.Set("Cookie", (&http.Cookie{Name: planetest.SessionCookie, Value: session}).String())
		return h
	}
	invite, _, err := b.people.CreateInvite(ctx, identity.UserRoleViewer, identity.GitHubAccount{ID: "202", Login: "bob"}, "", b.alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := b.people.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "202", Login: "bob", PrimaryEmail: "bob@example.com", VerifiedEmails: []string{"bob@example.com"}}, "", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	disabled := true
	if _, err := b.people.UpdateUser(ctx, bob.User.ID, nil, &disabled); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		header http.Header
		reason string
		actor  string
		says   string
	}{
		{"someone who is not a member", named("X-Forwarded-Email", "mallory@example.com", proxySecret), "not_a_member", "", "no member of this Jidoka has that email"},
		{"someone who is not a member, beside alice's session", withAlicesSession(named("X-Forwarded-Email", "mallory@example.com", proxySecret)), "not_a_member", "", "no member of this Jidoka has that email"},
		{"a member who is turned off", named("X-Forwarded-Email", "bob@example.com", proxySecret), "disabled", bob.User.ID, "turned off"},
		{"a value that is not an email", named("X-Forwarded-Email", "alice", proxySecret), "malformed", "", "does not name a member"},
		{"an address with a dotted capital I that folds into alice", named("X-Forwarded-Email", "al\u0130ce@example.com", proxySecret), "malformed", "", "does not name a member"},
		{"two people at once", func() http.Header {
			h := named("X-Forwarded-Email", "mallory@example.com", proxySecret)
			h.Add("X-Forwarded-Email", "alice@example.com")
			return h
		}(), "several_values", "", "named 2 people"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, me := b.call(t, "10.0.0.2:4000", "GetMe", tc.header)
			if code != http.StatusForbidden || !strings.Contains(me["message"].(string), tc.says) {
				t.Fatalf("GetMe = %d %v, want 403 that says %q", code, me, tc.says)
			}
			if got := b.audited(); len(got) != 1 || got[0] != [3]string{"auth.login.denied", tc.reason, tc.actor} {
				t.Fatalf("audit = %v, want one denial for %s", got, tc.reason)
			}
			code, status := b.call(t, "10.0.0.2:4000", "GetAuthStatus", tc.header)
			refusal, _ := status["proxyRefusal"].(string)
			if code != http.StatusOK || status["authenticated"] == true || !strings.Contains(refusal, tc.says) {
				t.Fatalf("GetAuthStatus = %d %v, want signed out and why", code, status)
			}
			b.audited()
		})
	}

	users, err := b.people.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("members = %d (%v), want alice and bob only", len(users), err)
	}
	if code, me := b.call(t, "10.0.0.2:4000", "GetMe", withAlicesSession(http.Header{})); code != http.StatusOK || me["authMethod"] != "AUTH_METHOD_GITHUB" {
		t.Fatalf("alice's session = %d %v, want alice", code, me)
	}
}

func TestAnEmailTwoMembersHoldSignsInNeither(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	invite, _, err := b.people.CreateInvite(t.Context(), identity.UserRoleViewer, identity.GitHubAccount{ID: "202", Login: "bob"}, "", b.alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := b.people.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "202", Login: "bob", PrimaryEmail: "alice@example.com", VerifiedEmails: []string{"alice@example.com"}}, "", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	if code, me := b.call(t, "10.0.0.2:4000", "GetMe", named("X-Forwarded-Email", "alice@example.com", proxySecret)); code != http.StatusForbidden || !strings.Contains(me["message"].(string), "More than one member") {
		t.Fatalf("GetMe = %d %v, want 403", code, me)
	}
	if got := b.audited(); len(got) != 1 || got[0][1] != "several_members" {
		t.Fatalf("audit = %v, want one denial for several_members", got)
	}

	disabled := true
	if _, err := b.people.UpdateUser(t.Context(), bob.User.ID, nil, &disabled); err != nil {
		t.Fatal(err)
	}
	code, me := b.call(t, "10.0.0.2:4000", "GetMe", named("X-Forwarded-Email", "alice@example.com", proxySecret))
	if user, _ := me["user"].(map[string]any); code != http.StatusOK || user["id"] != b.alice.ID {
		t.Fatalf("GetMe with bob turned off = %d %v, want alice", code, me)
	}
}

func TestATokenCountsOverTheProxysHeader(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	token, err := b.people.CreateScopedToken(t.Context(), "ci", identity.RoleOperator, identity.ScopeRead, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}
	header := named("X-Forwarded-Email", "mallory@example.com", proxySecret)
	header.Set("Authorization", "Bearer "+token)
	if code, me := b.call(t, "10.0.0.2:4000", "GetMe", header); code != http.StatusOK || me["tokenName"] != "ci" {
		t.Fatalf("GetMe = %d %v, want the token", code, me)
	}
}

func TestAWriteFromAnotherSiteIsRefusedThroughTheProxy(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	for _, tc := range []struct {
		site string
		want int
	}{{"cross-site", http.StatusForbidden}, {"same-origin", http.StatusOK}} {
		r := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.TokenService/CreateToken", strings.NewReader(`{"name":"from-`+tc.site+`","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_READ"}`))
		r.Host = "127.0.0.1"
		r.RemoteAddr = "10.0.0.2:4000"
		r.Header = named("X-Forwarded-Email", "alice@example.com", proxySecret)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		b.handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("a %s write = %d %s, want %d", tc.site, w.Code, w.Body, tc.want)
		}
	}
}

func TestProxySignInNeedsASecretToStart(t *testing.T) {
	settings := planetest.Config()
	settings.Server.TrustedProxies = proxiesOf("10.0.0.2/32")
	settings.Auth.Proxy = config.ProxySignIn{Header: "X-Forwarded-Email", Match: config.MatchEmail}
	if _, err := controlplane.New(settings, planetest.OpenStores(t), planetest.Steps(), planetest.Version, io.Discard); err == nil || !strings.Contains(err.Error(), contract.ProxySecretEnv) {
		t.Errorf("New with no secret = %v, want an error that names %s", err, contract.ProxySecretEnv)
	}
}

func TestStartRefusesASignInThatNoFileCouldGive(t *testing.T) {
	for want, change := range map[string]func(*config.Config){
		"auth.proxy.match: X-Forwarded-User holds a login": func(settings *config.Config) {
			settings.Auth.Proxy = config.ProxySignIn{Header: "x-forwarded-user", Match: config.MatchGitHubID, Secret: proxySecret}
		},
		"auth.proxy.header: Jidoka reads Authorization for something else": func(settings *config.Config) {
			settings.Auth.Proxy = config.ProxySignIn{Header: "authorization", Match: config.MatchEmail, Secret: proxySecret}
		},
		"auth.proxy.header needs auth.proxy.match": func(settings *config.Config) {
			settings.Auth.Proxy = config.ProxySignIn{Header: "X-Forwarded-Email", Secret: proxySecret}
		},
		"server.trusted_proxies: 0.0.0.0/0 is wider than a /16": func(settings *config.Config) {
			settings.Server.TrustedProxies = proxiesOf("10.0.0.2/32", "0.0.0.0/0")
		},
		"server.trusted_proxies: ::/0 is wider than the IPv4 addresses": func(settings *config.Config) {
			settings.Server.TrustedProxies = proxiesOf("::/0")
		},
	} {
		settings := planetest.Config()
		change(&settings)
		if _, err := controlplane.New(settings, planetest.OpenStores(t), planetest.Steps(), planetest.Version, io.Discard); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("New = %v, want %q", err, want)
		}
	}
}

func TestTheSecretAloneProvesTheProxyWhenNoAddressIsTrusted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trusted config.Proxies
		from    string
		secrets []string
		reason  string
	}{
		{"no list, the secret", nil, "127.0.0.1:50000", []string{proxySecret}, "not_a_member"},
		{"no list, a wrong secret", nil, "127.0.0.1:50000", []string{"x" + proxySecret}, "wrong_secret"},
		{"no list, no secret", nil, "127.0.0.1:50000", nil, "wrong_secret"},
		{"a list, the proxy with the secret", proxiesOf("10.0.0.2/32"), "10.0.0.2:50000", []string{proxySecret}, "not_a_member"},
		{"a list, another sender with the secret", proxiesOf("10.0.0.2/32"), "10.0.0.9:50000", []string{proxySecret}, "untrusted_sender"},
	} {
		log := &planetest.Log{}
		server, _ := newServer(t, func(settings *config.Config) {
			settings.Server.TrustedProxies = tc.trusted
			settings.Auth.Proxy = config.ProxySignIn{Header: "X-Forwarded-Email", Match: config.MatchEmail, Secret: proxySecret}
		}, log)
		header := named("X-Forwarded-Email", "mallory@example.com", tc.secrets...)
		header.Set("X-Forwarded-For", "203.0.113.50")
		behindProxy{handler: server.Handler(controlplane.RoleAll)}.call(t, tc.from, "GetMe", header)
		records := log.AuditRecords()
		if len(records) != 1 || records[0].Reason != tc.reason {
			t.Errorf("%s: audit = %+v, want one denial for %s", tc.name, records, tc.reason)
			continue
		}
		if tc.trusted == nil && records[0].IP != "127.0.0.1" {
			t.Errorf("%s: with nothing trusted, a local forged X-Forwarded-For counted as %s", tc.name, records[0].IP)
		}
	}
}

func TestStartWarnsWhenTheProxysSecretCountsFromAnyAddress(t *testing.T) {
	signIn := config.ProxySignIn{Header: "X-Forwarded-Email", Match: config.MatchEmail, Secret: proxySecret}
	for _, tc := range []struct {
		name    string
		listen  string
		trusted config.Proxies
		proxy   config.ProxySignIn
		warns   bool
	}{
		{"every address, no list", "0.0.0.0:7331", nil, signIn, true},
		{"a port on every address, no list", ":7331", nil, signIn, true},
		{"loopback, no list", "127.0.0.1:7331", nil, signIn, false},
		{"every address, a list", "0.0.0.0:7331", proxiesOf("10.0.0.2/32"), signIn, false},
		{"proxy sign-in off", "0.0.0.0:7331", nil, config.ProxySignIn{}, false},
	} {
		log := &planetest.Log{}
		newServer(t, func(settings *config.Config) {
			settings.Server.Listen, settings.Auth.AllowTokenOnlyPublic = tc.listen, true
			settings.Server.TrustedProxies, settings.Auth.Proxy = tc.trusted, tc.proxy
		}, log)
		if warned := strings.Contains(log.String(), "add its address to server.trusted_proxies"); warned != tc.warns {
			t.Errorf("%s: log = %q, want a warning: %v", tc.name, log, tc.warns)
		}
	}
}
