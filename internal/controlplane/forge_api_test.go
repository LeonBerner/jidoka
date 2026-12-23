package controlplane

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (f *fixture) newForgeToken(t *testing.T, name string, read ...string) string {
	t.Helper()
	boss, err := f.identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.identity.CreateForgeToken(t.Context(), name, read, boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (f *fixture) createReadToken(t *testing.T, token, repository string) (*jidokav1.CreateReadTokenResponse, error) {
	t.Helper()
	request := connect.NewRequest(&jidokav1.CreateReadTokenRequest{Repository: repository})
	request.Header().Set("Authorization", "Bearer "+token)
	response, err := jidokav1connect.NewForgeServiceClient(http.DefaultClient, f.http.URL+"/api").CreateReadToken(t.Context(), request)
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (f *fixture) useForge(host *forgetest.Forge) {
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.server.forges = host.Forges()
}

func TestAForgeTokenGetsATokenThatOnlyReadsItsRepositories(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	var audit bytes.Buffer
	f.server.auditLog = newAuditLogger(&audit)
	host := forgetest.New()
	host.Steps.TokenLifetime = time.Hour
	host.SetPermission("owner/repo", "1", forge.PermissionRead)
	var scopes []forge.TokenScope
	host.StepTokenFunc = func(_ context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
		scopes = append(scopes, scope)
		return "ghs_for_" + repo.Name, nil
	}
	f.useForge(host)
	token := f.newForgeToken(t, "helper", "Owner/Repo", "owner/gone")

	before := time.Now()
	minted, err := f.createReadToken(t, token, "owner/repo")
	if err != nil || minted.Secret != "ghs_for_repo" {
		t.Fatalf("token = %v, err = %v", minted, err)
	}
	if expires := minted.ExpiresAt.AsTime(); expires.Before(before.Add(time.Hour)) || expires.After(time.Now().Add(time.Hour)) {
		t.Errorf("expires = %v", expires)
	}
	for repository, want := range map[string]connect.Code{
		"owner/other": connect.CodePermissionDenied,
		"owner/gone":  connect.CodeFailedPrecondition,
		"nonsense":    connect.CodeInvalidArgument,
	} {
		if _, err := f.createReadToken(t, token, repository); connect.CodeOf(err) != want {
			t.Errorf("%s: err = %v, want %v", repository, err, want)
		}
	}
	if len(scopes) != 1 || scopes[0] != forge.ScopeRead {
		t.Errorf("asked the forge for %v, want one token that reads", scopes)
	}
	log := audit.String()
	for _, want := range []string{`"actor_name":"helper","target":"owner/repo","outcome":"succeeded"`, `"actor_name":"helper","target":"owner/other","outcome":"denied"`} {
		if !strings.Contains(log, want) {
			t.Errorf("audit log has no %s:\n%s", want, log)
		}
	}
	if strings.Contains(log, "ghs_for_") {
		t.Error("the audit log holds the forge token")
	}
}

func TestAForgeTokenGetsNothingWithoutAnAppOrAnAnswer(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	host := forgetest.New()
	host.SetPermission("owner/repo", "1", forge.PermissionRead)
	f.useForge(host)
	token := f.newForgeToken(t, "helper", "owner/repo")
	if _, err := f.createReadToken(t, token, "owner/repo"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "GitHub App") {
		t.Errorf("without an app: err = %v", err)
	}
	host.StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) {
		return "", errors.New("GitHub replied 502: Bad Gateway")
	}
	if _, err := f.createReadToken(t, token, "owner/repo"); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("GitHub is down: err = %v", err)
	}
	if err := f.identity.RevokeToken(t.Context(), "helper"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.createReadToken(t, token, "owner/repo"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("after the revoke: err = %v", err)
	}
}

func TestAForgeTokenReadsOnlyWhatItsOwnerMayReadEvenForAnAdmin(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	host := forgetest.New()
	host.StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) { return "ghs_read", nil }
	f.useForge(host)
	token := f.newForgeToken(t, "helper", "owner/repo")
	if minted, err := f.createReadToken(t, token, "owner/repo"); connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), "boss may not read") {
		t.Errorf("an admin with no access on GitHub got %v, err = %v", minted, err)
	}
	host.SetPermission("owner/repo", "1", forge.PermissionRead)
	if _, err := f.createReadToken(t, token, "owner/repo"); err != nil {
		t.Errorf("with access: err = %v", err)
	}
	host.PermissionFunc = func(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
		return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
	}
	if _, err := f.createReadToken(t, token, "owner/repo"); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("no answer: err = %v", err)
	}
	_, err := f.tokenClient().RegenerateToken(t.Context(), withToken(connect.NewRequest(&jidokav1.RegenerateTokenRequest{Name: "helper"}), f.token))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("an admin regenerated the token: err = %v", err)
	}
	listed, err := f.tokenClient().ListTokens(t.Context(), withToken(connect.NewRequest(&jidokav1.ListTokensRequest{}), f.token))
	if err != nil || !slices.ContainsFunc(listed.Msg.Tokens, func(each *jidokav1.Token) bool { return each.Name == "helper" && each.Owner == "boss" }) {
		t.Errorf("tokens = %v, err = %v; want the owner of helper", listed, err)
	}
}

func TestAForgeTokenCannotSignInOrUseMCP(t *testing.T) {
	f := newFixture(t)
	token := f.newForgeToken(t, "helper", "owner/repo")
	handler := f.http.Config.Handler
	if response := curl(t, handler, http.MethodPost, f.http.URL+"/api/jidoka.v1.IdentityService/SignIn", "", map[string]any{"token": token}); response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "forge token") {
		t.Errorf("sign in = %d %s", response.Code, response.Body)
	}
	if response := curl(t, handler, http.MethodPost, f.http.URL+"/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); response.Code != http.StatusForbidden {
		t.Errorf("MCP = %d %s", response.Code, response.Body)
	}
}
