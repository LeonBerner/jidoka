package controlplane_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

func startOnForge(t *testing.T) (*planetest.Plane, *forgetest.Forge, *planetest.Person) {
	t.Helper()
	host := forgetest.New()
	p := planetest.Start(t, planetest.Options{Forges: host.Forges()})
	return p, host, p.NewTeam(t).Admin
}

func newForgeToken(t *testing.T, p *planetest.Plane, owner *planetest.Person, read ...string) string {
	t.Helper()
	token, err := p.Stores.Identity.CreateForgeToken(t.Context(), "helper", read, owner.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func readToken(t *testing.T, by *planetest.Client, repository string) (*jidokav1.CreateReadTokenResponse, error) {
	t.Helper()
	return planetest.Call(t, by.Forge.CreateReadToken, &jidokav1.CreateReadTokenRequest{Repository: repository})
}

func TestAForgeTokenGetsATokenThatOnlyReadsItsRepositories(t *testing.T) {
	p, host, boss := startOnForge(t)
	host.Steps.TokenLifetime = time.Hour
	host.SetPermission("owner/repo", "1", forge.PermissionRead)
	var scopes []forge.TokenScope
	host.StepTokenFunc = func(_ context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
		scopes = append(scopes, scope)
		return "ghs_for_" + repo.Name, nil
	}
	helper := p.WithToken(newForgeToken(t, p, boss, "Owner/Repo", "owner/gone"))

	before := time.Now()
	minted, err := readToken(t, helper, "owner/repo")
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
		if _, err := readToken(t, helper, repository); planetest.CodeOf(err) != want {
			t.Errorf("%s: err = %v, want %v", repository, err, want)
		}
	}
	if len(scopes) != 1 || scopes[0] != forge.ScopeRead {
		t.Errorf("asked the forge for %v, want one token that reads", scopes)
	}
	log := p.Log.String()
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
	p, host, boss := startOnForge(t)
	host.SetPermission("owner/repo", "1", forge.PermissionRead)
	helper := p.WithToken(newForgeToken(t, p, boss, "owner/repo"))
	if _, err := readToken(t, helper, "owner/repo"); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "GitHub App") {
		t.Errorf("without an app: err = %v", err)
	}
	host.StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) {
		return "", errors.New("GitHub replied 502: Bad Gateway")
	}
	if _, err := readToken(t, helper, "owner/repo"); planetest.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("GitHub is down: err = %v", err)
	}
	if _, err := revoke(t, p.Operator, "helper"); err != nil {
		t.Fatal(err)
	}
	if _, err := readToken(t, helper, "owner/repo"); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("after the revoke: err = %v", err)
	}
}

func TestAForgeTokenReadsOnlyWhatItsOwnerMayReadEvenForAnAdmin(t *testing.T) {
	p, host, boss := startOnForge(t)
	host.StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) { return "ghs_read", nil }
	helper := p.WithToken(newForgeToken(t, p, boss, "owner/repo"))
	if minted, err := readToken(t, helper, "owner/repo"); planetest.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), "boss may not read") {
		t.Errorf("an admin with no access on GitHub got %v, err = %v", minted, err)
	}
	host.SetPermission("owner/repo", "1", forge.PermissionRead)
	if _, err := readToken(t, helper, "owner/repo"); err != nil {
		t.Errorf("with access: err = %v", err)
	}
	host.PermissionFunc = func(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
		return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
	}
	if _, err := readToken(t, helper, "owner/repo"); planetest.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("no answer: err = %v", err)
	}
	if _, err := regenerate(t, p.Operator, "helper"); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("an admin regenerated the token: err = %v", err)
	}
	listed := planetest.Must(t, p.Operator.Tokens.ListTokens, &jidokav1.ListTokensRequest{})
	if !slices.ContainsFunc(listed.Tokens, func(each *jidokav1.Token) bool { return each.Name == "helper" && each.Owner == "boss" }) {
		t.Errorf("tokens = %v; want the owner of helper", listed)
	}
}

func TestAForgeTokenCannotSignInOrUseMCP(t *testing.T) {
	p, _, boss := startOnForge(t)
	token := newForgeToken(t, p, boss, "owner/repo")
	if answer := p.Anyone().Post(t, signInPath, map[string]any{"token": token}); answer.Status != http.StatusForbidden || !strings.Contains(string(answer.Body), "forge token") {
		t.Errorf("sign in = %d %s", answer.Status, answer.Body)
	}
	if answer := p.WithToken(token).Post(t, "/mcp", rpc("tools/list", nil)); answer.Status != http.StatusForbidden {
		t.Errorf("MCP = %d %s", answer.Status, answer.Body)
	}
}
