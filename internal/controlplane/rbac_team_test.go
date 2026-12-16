package controlplane

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (of *oauthFixture) createUserWithSession(t *testing.T, ghID int64, login, email, role string) (identity.User, *http.Cookie) {
	t.Helper()
	_, secret, err := of.identity.CreateInvite(t.Context(), role, identity.GitHubAccount{ID: strconv.FormatInt(ghID, 10), Login: login}, "", "cli")
	if err != nil {
		t.Fatal(err)
	}
	of.gh.setIdentity(ghID, login, strings.ToUpper(login[:1])+login[1:], "https://avatars.githubusercontent.com/u/1", []map[string]any{
		{"email": email, "primary": true, "verified": true},
	})
	resp, cookie := of.doOAuthLogin(t, "/", of.prepareInvite(t, secret))
	if resp.StatusCode != http.StatusFound || cookie == nil {
		t.Fatalf("login for %s failed: status=%d loc=%q", login, resp.StatusCode, resp.Header.Get("Location"))
	}
	user, err := of.identity.FindUserByIDOrLogin(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	return user, cookie
}

// call sends one call to the control plane.
func (of *oauthFixture) call(t *testing.T, method, path, token string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return curl(t, of.h, method, "http://jidoka.example.com"+path, token, body, cookies...)
}

// decodeCall reads a Connect JSON response into a message.
func decodeCall(t *testing.T, rec *httptest.ResponseRecorder, message proto.Message) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := protojson.Unmarshal(rec.Body.Bytes(), message); err != nil {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
}

// The last active admin cannot be demoted or disabled, so a team cannot lock
// itself out.
func TestTheSoleAdminCannotBeDemotedOrDisabled(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	boss, _ := of.identity.FindUserByIDOrLogin(t.Context(), "boss")
	for _, change := range []map[string]any{{"id": boss.ID, "role": "USER_ROLE_MEMBER"}, {"id": boss.ID, "disabled": true}} {
		rec := of.call(t, http.MethodPost, "/api/jidoka.v1.TeamService/UpdateMember", "", change, bossCookie)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"failed_precondition"`) {
			t.Fatalf("change %v to the sole admin = %d: %s", change, rec.Code, rec.Body.String())
		}
	}
}

func TestTeamManagementOffboardingCascadeAndAudit(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	if err := of.server.factoryStore.AddProject(t.Context(), "owner/repo", "boss"); err != nil {
		t.Fatal(err)
	}
	const (
		updateMember     = "/api/jidoka.v1.TeamService/UpdateMember"
		createInvite     = "/api/jidoka.v1.TeamService/CreateInvite"
		prepareInvite    = "/api/jidoka.v1.IdentityService/PrepareInvite"
		regenerateInvite = "/api/jidoka.v1.TeamService/RegenerateInvite"
	)

	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	boss, _ := of.identity.FindUserByIDOrLogin(t.Context(), "boss")

	// 2. Team invite create / regenerate / revoke + conflict on existing user.
	of.gh.account(2, "dev")
	createRec := of.call(t, http.MethodPost, createInvite, "", map[string]any{"role": "USER_ROLE_MEMBER", "githubLogin": "dev"}, bossCookie)
	if createRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create invite Cache-Control = %q", createRec.Header().Get("Cache-Control"))
	}
	var created jidokav1.CreateInviteResponse
	decodeCall(t, createRec, &created)
	oldSecret := strings.TrimPrefix(created.InviteUrl, "https://jidoka.example.com/#/invite#")
	if !strings.HasPrefix(oldSecret, identity.InvitePrefix) || created.Invite.Role != jidokav1.UserRole_USER_ROLE_MEMBER || created.Invite.GithubLogin != "dev" {
		t.Fatalf("unexpected invite = %v", &created)
	}

	// Regenerating rotates secret (old secret fails PrepareInvite, new secret succeeds).
	regenRec := of.call(t, http.MethodPost, regenerateInvite, "", map[string]any{"id": created.Invite.Id}, bossCookie)
	var regened jidokav1.RegenerateInviteResponse
	decodeCall(t, regenRec, &regened)
	newSecret := strings.TrimPrefix(regened.InviteUrl, "https://jidoka.example.com/#/invite#")
	if newSecret == oldSecret {
		t.Fatal("regenerate did not rotate secret")
	}
	if rec := of.call(t, http.MethodPost, prepareInvite, "", map[string]string{"token": oldSecret}); rec.Code != http.StatusNotFound {
		t.Fatalf("old rotated secret = %d, want 404", rec.Code)
	}
	var prepared jidokav1.PrepareInviteResponse
	decodeCall(t, of.call(t, http.MethodPost, prepareInvite, "", map[string]string{"token": newSecret}), &prepared)
	if prepared.Role != jidokav1.UserRole_USER_ROLE_MEMBER || prepared.TargetHint != "github:dev" || prepared.StartUrl != "/auth/github/start" {
		t.Fatalf("prepared = %v", &prepared)
	}

	// List invites never leaks secret or hash.
	listInvRec := of.call(t, http.MethodPost, "/api/jidoka.v1.TeamService/ListInvites", "", map[string]any{}, bossCookie)
	var invites jidokav1.ListInvitesResponse
	decodeCall(t, listInvRec, &invites)
	if len(invites.Invites) != 1 || strings.Contains(listInvRec.Body.String(), newSecret) || strings.Contains(listInvRec.Body.String(), "hash") {
		t.Fatalf("list invites leaked a secret or lost the invite: %s", listInvRec.Body.String())
	}

	// Dev accepts invite; immediate role downgrade takes effect on existing session.
	of.gh.setIdentity(2, "dev", "Dev", "https://avatars.githubusercontent.com/u/2", []map[string]any{{"email": "dev@team.example", "primary": true, "verified": true}})
	_, devCookie := of.doOAuthLogin(t, "/", of.prepareInvite(t, newSecret))
	dev, _ := of.identity.FindUserByIDOrLogin(t.Context(), "dev")

	// Creating invite for existing user is already_exists.
	if rec := of.call(t, http.MethodPost, createInvite, "", map[string]any{"role": "USER_ROLE_MEMBER", "githubLogin": "dev"}, bossCookie); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate invite for existing user = %d, want 409", rec.Code)
	}

	// Demote dev to viewer. Dev's existing cookie immediately loses CreateJob.
	var demoted jidokav1.UpdateMemberResponse
	decodeCall(t, of.call(t, http.MethodPost, updateMember, "", map[string]any{"id": dev.ID, "role": "USER_ROLE_VIEWER"}, bossCookie), &demoted)
	if demoted.Member.Role != jidokav1.UserRole_USER_ROLE_VIEWER || demoted.Member.GithubLogin != "dev" {
		t.Fatalf("demoted = %v", demoted.Member)
	}
	if rec := of.call(t, http.MethodPost, "/api/jidoka.v1.JobService/CreateJob", "", map[string]any{"key": "k2", "pipeline": "default", "repository": "owner/repo", "prompt": "hi"}, devCookie); rec.Code != http.StatusForbidden {
		t.Fatalf("demoted member still ran job = %d, want 403", rec.Code)
	}

	// 3. Disabling dev (even with only 1 active admin) succeeds, revokes all active sessions, and blocks re-login.
	var disabled jidokav1.UpdateMemberResponse
	decodeCall(t, of.call(t, http.MethodPost, updateMember, "", map[string]any{"id": dev.ID, "disabled": true}, bossCookie), &disabled)
	if disabled.Member.DisabledAt == nil {
		t.Fatalf("disabled member = %v", disabled.Member)
	}
	if rec := of.call(t, http.MethodPost, "/api/jidoka.v1.IdentityService/GetMe", "", map[string]any{}, devCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user's existing session still worked = %d, want 401", rec.Code)
	}
	resp, disabledCookie := of.doOAuthLogin(t, "/", nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/#/sign-in?error=disabled" || disabledCookie != nil {
		t.Fatalf("disabled user re-login = %d loc=%q cookie=%+v", resp.StatusCode, resp.Header.Get("Location"), disabledCookie)
	}

	// Re-enabling dev allows them to sign in again.
	var enabled jidokav1.UpdateMemberResponse
	decodeCall(t, of.call(t, http.MethodPost, updateMember, "", map[string]any{"id": dev.ID, "disabled": false}, bossCookie), &enabled)
	if enabled.Member.DisabledAt != nil {
		t.Fatalf("re-enabled member = %v", enabled.Member)
	}
	resp, devCookie2 := of.doOAuthLogin(t, "/", nil)
	if resp.StatusCode != http.StatusFound || devCookie2 == nil {
		t.Fatalf("re-enabled user login failed: %d loc=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// 4. Concurrent last-admin guard: promote dev to admin, then concurrently try to disable BOTH boss and dev.
	if rec := of.call(t, http.MethodPost, updateMember, "", map[string]any{"id": dev.ID, "role": "USER_ROLE_ADMIN"}, bossCookie); rec.Code != http.StatusOK {
		t.Fatalf("promote dev = %d", rec.Code)
	}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes[0] = of.call(t, http.MethodPost, updateMember, "", map[string]any{"id": boss.ID, "disabled": true}, devCookie2).Code
	}()
	go func() {
		defer wg.Done()
		codes[1] = of.call(t, http.MethodPost, updateMember, "", map[string]any{"id": dev.ID, "disabled": true}, bossCookie).Code
	}()
	wg.Wait()
	members, err := of.identity.ListUsers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	activeAdmins := 0
	for _, m := range members {
		if m.Role == identity.UserRoleAdmin && m.DisabledAt == nil {
			activeAdmins++
		}
	}
	if activeAdmins < 1 {
		t.Fatalf("concurrent disables left %d active admins (codes=%v)", activeAdmins, codes)
	}

	// 5. Verify structured slog JSON audit events were emitted.
	logs := of.logs.String()
	for _, action := range []string{"invite.created", "invite.regenerated", "member.role_changed", "member.disabled", "member.enabled"} {
		if !strings.Contains(logs, `"action":"`+action+`"`) {
			t.Errorf("missing audit action %q in logs", action)
		}
	}
}

// Revoking an invite takes it out of the list and its link stops working.
func TestRevokingAnInviteEndsItsLink(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	var created jidokav1.CreateInviteResponse
	decodeCall(t, of.call(t, http.MethodPost, "/api/jidoka.v1.TeamService/CreateInvite", "", map[string]any{"role": "USER_ROLE_VIEWER", "email": "obs@team.example"}, bossCookie), &created)
	secret := strings.TrimPrefix(created.InviteUrl, "https://jidoka.example.com/#/invite#")

	if rec := of.call(t, http.MethodPost, "/api/jidoka.v1.TeamService/RevokeInvite", "", map[string]any{"id": created.Invite.Id}, bossCookie); rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := of.call(t, http.MethodPost, "/api/jidoka.v1.IdentityService/PrepareInvite", "", map[string]string{"token": secret}); rec.Code != http.StatusNotFound {
		t.Fatalf("a revoked invite's link = %d, want 404", rec.Code)
	}
	var invites jidokav1.ListInvitesResponse
	decodeCall(t, of.call(t, http.MethodPost, "/api/jidoka.v1.TeamService/ListInvites", "", map[string]any{}, bossCookie), &invites)
	if len(invites.Invites) != 0 {
		t.Fatalf("invites = %v", invites.Invites)
	}
	if !strings.Contains(of.logs.String(), `"action":"invite.revoked"`) {
		t.Errorf("missing the invite.revoked audit event")
	}
}
