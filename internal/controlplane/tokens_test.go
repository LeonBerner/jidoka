package controlplane

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// A token made in the web app belongs to the member who made it, so disabling
// them stops it working.
func TestDisablingAMemberStopsTheTokensTheyMade(t *testing.T) {
	of := newOAuthFixture(t, "github:boss")
	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	dev, devCookie := of.createUserWithSession(t, 2, "dev", "dev@team.example", identity.UserRoleAdmin)

	made := of.doReq(http.MethodPost, "/api/jidoka.v1.TokenService/CreateToken", devCookie, "", map[string]any{"name": "dev-laptop", "role": "TOKEN_ROLE_OPERATOR", "scope": "TOKEN_SCOPE_FULL"})
	var created jidokav1.CreateTokenResponse
	if made.Code != http.StatusOK || protojson.Unmarshal(made.Body.Bytes(), &created) != nil {
		t.Fatalf("create token: %d %s", made.Code, made.Body)
	}
	const getMe = "/api/jidoka.v1.IdentityService/GetMe"
	if got := of.doReq(http.MethodPost, getMe, nil, created.Secret, map[string]any{}); got.Code != http.StatusOK {
		t.Fatalf("the new token: %d %s", got.Code, got.Body)
	}
	if got := of.doReq(http.MethodPost, "/api/jidoka.v1.TeamService/UpdateMember", bossCookie, "", map[string]any{"id": dev.ID, "disabled": true}); got.Code != http.StatusOK {
		t.Fatalf("disable dev: %d %s", got.Code, got.Body)
	}
	if got := of.doReq(http.MethodPost, getMe, nil, created.Secret, map[string]any{}); got.Code != http.StatusUnauthorized {
		t.Fatalf("the token after its maker was disabled: %d %s", got.Code, got.Body)
	}
}

// revokeToken revokes a token by name as a token, and returns the response.
func (f *fixture) revokeToken(name, token string) (*connect.Response[jidokav1.RevokeTokenResponse], error) {
	return f.tokenClient().RevokeToken(context.Background(), withToken(connect.NewRequest(&jidokav1.RevokeTokenRequest{Name: name}), token))
}

// regenerateToken regenerates a token by name as a token.
func (f *fixture) regenerateToken(name, token string) (*connect.Response[jidokav1.RegenerateTokenResponse], error) {
	return f.tokenClient().RegenerateToken(context.Background(), withToken(connect.NewRequest(&jidokav1.RegenerateTokenRequest{Name: name}), token))
}

