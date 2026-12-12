package controlplane

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// proxySecret is the secret the proxy in these tests proves itself with.
var proxySecret = strings.Repeat("p", config.MinProxySecretLength)

// behindProxy is a control plane that signs members in from the header the
// proxy at 10.0.0.2, or one on its own machine, sets. Its first member is
// alice, an admin with GitHub ID 101 and the email alice@example.com.
type behindProxy struct {
	server  *Server
	handler http.Handler
	people  *identity.Store
	alice   identity.User
	audit   *bytes.Buffer
}

func newBehindProxy(t *testing.T, header string, match config.ProxyMatch) behindProxy {
	t.Helper()
	fakegh.Install(t, testConfig().GitHub.Handle)
	cfg := testConfig()
	cfg.Server.TrustedProxies = config.Proxies{netip.MustParsePrefix("10.0.0.2/32"), netip.MustParsePrefix("127.0.0.1/32")}
	cfg.Auth.Proxy = config.ProxySignIn{Header: header, Match: match, Secret: proxySecret}
	stores := openTestStores(t)
	server, err := New(cfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var audit bytes.Buffer
	server.auditLog = newAuditLogger(&audit)
	alice, err := stores.Identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "101", Login: "alice", PrimaryEmail: "alice@example.com", VerifiedEmails: []string{"alice@example.com"}}, "github-id:101", "")
	if err != nil {
		t.Fatal(err)
	}
	return behindProxy{server: server, handler: server.Handler(), people: stores.Identity, alice: alice.User, audit: &audit}
}

// call sends a Connect call to an IdentityService method from remote, with
// header, and returns the status and the JSON answer.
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

