package controlplane_test

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func newOperator(t *testing.T, p *planetest.Plane, name string) *jidokav1.CreateTokenResponse {
	t.Helper()
	return planetest.Must(t, p.Operator.Tokens.CreateToken, &jidokav1.CreateTokenRequest{Name: name, Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL})
}

func revoke(t *testing.T, by *planetest.Client, name string) (*connect.Response[jidokav1.RevokeTokenResponse], error) {
	t.Helper()
	return by.Tokens.RevokeToken(t.Context(), connect.NewRequest(&jidokav1.RevokeTokenRequest{Name: name}))
}

func regenerate(t *testing.T, by *planetest.Client, name string) (*connect.Response[jidokav1.RegenerateTokenResponse], error) {
	t.Helper()
	return by.Tokens.RegenerateToken(t.Context(), connect.NewRequest(&jidokav1.RegenerateTokenRequest{Name: name}))
}

func reads(t *testing.T, by *planetest.Client) error {
	t.Helper()
	_, err := planetest.Call(t, by.Jobs.ListJobs, &jidokav1.ListJobsRequest{})
	return err
}

func tokenNamed(tokens []*jidokav1.Token, name string) *jidokav1.Token {
	for _, token := range tokens {
		if token.Name == name {
			return token
		}
	}
	return nil
}

func TestDisablingAMemberStopsTheTokensTheyMade(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	team := p.NewTeam(t)
	admin := jidokav1.UserRole_USER_ROLE_ADMIN
	planetest.Must(t, team.Admin.Team.UpdateMember, &jidokav1.UpdateMemberRequest{Id: team.Member.User.ID, Role: &admin})
	created := planetest.Must(t, team.Member.Tokens.CreateToken, &jidokav1.CreateTokenRequest{Name: "dev-laptop", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL})
	laptop := p.WithToken(created.Secret)
	if _, err := planetest.Call(t, laptop.Identity.GetMe, &jidokav1.GetMeRequest{}); err != nil {
		t.Fatalf("the new token: %v", err)
	}
	planetest.Must(t, team.Admin.Team.UpdateMember, &jidokav1.UpdateMemberRequest{Id: team.Member.User.ID, Disabled: new(true)})
	if _, err := planetest.Call(t, laptop.Identity.GetMe, &jidokav1.GetMeRequest{}); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the token after its maker was disabled: %v", err)
	}
}

func TestTokensListWithoutSecretsAndRevokeFromTheWebApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	old, err := p.Stores.Identity.CreateToken(t.Context(), "old", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	caller, runnerToken := p.WithToken(old), p.NewRunner(t, "vm-runner").Token
	list := planetest.Must(t, caller.Tokens.ListTokens, &jidokav1.ListTokensRequest{})
	found := list.Tokens
	if len(found) != 3 {
		t.Fatalf("tokens = %v", found)
	}
	operator, me, vm := found[0], found[1], found[2]
	prefix := func(secret string) string { return secret[:len(identity.TokenPrefix)+4] }
	if me.Name != "old" || me.Role != jidokav1.TokenRole_TOKEN_ROLE_ANY || me.Scope != jidokav1.TokenScope_TOKEN_SCOPE_FULL || !me.Current || me.LastUsedAt == nil || me.Prefix != prefix(old) || me.CreatedAt == nil || me.RevokedAt != nil {
		t.Fatalf("the caller's token = %v", me)
	}
	if vm.Role != jidokav1.TokenRole_TOKEN_ROLE_RUNNER || vm.Scope != jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED || vm.Current || vm.LastUsedAt != nil || vm.Prefix != prefix(runnerToken) {
		t.Fatalf("the runner's token = %v", vm)
	}
	if operator.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || operator.Scope != jidokav1.TokenScope_TOKEN_SCOPE_FULL || operator.Current {
		t.Fatalf("the operator's token = %v", operator)
	}
	if body := protojson.Format(list); strings.Contains(body, old) || strings.Contains(body, runnerToken) || strings.Contains(body, "hash") {
		t.Fatalf("a token leaked: %s", body)
	}

	revoked, err := revoke(t, caller, "vm-runner")
	if err != nil {
		t.Fatal(err)
	}
	if got := tokenNamed(revoked.Msg.Tokens, "vm-runner"); got == nil || got.RevokedAt == nil || len(revoked.Msg.Tokens) != 3 {
		t.Fatalf("tokens = %v", revoked.Msg.Tokens)
	}
	if sessionIn(revoked.Header()) != nil {
		t.Fatal("revoking another token touched this browser's cookie")
	}
	if _, err := p.RunnerWith("vm-runner", runnerToken).Exchange(t); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a revoked token still works: %v", err)
	}
	if _, err := revoke(t, caller, "vm-runner"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("revoking twice: %v", err)
	}

	own, err := revoke(t, caller, "old")
	if err != nil {
		t.Fatal(err)
	}
	if cleared := sessionIn(own.Header()); cleared == nil || cleared.Name != planetest.SessionCookie || cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("cookie = %+v, want a cleared session cookie", cleared)
	}
	if _, err := planetest.Call(t, caller.Tokens.ListTokens, &jidokav1.ListTokensRequest{}); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a revoked token still works: %v", err)
	}
}