func TestTokensListWithoutSecretsAndRevokeFromTheWebApp(t *testing.T) {
	f := newFixture(t)
	runnerToken, err := f.identity.CreateToken(t.Context(), "vm-runner", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.CreateToken(t.Context(), "alice", identity.RoleOperator); err != nil {
		t.Fatal(err)
	}
	list, err := f.tokenClient().ListTokens(t.Context(), withToken(connect.NewRequest(&jidokav1.ListTokensRequest{}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	found := list.Msg.Tokens
	if len(found) != 3 {
		t.Fatalf("tokens = %v", found)
	}
	me, vm, alice := found[0], found[1], found[2]
	prefix := func(secret string) string { return secret[:len(identity.TokenPrefix)+4] }
	if me.Name != "runner-1" || me.Role != jidokav1.TokenRole_TOKEN_ROLE_ANY || me.Scope != jidokav1.TokenScope_TOKEN_SCOPE_FULL || !me.Current || me.LastUsedAt == nil || me.Prefix != prefix(f.token) || me.CreatedAt == nil || me.RevokedAt != nil {
		t.Fatalf("the caller's token = %v", me)
	}
	if vm.Role != jidokav1.TokenRole_TOKEN_ROLE_RUNNER || vm.Scope != jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED || vm.Current || vm.LastUsedAt != nil || vm.Prefix != prefix(runnerToken) {
		t.Fatalf("the runner's token = %v", vm)
	}
	if alice.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || alice.Scope != jidokav1.TokenScope_TOKEN_SCOPE_FULL || alice.Current {
		t.Fatalf("alice's token = %v", alice)
	}
	if body := protojson.Format(list.Msg); strings.Contains(body, f.token) || strings.Contains(body, runnerToken) || strings.Contains(body, "hash") {
		t.Fatalf("a token leaked: %s", body)
	}

	// A runner's token cannot list, create, regenerate or revoke tokens.
	if _, err := f.listTokens(runnerToken); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a runner listed tokens: %v", err)
	}
	_, err = f.tokenClient().CreateToken(t.Context(), withToken(connect.NewRequest(&jidokav1.CreateTokenRequest{Name: "rogue", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL}), runnerToken))
	if codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a runner created a token: %v", err)
	}
	if _, err := f.regenerateToken("alice", runnerToken); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a runner regenerated a token: %v", err)
	}
	if _, err := f.revokeToken("alice", runnerToken); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a runner revoked a token: %v", err)
	}

	revoked, err := f.revokeToken("vm-runner", f.token)
	if err != nil {
		t.Fatal(err)
	}
	if got := tokenByName(revoked.Msg.Tokens, "vm-runner"); got == nil || got.RevokedAt == nil || len(revoked.Msg.Tokens) != 3 {
		t.Fatalf("tokens = %v", revoked.Msg.Tokens)
	}
	if sessionCookieIn(revoked.Header()) != nil {
		t.Fatal("revoking another token touched this browser's cookie")
	}
	if _, err := f.runnerClient().ListRunners(t.Context(), withToken(connect.NewRequest(&jidokav1.ListRunnersRequest{}), runnerToken)); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a revoked token still works: %v", err)
	}
	if _, err := f.revokeToken("vm-runner", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("revoking twice: %v", err)
	}

	// Revoking your own token ends your sign-in.
	own, err := f.revokeToken("runner-1", f.token)
	if err != nil {
		t.Fatal(err)
	}
	if cleared := sessionCookieIn(own.Header()); cleared == nil || cleared.Name != sessionCookie || cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("cookie = %+v, want a cleared session cookie", cleared)
	}
	if _, err := f.listTokens(f.token); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("a revoked token still works: %v", err)
	}
}

// A browser signed in as a token that is revoked from that browser is signed
// out, and cannot use its cookie again.
func TestRevokingTheSignedInTokenClearsTheBrowsersCookie(t *testing.T) {
	f := newFixture(t)
	bob := f.mustCreateToken(t, "bob", jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, jidokav1.TokenScope_TOKEN_SCOPE_FULL)
	cookie := f.signInCookie(t, bob.Secret)

	revoked, err := f.tokenClient().RevokeToken(t.Context(), asSession(connect.NewRequest(&jidokav1.RevokeTokenRequest{Name: "bob"}), cookie))
	if err != nil {
		t.Fatal(err)
	}
	if cleared := sessionCookieIn(revoked.Header()); cleared == nil || cleared.Value != "" || cleared.MaxAge >= 0 || !cleared.HttpOnly || cleared.Path != "/" {
		t.Fatalf("cookie = %+v, want a cleared session cookie", cleared)
	}
	if got := f.withCookie(t, http.MethodGet, listJobsPath, cookie.Value); got.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the revoked token's session still worked: %d", got.StatusCode)
	}

	// Revoking another token from a cookie leaves the cookie alone.
	carolToken := f.mustCreateToken(t, "carol", jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, jidokav1.TokenScope_TOKEN_SCOPE_FULL)
	carol := f.signInCookie(t, carolToken.Secret)
	f.mustCreateToken(t, "dave", jidokav1.TokenRole_TOKEN_ROLE_RUNNER, jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED)
	revoked, err = f.tokenClient().RevokeToken(t.Context(), asSession(connect.NewRequest(&jidokav1.RevokeTokenRequest{Name: "dave"}), carol))
	if err != nil || sessionCookieIn(revoked.Header()) != nil {
		t.Fatalf("revoking dave: err = %v, cookie = %+v", err, sessionCookieIn(revoked.Header()))
	}
}

