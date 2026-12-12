package config

import (
	"net/netip"
	"strings"
	"testing"
)

// auth.proxy names the header the proxy puts the person in and what it names
// them by, from the file or the environment. Both are needed, and github-id
// is refused with a header that holds a login. The secret comes only from the
// environment, and the control plane needs it and a trusted proxy to start.
func TestProxySignInIsSetFromTheFileOrTheEnvironment(t *testing.T) {
	secret := strings.Repeat("s", MinProxySecretLength)
	t.Setenv(ProxySecretEnv, secret)
	path := writeTempConfig(t, "auth:\n  proxy:\n    header: x-forwarded-email\n    match: email\n")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := ProxySignIn{Header: "X-Forwarded-Email", Match: MatchEmail, Secret: secret}
	if loaded.Auth.Proxy != want || !loaded.Auth.Proxy.Enabled() {
		t.Fatalf("Proxy = %+v, want %+v", loaded.Auth.Proxy, want)
	}

	t.Setenv(ProxyHeaderEnv, "X-Person-Id")
	t.Setenv(ProxyMatchEnv, "github-id")
	if loaded, err = LoadConfig(path); err != nil || loaded.Auth.Proxy.Header != "X-Person-Id" || loaded.Auth.Proxy.Match != MatchGitHubID {
		t.Fatalf("with the environment set, Proxy = %+v (%v), want X-Person-Id by github-id", loaded.Auth.Proxy, err)
	}
	t.Setenv(ProxyMatchEnv, "")
	if _, err = LoadConfig(writeTempConfig(t, "{}\n")); err == nil || !strings.Contains(err.Error(), "auth.proxy.match") || !strings.Contains(err.Error(), ProxyMatchEnv) {
		t.Errorf("with no match, LoadConfig = %v, want an error that asks for auth.proxy.match or %s", err, ProxyMatchEnv)
	}
	t.Setenv(ProxyHeaderEnv, "")
	if loaded, err = LoadConfig(writeTempConfig(t, "{}\n")); err != nil || loaded.Auth.Proxy.Enabled() {
		t.Fatalf("with no header, Proxy = %+v (%v), want it off", loaded.Auth.Proxy, err)
	}

	for _, bad := range []struct{ yaml, want string }{
		{"auth:\n  proxy:\n    header: X-Forwarded-Email\n    match: login\n", `auth.proxy.match must be github-id or email, not "login"`},
		{"auth:\n  proxy:\n    header: X-Forwarded-Email\n", "auth.proxy.header needs auth.proxy.match"},
		{"auth:\n  proxy:\n    header: x-forwarded-user\n    match: github-id\n", "X-Forwarded-User holds a login"},
		{"auth:\n  proxy:\n    header: X-Auth-Request-User\n    match: github-id\n", "X-Auth-Request-User holds a login"},
		{"auth:\n  proxy:\n    header: REMOTE-USER\n    match: github-id\n", "Remote-User holds a login"},
		{"auth:\n  proxy:\n    header: X-Forwarded-Preferred-Username\n    match: github-id\n", "X-Forwarded-Preferred-Username holds a login"},
		{"auth:\n  proxy:\n    match: email\n", "auth.proxy.match needs auth.proxy.header"},
		{"auth:\n  proxy:\n    header: \"X Email\"\n", `auth.proxy.header: "X Email" is not a header name`},
		{"auth:\n  proxy:\n    header: authorization\n", "Jidoka reads Authorization for something else"},
		{"auth:\n  proxy:\n    header: X-Forwarded-For\n", "Jidoka reads X-Forwarded-For for something else"},
		{"auth:\n  proxy:\n    header: Jidoka-Proxy-Secret\n", "Jidoka reads Jidoka-Proxy-Secret for something else"},
		{"auth:\n  proxy:\n    header: X-Forwarded-Email\n    secret: " + secret + "\n", "secret"},
	} {
		if _, err := LoadConfig(writeTempConfig(t, bad.yaml)); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("LoadConfig(%q) = %v, want an error that says %q", bad.yaml, err, bad.want)
		}
	}
	t.Setenv(ProxyMatchEnv, "Email")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), ProxyMatchEnv) {
		t.Errorf("LoadConfig with %s=Email = %v, want an error that names it", ProxyMatchEnv, err)
	}

	trusted := Proxies{netip.MustParsePrefix("10.0.0.2/32")}
	for _, tc := range []struct {
		name    string
		proxy   ProxySignIn
		trusted Proxies
		want    string
	}{
		{"off", ProxySignIn{}, nil, ""},
		{"ready", want, trusted, ""},
		{"no secret", ProxySignIn{Header: "X-Forwarded-Email", Match: MatchEmail}, trusted, ProxySecretEnv},
		{"a short secret", ProxySignIn{Header: "X-Forwarded-Email", Match: MatchEmail, Secret: secret[1:]}, trusted, ProxySecretEnv},
		{"no trusted proxy", want, nil, "server.trusted_proxies"},
	} {
		err := tc.proxy.Check(tc.trusted)
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: Check = %v, want an error that names %q", tc.name, err, tc.want)
		}
	}
}

// A value of the proxy's header names a member only in the form its match
// takes: a GitHub user ID as its number, an email as one address.
func TestAProxyHeaderValueNamesAMemberOnlyInItsForm(t *testing.T) {
	for _, tc := range []struct {
		match ProxyMatch
		value string
		want  string
		ok    bool
	}{
		{MatchGitHubID, "583231", "583231", true},
		{MatchGitHubID, " 583231 ", "583231", true},
		{MatchGitHubID, "0583231", "", false},
		{MatchGitHubID, "0", "", false},
		{MatchGitHubID, "-1", "", false},
		{MatchGitHubID, "octocat", "", false},
		{MatchGitHubID, "github-id:583231", "", false},
		{MatchEmail, "Alice@Example.com", "alice@example.com", true},
		{MatchEmail, "alice", "", false},
		{MatchEmail, "@example.com", "", false},
		{MatchEmail, "alice@", "", false},
		{MatchEmail, "alice@example.com, mallory@example.com", "", false},
		{MatchEmail, "alice@evil@example.com", "", false},
		{MatchEmail, "Alice <alice@example.com>", "", false},
		{MatchEmail, "al\u0130ce@example.com", "", false},
		{MatchEmail, "\u212Aate@example.com", "", false},
		{MatchEmail, "alice@example.com\u00a0", "", false},
		{MatchGitHubID, "101\u00a0", "", false},
		{ProxyMatch("login"), "alice", "", false},
	} {
		got, ok := tc.match.Parse(tc.value)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%s.Parse(%q) = %q, %v, want %q, %v", tc.match, tc.value, got, ok, tc.want, tc.ok)
		}
	}
}