// audited is each audit line since the last call, as action, reason and
// actor_id.
func (b behindProxy) audited(t *testing.T) [][3]string {
	t.Helper()
	var lines [][3]string
	for _, line := range strings.Split(strings.TrimSpace(b.audit.String()), "\n") {
		if line == "" {
			continue
		}
		var entry struct {
			Action, Reason, Method string
			ActorID                string `json:"actor_id"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		lines = append(lines, [3]string{entry.Action, entry.Reason, entry.ActorID})
	}
	b.audit.Reset()
	return lines
}

// named is the headers of a request on which the proxy names value, with
// secrets in Jidoka-Proxy-Secret.
func named(header, value string, secrets ...string) http.Header {
	h := http.Header{}
	h.Set(header, value)
	for _, secret := range secrets {
		h.Add(config.ProxySecretHeader, secret)
	}
	return h
}

// A request from the trusted proxy, with its secret, signs in the member its
// header names, by email or by GitHub user ID. The sign-in is audited as the
// member's, with the method proxy.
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
			b.audited(t)

			code, status := b.call(t, "10.0.0.2:4000", "GetAuthStatus", named(tc.header, tc.value, proxySecret))
			if code != http.StatusOK || status["authenticated"] != true || status["proxyRefusal"] != nil {
				t.Fatalf("GetAuthStatus = %d %v, want signed in", code, status)
			}
			if got := b.audited(t); len(got) != 1 || got[0] != [3]string{"auth.login.succeeded", "", b.alice.ID} {
				t.Fatalf("audit = %v, want alice's sign-in", got)
			}
		})
	}
}

// The header counts only from a trusted proxy that sends its secret, once.
// From any other sender it is ignored, and the attempt is audited, so the
// request is as signed out as it would be without it.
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
			if got := b.audited(t); len(got) != 1 || got[0] != [3]string{"auth.login.denied", tc.reason, ""} {
				t.Fatalf("audit = %v, want one denial for %s", got, tc.reason)
			}
		})
	}
}

// Software that shares the proxy's machine or network, such as a forwarder
// that hands a peer's connection to 127.0.0.1 or an agent's step on the same
// host, connects from the proxy's trusted address. Without the proxy's
// secret, its header signs in nobody.
func TestAForgedHeaderFromTheProxysOwnAddressSignsInNobody(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	if code, me := b.call(t, "127.0.0.1:51000", "GetMe", named("X-Forwarded-Email", "alice@example.com")); code != http.StatusUnauthorized {
		t.Fatalf("a forged header from 127.0.0.1: GetMe = %d %v, want 401", code, me)
	}
	if code, me := b.call(t, "127.0.0.1:51001", "GetMe", named("X-Forwarded-Email", "alice@example.com", proxySecret)); code != http.StatusOK || me["authMethod"] != "AUTH_METHOD_PROXY" {
		t.Fatalf("the proxy on 127.0.0.1: GetMe = %d %v, want alice", code, me)
	}
}

// A person the proxy names is that member or nobody. Someone who is not a
// member, or is turned off, or whom the header cannot name, is refused and
// audited, even when the browser holds another member's session, and the
// sign-in screen says why. Nobody is added from the header.
func TestAPersonTheProxyNamesIsThatMemberOrNobody(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	ctx := t.Context()
	session, _, err := b.people.CreateUserSession(ctx, b.alice.ID, "test", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	withAlicesSession := func(h http.Header) http.Header {
		h.Set("Cookie", (&http.Cookie{Name: sessionCookie, Value: session}).String())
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
			if got := b.audited(t); len(got) != 1 || got[0] != [3]string{"auth.login.denied", tc.reason, tc.actor} {
				t.Fatalf("audit = %v, want one denial for %s", got, tc.reason)
			}
			code, status := b.call(t, "10.0.0.2:4000", "GetAuthStatus", tc.header)
			refusal, _ := status["proxyRefusal"].(string)
			if code != http.StatusOK || status["authenticated"] == true || !strings.Contains(refusal, tc.says) {
				t.Fatalf("GetAuthStatus = %d %v, want signed out and why", code, status)
			}
			b.audited(t)
		})
	}

	users, err := b.people.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("members = %d (%v), want alice and bob only", len(users), err)
	}
	// alice's session, without the proxy naming anyone, is alice.
	if code, me := b.call(t, "10.0.0.2:4000", "GetMe", withAlicesSession(http.Header{})); code != http.StatusOK || me["authMethod"] != "AUTH_METHOD_GITHUB" {
		t.Fatalf("alice's session = %d %v, want alice", code, me)
	}
}

// An address that two members hold names neither of them, until an admin
// turns off the one who no longer holds it, as the refusal says to.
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
	if got := b.audited(t); len(got) != 1 || got[0][1] != "several_members" {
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

// A token in the Authorization header is a program's own credential, so it
// counts whatever the proxy adds.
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

// Neither the proxy's header nor its secret reaches a handler, whoever sent
// them. Only a request from the trusted proxy with its secret carries what the
// header said, in its context.
func TestTheProxysHeadersNeverReachAHandler(t *testing.T) {
	b := newBehindProxy(t, "X-Forwarded-Email", config.MatchEmail)
	for _, tc := range []struct {
		name, remote string
		secrets      []string
		claimed      bool
	}{
		{"an untrusted sender", "192.0.2.1:4000", []string{proxySecret}, false},
		{"the proxy's address without the secret", "10.0.0.2:4000", nil, false},
		{"the proxy with its secret", "10.0.0.2:4000", []string{proxySecret}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen http.Header
			var claim proxyClaim
			var claimed bool
			handler := b.server.proxyHeaders(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = r.Header
				claim, claimed = proxyClaimIn(r)
			}))
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			r.Header = named("X-Forwarded-Email", "alice@example.com", tc.secrets...)
			handler.ServeHTTP(httptest.NewRecorder(), r)
			if seen.Get("X-Forwarded-Email") != "" || seen.Get(config.ProxySecretHeader) != "" {
				t.Fatalf("the handler saw %v", seen)
			}
			if claimed != tc.claimed || (claimed && (len(claim) != 1 || claim[0] != "alice@example.com")) {
				t.Fatalf("claim = %v (%v), want one only from the proxy with its secret", claim, claimed)
			}
		})
	}
}

// A person the proxy signs in rides on the browser's credentials at the
// proxy, as a session cookie does, so a write from another site is refused.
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

// The control plane does not start with proxy sign-in but no secret.
func TestProxySignInNeedsASecretToStart(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	for _, tc := range []struct {
		name    string
		secret  string
		trusted config.Proxies
		want    string
	}{
		{"no secret", "", config.Proxies{netip.MustParsePrefix("10.0.0.2/32")}, config.ProxySecretEnv},
	} {
		cfg := testConfig()
		cfg.Server.TrustedProxies = tc.trusted
		cfg.Auth.Proxy = config.ProxySignIn{Header: "X-Forwarded-Email", Match: config.MatchEmail, Secret: tc.secret}
		if _, err := New(cfg, openTestStores(t), testFactory(), "v1.2.3", io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: New = %v, want an error that names %s", tc.name, err, tc.want)
		}
	}
}

// With server.trusted_proxies empty, the secret alone proves the proxy, so a
// proxy on Jidoka's own machine never needs loopback trusted, where every
// local process could forge X-Forwarded-For. With it set, the sender must be
// in it as well.
func TestTheSecretAloneProvesTheProxyWhenNoAddressIsTrusted(t *testing.T) {
	cfg := testConfig()
	cfg.Auth.Proxy = config.ProxySignIn{Header: "X-Forwarded-Email", Match: config.MatchEmail, Secret: proxySecret}
	for _, tc := range []struct {
		name    string
		trusted config.Proxies
		from    string
		secrets []string
		want    string
	}{
		{"no list, the secret", nil, "127.0.0.1:50000", []string{proxySecret}, ""},
		{"no list, a wrong secret", nil, "127.0.0.1:50000", []string{"x" + proxySecret}, "wrong_secret"},
		{"no list, no secret", nil, "127.0.0.1:50000", nil, "wrong_secret"},
		{"a list, the proxy with the secret", config.Proxies{netip.MustParsePrefix("10.0.0.2/32")}, "10.0.0.2:50000", []string{proxySecret}, ""},
		{"a list, another sender with the secret", config.Proxies{netip.MustParsePrefix("10.0.0.2/32")}, "10.0.0.9:50000", []string{proxySecret}, "untrusted_sender"},
	} {
		cfg.Server.TrustedProxies = tc.trusted
		if got := senderRefusal(cfg, tc.from, tc.secrets); got != tc.want {
			t.Errorf("%s: senderRefusal = %q, want %q", tc.name, got, tc.want)
		}
	}
	// And X-Forwarded-For from loopback is not believed when nothing is trusted.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("X-Forwarded-For", "203.0.113.50")
	if client, _ := requestFrom(r, nil); client != netip.MustParseAddr("127.0.0.1") {
		t.Fatalf("with nothing trusted, a local forged X-Forwarded-For counted as %s", client)
	}
}

// With server.trusted_proxies empty the secret alone proves the proxy, which
// is right for a proxy on this machine. Listening beyond loopback, start warns
// that a proxy on another machine should be named too.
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
		{"every address, a list", "0.0.0.0:7331", config.Proxies{netip.MustParsePrefix("10.0.0.2/32")}, signIn, false},
		{"proxy sign-in off", "0.0.0.0:7331", nil, config.ProxySignIn{}, false},
	} {
		cfg := testConfig()
		cfg.Server.Listen = tc.listen
		cfg.Server.TrustedProxies = tc.trusted
		cfg.Auth.Proxy = tc.proxy
		warning := proxySignInWarning(cfg)
		if (warning != "") != tc.warns || (tc.warns && !strings.Contains(warning, "add its address to server.trusted_proxies")) {
			t.Errorf("%s: warning = %q, want a warning: %v", tc.name, warning, tc.warns)
		}
	}
}