func TestCreateAndRegenerateTokensFromTheWebApp(t *testing.T) {
	f := newFixture(t)

	// Invalid requests are refused. An operator token needs a scope, and a
	// runner token has none.
	for name, request := range map[string]*jidokav1.CreateTokenRequest{
		"a blank name":          {Name: "   ", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"a slash in the name":   {Name: "bad/name", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"no role":               {Name: "bob", Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"the any role":          {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_ANY, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
		"an operator, no scope": {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR},
		"a runner, read scope":  {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER, Scope: jidokav1.TokenScope_TOKEN_SCOPE_READ},
		"a runner, full scope":  {Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL},
	} {
		if _, err := f.createToken(t, request); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("create with %s: err = %v, want invalid_argument", name, err)
		}
	}

	// Creating a person token returns it once, with a prefix, and it works immediately.
	response, err := f.createToken(t, &jidokav1.CreateTokenRequest{Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: jidokav1.TokenScope_TOKEN_SCOPE_FULL})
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
	if len(created.Tokens) != 2 || tokenByName(created.Tokens, "bob") == nil {
		t.Fatalf("tokens = %v", created.Tokens)
	}
	if _, err := f.listTokens(created.Secret); err != nil {
		t.Fatalf("created token did not authenticate: %v", err)
	}
	// A duplicate active name is already_exists.
	if _, err := f.createToken(t, &jidokav1.CreateTokenRequest{Name: "bob", Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER}); codeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate: err = %v", err)
	}

	// Listing never returns the plaintext token again.
	listed, err := f.listTokens(f.token)
	if err != nil || tokenByName(listed, "bob").Prefix != created.Token.Prefix {
		t.Fatalf("list = %v, err = %v", listed, err)
	}
	for _, token := range listed {
		if strings.Contains(protojson.Format(token), created.Secret) {
			t.Fatalf("list leaked the secret: %v", token)
		}
	}

	// Creating a runner token gives it the runner role and no scope.
	runnerCreated := f.mustCreateToken(t, "mac-mini", jidokav1.TokenRole_TOKEN_ROLE_RUNNER, jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED)
	if runnerCreated.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_RUNNER || runnerCreated.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED || !strings.HasPrefix(runnerCreated.Secret, identity.TokenPrefix) {
		t.Fatalf("runnerCreated = %v", runnerCreated)
	}

	// Regenerating revokes the old token and returns a new one with the same name and role.
	regenerated, err := f.regenerateToken("mac-mini", f.token)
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
	if sessionCookieIn(regenerated.Header()) != nil {
		t.Fatal("regenerating another token touched the cookie")
	}
	if oldResp, _ := f.call(t, http.MethodPost, exchangePath, runnerCreated.Secret, struct{}{}); oldResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old runner token still works: %d", oldResp.StatusCode)
	}
	if newResp, _ := f.call(t, http.MethodPost, exchangePath, again.Secret, struct{}{}); newResp.StatusCode != http.StatusOK {
		t.Fatalf("new runner token failed: %d", newResp.StatusCode)
	}
	if _, err := f.regenerateToken("missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing regenerate: %v", err)
	}
}