func TestRevokingTheSignedInTokenClearsTheBrowsersCookie(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	bob := p.SignIn(t, newOperator(t, p, "bob").Secret)
	revoked, err := revoke(t, bob, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if cleared := sessionIn(revoked.Header()); cleared == nil || cleared.Value != "" || cleared.MaxAge >= 0 || !cleared.HttpOnly || cleared.Path != "/" {
		t.Fatalf("cookie = %+v, want a cleared session cookie", cleared)
	}
	if err := reads(t, bob); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the revoked token's session still worked: %v", err)
	}

	carol := p.SignIn(t, newOperator(t, p, "carol").Secret)
	p.NewRunner(t, "dave")
	revoked, err = revoke(t, carol, "dave")
	if err != nil || sessionIn(revoked.Header()) != nil {
		t.Fatalf("revoking dave: err = %v, response = %v", err, revoked)
	}
}

func TestCreateAndRegenerateTokensFromTheWebApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	create := func(request *jidokav1.CreateTokenRequest) (*connect.Response[jidokav1.CreateTokenResponse], error) {
		return p.Operator.Tokens.CreateToken(t.Context(), connect.NewRequest(request))
	}
	list := func(by *planetest.Client) ([]*jidokav1.Token, error) {
		answer, err := planetest.Call(t, by.Tokens.ListTokens, &jidokav1.ListTokensRequest{})
		return answer.GetTokens(), err
	}

	for name, request := range map[string]*jidokav1.CreateTokenRequest{
		"a blank name":          {Name: "   ", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"a slash in the name":   {Name: "bad/name", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"no role":               {Name: "bob", Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"the any role":          {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_ANY, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"an operator, no scope": {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR},
		"a runner, read scope":  {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER, Scope: jidokav1.TokenScope_TOKEN_SCOPE_READ},
		"a runner, full scope":  {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
	} {
		if _, err := create(request); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("create with %s: err = %v, want invalid_argument", name, err)
		}
	}

	response, err := create(&jidokav1.CreateTokenRequest{Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL})
	if err != nil {
		t.Fatal(err)
	}
	created := response.Msg
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", response.Header().Get("Cache-Control"))
	}
	if !strings.HasPrefix(created.Secret, identity.TokenPrefix) || created.Token.Name != "bob" || created.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || created.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_FULL || created.Token.Prefix != created.Secret[:len(identity.TokenPrefix)+4] {
		t.Fatalf("created = %v", created)
	}
	if len(created.Tokens) != 2 || tokenNamed(created.Tokens, "bob") == nil {
		t.Fatalf("tokens = %v", created.Tokens)
	}
	if _, err := list(p.WithToken(created.Secret)); err != nil {
		t.Fatalf("created token did not authenticate: %v", err)
	}
	if _, err := create(&jidokav1.CreateTokenRequest{Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER}); planetest.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate: err = %v", err)
	}

	listed, err := list(p.Operator)
	if err != nil || tokenNamed(listed, "bob").Prefix != created.Token.Prefix {
		t.Fatalf("list = %v, err = %v", listed, err)
	}
	for _, token := range listed {
		if strings.Contains(protojson.Format(token), created.Secret) {
			t.Fatalf("list leaked the secret: %v", token)
		}
	}

	runnerCreated := planetest.Must(t, p.Operator.Tokens.CreateToken, &jidokav1.CreateTokenRequest{Name: "mac-mini", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER})
	if runnerCreated.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_RUNNER || runnerCreated.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED || !strings.HasPrefix(runnerCreated.Secret, identity.TokenPrefix) {
		t.Fatalf("runnerCreated = %v", runnerCreated)
	}

	regenerated, err := regenerate(t, p.Operator, "mac-mini")
	if err != nil {
		t.Fatal(err)
	}
	if regenerated.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", regenerated.Header().Get("Cache-Control"))
	}
	again := regenerated.Msg
	if again.Secret == runnerCreated.Secret || !strings.HasPrefix(again.Secret, identity.TokenPrefix) || again.Token.Name != "mac-mini" || again.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_RUNNER || again.Token.Prefix != again.Secret[:len(identity.TokenPrefix)+4] {
		t.Fatalf("regenerated = %v", again)
	}
	if sessionIn(regenerated.Header()) != nil {
		t.Fatal("regenerating another token touched the cookie")
	}
	if _, err := p.RunnerWith("mac-mini", runnerCreated.Secret).Exchange(t); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the old runner token: %v", err)
	}
	if _, err := p.RunnerWith("mac-mini", again.Secret).Exchange(t); err != nil {
		t.Fatalf("the new runner token: %v", err)
	}
	if _, err := regenerate(t, p.Operator, "missing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing regenerate: %v", err)
	}
}

func TestRegeneratingTheSignedInTokenMovesTheBrowserToANewSession(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	created := newOperator(t, p, "bob")
	initial := signIn(t, p, created.Secret)
	browser := p.WithSession(initial)
	response, err := regenerate(t, browser, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.Secret == created.Secret || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store and a new secret", response.Header().Get("Cache-Control"))
	}
	cookie := sessionIn(response.Header())
	if cookie == nil || !strings.HasPrefix(cookie.Value, identity.SessionPrefix) || cookie.Value == initial.Value || cookie.Value == response.Msg.Secret {
		t.Fatalf("rotated cookie = %+v, want a new opaque session secret", cookie)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge != int(identity.SessionAbsoluteTTL.Seconds()) {
		t.Fatalf("rotated cookie attributes = %+v", cookie)
	}
	if err := reads(t, p.WithSession(cookie)); err != nil {
		t.Fatalf("the rotated cookie: %v", err)
	}
	if err := reads(t, browser); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the old session cookie: %v", err)
	}
}
