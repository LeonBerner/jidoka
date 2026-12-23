package controlplane_test

import (
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func startWithBoss(t *testing.T) (*planetest.Plane, *planetest.GitHubAPI, *planetest.Client, string) {
	t.Helper()
	p, github := startWithGitHubSignIn(t, "github-id:1")
	github.SignsIn(1, "boss", planetest.Email{Address: "boss@team.example", Verified: true})
	boss := signedInWithGitHub(t, p, github, nil)
	return p, github, boss, idOf(t, boss)
}

func idOf(t *testing.T, person *planetest.Client) string {
	t.Helper()
	return planetest.Must(t, person.Identity.GetMe, &jidokav1.GetMeRequest{}).GetUser().GetId()
}

func withRole(id string, role jidokav1.UserRole) *jidokav1.UpdateMemberRequest {
	return &jidokav1.UpdateMemberRequest{Id: id, Role: &role}
}

func turned(id string, off bool) *jidokav1.UpdateMemberRequest {
	return &jidokav1.UpdateMemberRequest{Id: id, Disabled: &off}
}

func TestTheSoleAdminCannotBeDemotedOrDisabled(t *testing.T) {
	_, _, boss, id := startWithBoss(t)
	for name, change := range map[string]*jidokav1.UpdateMemberRequest{"demoted": withRole(id, jidokav1.UserRole_USER_ROLE_MEMBER), "disabled": turned(id, true)} {
		if _, err := planetest.Call(t, boss.Team.UpdateMember, change); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("the sole admin was %s: %v", name, err)
		}
	}
}

func TestTeamManagementOffboardingCascadeAndAudit(t *testing.T) {
	p, github, boss, bossID := startWithBoss(t)
	github.AddAccount(2, "dev")
	invite := &jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, GithubLogin: "dev"}
	created, err := boss.Team.CreateInvite(t.Context(), connect.NewRequest(invite))
	if err != nil {
		t.Fatal(err)
	}
	oldSecret := strings.TrimPrefix(created.Msg.InviteUrl, publicURL+"/#/invite#")
	if created.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(oldSecret, identity.InvitePrefix) || created.Msg.Invite.Role != jidokav1.UserRole_USER_ROLE_MEMBER || created.Msg.Invite.GithubLogin != "dev" {
		t.Fatalf("invite = %v, Cache-Control = %q", created.Msg, created.Header().Get("Cache-Control"))
	}

	regenerated := planetest.Must(t, boss.Team.RegenerateInvite, &jidokav1.RegenerateInviteRequest{Id: created.Msg.Invite.Id})
	newSecret := strings.TrimPrefix(regenerated.InviteUrl, publicURL+"/#/invite#")
	if newSecret == oldSecret {
		t.Fatal("regenerate did not rotate secret")
	}
	if _, err := planetest.Call(t, p.Anyone().Identity.PrepareInvite, &jidokav1.PrepareInviteRequest{Token: oldSecret}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the old secret: %v, want NOT_FOUND", err)
	}
	prepared, cookie := prepareInvite(t, p, newSecret)
	if prepared.Role != jidokav1.UserRole_USER_ROLE_MEMBER || prepared.TargetHint != "github:dev" || prepared.StartUrl != "/auth/github/start" {
		t.Fatalf("prepared = %v", prepared)
	}
	listed := boss.Post(t, "/api/jidoka.v1.TeamService/ListInvites", map[string]any{})
	if strings.Count(listed.Body, created.Msg.Invite.Id) != 1 || strings.Contains(listed.Body, newSecret) || strings.Contains(listed.Body, "hash") {
		t.Fatalf("list invites leaked a secret or lost the invite: %s", listed.Body)
	}

	github.SignsIn(2, "dev", planetest.Email{Address: "dev@team.example", Verified: true})
	dev := signedInWithGitHub(t, p, github, cookie)
	devID := idOf(t, dev)
	if _, err := planetest.Call(t, boss.Team.CreateInvite, invite); planetest.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("an invite for a member: %v, want ALREADY_EXISTS", err)
	}

	demoted := planetest.Must(t, boss.Team.UpdateMember, withRole(devID, jidokav1.UserRole_USER_ROLE_VIEWER)).Member
	if demoted.Role != jidokav1.UserRole_USER_ROLE_VIEWER || demoted.GithubLogin != "dev" {
		t.Fatalf("demoted = %v", demoted)
	}
	if _, err := planetest.Call(t, dev.Jobs.CreateJob, planetest.NewJob("k2")); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("the demoted member started a job: %v", err)
	}

	if disabled := planetest.Must(t, boss.Team.UpdateMember, turned(devID, true)).Member; disabled.DisabledAt == nil {
		t.Fatalf("disabled member = %v", disabled)
	}
	if _, err := me(t, dev); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("the session of a disabled member: %v", err)
	}
	if location, session := signInWithGitHub(t, p, github, "/", nil); location != "/#/sign-in?error=disabled" || session != nil {
		t.Fatalf("a disabled member signed in again: %q, cookie = %v", location, session)
	}

	if enabled := planetest.Must(t, boss.Team.UpdateMember, turned(devID, false)).Member; enabled.DisabledAt != nil {
		t.Fatalf("enabled member = %v", enabled)
	}
	dev = signedInWithGitHub(t, p, github, nil)
	planetest.Must(t, boss.Team.UpdateMember, withRole(devID, jidokav1.UserRole_USER_ROLE_ADMIN))
	var wait sync.WaitGroup
	errs := make([]error, 2)
	wait.Go(func() { _, errs[0] = dev.Team.UpdateMember(t.Context(), connect.NewRequest(turned(bossID, true))) })
	wait.Go(func() { _, errs[1] = boss.Team.UpdateMember(t.Context(), connect.NewRequest(turned(devID, true))) })
	wait.Wait()
	admins := 0
	for _, member := range planetest.Must(t, p.Operator.Team.ListMembers, &jidokav1.ListMembersRequest{}).Members {
		if member.Role == jidokav1.UserRole_USER_ROLE_ADMIN && member.DisabledAt == nil {
			admins++
		}
	}
	if admins < 1 {
		t.Fatalf("concurrent disables left %d active admins (%v)", admins, errs)
	}

	for _, action := range []string{"invite.created", "invite.regenerated", "member.role_changed", "member.disabled", "member.enabled"} {
		if len(p.Log.Audit(action)) == 0 {
			t.Errorf("no %s in the audit log", action)
		}
	}
}

func TestRevokingAnInviteEndsItsLink(t *testing.T) {
	p, _, boss, _ := startWithBoss(t)
	created := planetest.Must(t, boss.Team.CreateInvite, &jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_VIEWER, Email: "obs@team.example"})
	planetest.Must(t, boss.Team.RevokeInvite, &jidokav1.RevokeInviteRequest{Id: created.Invite.Id})
	if _, err := planetest.Call(t, p.Anyone().Identity.PrepareInvite, &jidokav1.PrepareInviteRequest{Token: secretOf(t, created.InviteUrl)}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a revoked invite's link: %v, want NOT_FOUND", err)
	}
	if invites := planetest.Must(t, boss.Team.ListInvites, &jidokav1.ListInvitesRequest{}).Invites; len(invites) != 0 {
		t.Fatalf("invites = %v", invites)
	}
	if len(p.Log.Audit("invite.revoked")) != 1 {
		t.Errorf("missing the invite.revoked audit event")
	}
}
