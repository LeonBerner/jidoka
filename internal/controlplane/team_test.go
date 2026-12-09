package controlplane

import (
	"bytes"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// Invites go through the generated client as an admin token sends them, and a
// token's audit trail names the token. The OAuth tests cover a person's.
func TestTeamServiceManagesInvitesForAnAdminToken(t *testing.T) {
	f := newFixture(t)
	var logs bytes.Buffer
	f.server.auditLog = newAuditLogger(&logs)
	github := newFakeGitHubOAuth(t)
	github.account(7, "dev")
	f.server.githubAPIBase, f.server.oauthHTTPClient = github.server.URL, github.server.Client()
	team := f.teamClient()

	created, err := team.CreateInvite(t.Context(), withToken(connect.NewRequest(&jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, GithubLogin: "dev"}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := team.CreateInvite(t.Context(), withToken(connect.NewRequest(&jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, GithubLogin: "nobody"}), f.token)); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("an invite for a login GitHub does not know: %v", err)
	}
	if created.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(created.Msg.InviteUrl, "/#/invite#"+identity.InvitePrefix) {
		t.Fatalf("invite = %v, Cache-Control = %q", created.Msg, created.Header().Get("Cache-Control"))
	}
	if invite := created.Msg.Invite; invite.Role != jidokav1.UserRole_USER_ROLE_MEMBER || invite.GithubLogin != "dev" || invite.CreatedBy == "" || invite.ExpiresAt == nil || invite.CreatedAt == nil {
		t.Fatalf("invite = %v", invite)
	}

	listed, err := team.ListInvites(t.Context(), withToken(connect.NewRequest(&jidokav1.ListInvitesRequest{}), f.token))
	if err != nil || len(listed.Msg.Invites) != 1 || listed.Msg.Invites[0].Id != created.Msg.Invite.Id {
		t.Fatalf("invites = %v, err = %v", listed, err)
	}
	if strings.Contains(listed.Msg.String(), created.Msg.InviteUrl) {
		t.Fatal("the list of invites leaked a link")
	}

	regenerated, err := team.RegenerateInvite(t.Context(), withToken(connect.NewRequest(&jidokav1.RegenerateInviteRequest{Id: created.Msg.Invite.Id}), f.token))
	if err != nil || regenerated.Msg.InviteUrl == created.Msg.InviteUrl {
		t.Fatalf("regenerated = %v, err = %v", regenerated, err)
	}
	if _, err := team.RegenerateInvite(t.Context(), withToken(connect.NewRequest(&jidokav1.RegenerateInviteRequest{Id: "inv_missing"}), f.token)); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("regenerate a missing invite: %v", err)
	}

	if _, err := team.RevokeInvite(t.Context(), withToken(connect.NewRequest(&jidokav1.RevokeInviteRequest{Id: created.Msg.Invite.Id}), f.token)); err != nil {
		t.Fatal(err)
	}
	if _, err := team.RevokeInvite(t.Context(), withToken(connect.NewRequest(&jidokav1.RevokeInviteRequest{Id: created.Msg.Invite.Id}), f.token)); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("revoking twice: %v", err)
	}
	if after, err := team.ListInvites(t.Context(), withToken(connect.NewRequest(&jidokav1.ListInvitesRequest{}), f.token)); err != nil || len(after.Msg.Invites) != 0 {
		t.Fatalf("invites after revoking = %v, err = %v", after, err)
	}

	for _, action := range []string{"invite.created", "invite.regenerated", "invite.revoked"} {
		if !strings.Contains(logs.String(), `"action":"`+action+`"`) || !strings.Contains(logs.String(), `"actor_name":"runner-1"`) {
			t.Errorf("no %s audit event naming the token in %s", action, logs.String())
		}
	}
}

func TestTeamServiceRefusesWhatItCannotDo(t *testing.T) {
	f := newFixture(t)
	call := func(request any) error {
		t.Helper()
		var err error
		switch request := request.(type) {
		case *jidokav1.CreateInviteRequest:
			_, err = f.teamClient().CreateInvite(t.Context(), withToken(connect.NewRequest(request), f.token))
		case *jidokav1.UpdateMemberRequest:
			_, err = f.teamClient().UpdateMember(t.Context(), withToken(connect.NewRequest(request), f.token))
		}
		return err
	}
	if err := call(&jidokav1.CreateInviteRequest{GithubLogin: "dev"}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an invite with no role: %v", err)
	}
	if err := call(&jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an invite for nobody: %v", err)
	}
	if err := call(&jidokav1.UpdateMemberRequest{Id: "usr_missing"}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an update that changes nothing: %v", err)
	}
	viewer := jidokav1.UserRole_USER_ROLE_VIEWER
	if err := call(&jidokav1.UpdateMemberRequest{Id: "usr_missing", Role: &viewer}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("an update of a member who is not there: %v", err)
	}
	unspecified := jidokav1.UserRole_USER_ROLE_UNSPECIFIED
	if err := call(&jidokav1.UpdateMemberRequest{Id: "usr_missing", Role: &unspecified}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an update to no role: %v", err)
	}
	members, err := f.teamClient().ListMembers(t.Context(), withToken(connect.NewRequest(&jidokav1.ListMembersRequest{}), f.token))
	if err != nil || len(members.Msg.Members) != 0 || members.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("members = %v, err = %v", members, err)
	}
}