// Regenerating the token a browser signed in with moves that browser to a
// session for the new secret, so it stays signed in and the old session ends.
func TestRegeneratingTheSignedInTokenMovesTheBrowserToANewSession(t *testing.T) {
	f := newFixture(t)
	created := f.mustCreateToken(t, "bob", jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, jidokav1.TokenScope_TOKEN_SCOPE_FULL)
	initialCookie := f.signInCookie(t, created.Secret)

	response, err := f.tokenClient().RegenerateToken(t.Context(), asSession(connect.NewRequest(&jidokav1.RegenerateTokenRequest{Name: "bob"}), initialCookie))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.Secret == created.Secret || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("self regen = %v, Cache-Control = %q", response.Msg, response.Header().Get("Cache-Control"))
	}
	cookie := sessionCookieIn(response.Header())
	if cookie == nil || !strings.HasPrefix(cookie.Value, identity.SessionPrefix) || cookie.Value == initialCookie.Value || cookie.Value == response.Msg.Secret {
		t.Fatalf("rotated cookie = %+v, want fresh opaque session secret", cookie)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge != int(sessionMaxAge.Seconds()) {
		t.Fatalf("rotated cookie attributes = %+v", cookie)
	}
	if got := f.withCookie(t, http.MethodGet, listJobsPath, cookie.Value); got.StatusCode != http.StatusOK {
		t.Fatalf("rotated cookie did not work: %d", got.StatusCode)
	}
	if got := f.withCookie(t, http.MethodGet, listJobsPath, initialCookie.Value); got.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old session cookie still worked: %d", got.StatusCode)
	}
}

func TestCreateAndRegenerateScopedBotTokensFromTheWebApp(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	// Create a run-scoped and a read-scoped bot token.
	runCreated := f.mustCreateToken(t, "grokbot", jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, jidokav1.TokenScope_TOKEN_SCOPE_RUN)
	if runCreated.Token.Name != "grokbot" || runCreated.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || runCreated.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_RUN || !strings.HasPrefix(runCreated.Secret, identity.TokenPrefix) {
		t.Fatalf("runCreated = %v", runCreated)
	}
	readCreated := f.mustCreateToken(t, "watcher", jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, jidokav1.TokenScope_TOKEN_SCOPE_READ)
	if readCreated.Token.Name != "watcher" || readCreated.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_READ {
		t.Fatalf("readCreated = %v", readCreated)
	}

	// ListTokens says what each token may do.
	list, err := f.listTokens(f.token)
	if err != nil {
		t.Fatal(err)
	}
	if tokenByName(list, "grokbot").Scope != jidokav1.TokenScope_TOKEN_SCOPE_RUN || tokenByName(list, "watcher").Scope != jidokav1.TokenScope_TOKEN_SCOPE_READ || tokenByName(list, "runner-1").Scope != jidokav1.TokenScope_TOKEN_SCOPE_FULL {
		t.Fatalf("tokens = %v", list)
	}

	// Scoped tokens cannot manage tokens, and their MCP scopes are enforced.
	for name, secret := range map[string]string{"run": runCreated.Secret, "read": readCreated.Secret} {
		if _, err := f.listTokens(secret); codeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("%s token on ListTokens: %v, want permission_denied", name, err)
		}
	}
	if res := f.mcpTool(t, readCreated.Secret, "get_stats", nil); res.IsError {
		t.Fatalf("read token get_stats failed: %s", res.Content[0].Text)
	}
	if res := f.mcpTool(t, readCreated.Secret, "create_job", map[string]any{"key": "denied", "repository": "owner/repo", "prompt": "Denied"}); !res.IsError || !strings.Contains(res.Content[0].Text, "permission_denied") {
		t.Fatalf("read token create_job = %+v, want permission_denied", res)
	}
	if res := f.mcpTool(t, runCreated.Secret, "create_job", map[string]any{"key": "allowed", "repository": "owner/repo", "prompt": "Allowed"}); res.IsError {
		t.Fatalf("run token create_job failed: %s", res.Content[0].Text)
	}

	// Regenerating preserves scope.
	regenerated, err := f.regenerateToken("grokbot", f.token)
	if err != nil {
		t.Fatal(err)
	}
	if regen := regenerated.Msg; regen.Secret == runCreated.Secret || regen.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || regen.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_RUN {
		t.Fatalf("regen = %v", regen)
	}
}
