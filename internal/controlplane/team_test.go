package controlplane

import (
	"bytes"
	"net/http"
	"slices"
	"strconv"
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

// An admin links a member to the account that has a login on a Forgejo, by
// that account's ID, and unlinks it again. The members list says which forges
// an admin may link: every configured one but GitHub, whose account comes only
// from signing in.
func TestAnAdminLinksAndUnlinksAMembersForgejoAccount(t *testing.T) {
	f, forgejo := newForgejoFixture(t)
	var logs bytes.Buffer
	f.server.auditLog = newAuditLogger(&logs)
	ctx := t.Context()
	boss, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := f.identity.CreateInvite(ctx, identity.UserRoleMember, identity.GitHubAccount{ID: "2", Login: "dev"}, "", boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "2", Login: "dev"}, "", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	ana := strconv.FormatInt(forgejo.AddAccount("ana"), 10)
	team := f.teamClient()
	link := func(member, host, login string) (*jidokav1.Member, error) {
		t.Helper()
		reply, err := team.LinkForgeAccount(ctx, withToken(connect.NewRequest(&jidokav1.LinkForgeAccountRequest{MemberId: member, Host: host, Login: login}), f.token))
		if err != nil {
			return nil, err
		}
		return reply.Msg.Member, nil
	}
	unlink := func(member, host string) (*jidokav1.Member, error) {
		t.Helper()
		reply, err := team.UnlinkForgeAccount(ctx, withToken(connect.NewRequest(&jidokav1.UnlinkForgeAccountRequest{MemberId: member, Host: host}), f.token))
		if err != nil {
			return nil, err
		}
		return reply.Msg.Member, nil
	}
	accounts := func(member *jidokav1.Member) []string {
		var each []string
		for _, account := range member.GetAccounts() {
			each = append(each, account.Host+" "+account.AccountId+" "+account.Login)
		}
		return each
	}

	listed, err := team.ListMembers(ctx, withToken(connect.NewRequest(&jidokav1.ListMembersRequest{}), f.token))
	if err != nil || !slices.Equal(listed.Msg.LinkableHosts, []string{"forgejo.test"}) {
		t.Fatalf("linkable hosts = %v, %v", listed.Msg.GetLinkableHosts(), err)
	}
	if got := accounts(listed.Msg.Members[1]); !slices.Equal(got, []string{"github.com 2 dev"}) || listed.Msg.Members[1].GithubLogin != "dev" {
		t.Fatalf("dev's accounts = %q", got)
	}

	linked, err := link(dev.User.ID, "forgejo.test", " @ANA ")
	if err != nil || !slices.Equal(accounts(linked), []string{"github.com 2 dev", "forgejo.test " + ana + " ana"}) {
		t.Fatalf("linked = %q, %v", accounts(linked), err)
	}
	for name, test := range map[string]struct {
		member, host, login string
		code                connect.Code
	}{
		"GitHub, whose account comes from signing in": {dev.User.ID, "github.com", "dev", connect.CodeInvalidArgument},
		"a forge Jidoka does not know":                {dev.User.ID, "codeberg.org", "ana", connect.CodeInvalidArgument},
		"a login the forge does not have":             {dev.User.ID, "forgejo.test", "nobody", connect.CodeNotFound},
		"a member who is not there":                   {"usr_missing", "forgejo.test", "ana", connect.CodeNotFound},
		"an account another member has":               {boss.User.ID, "forgejo.test", "ana", connect.CodeAlreadyExists},
	} {
		if _, err := link(test.member, test.host, test.login); codeOf(err) != test.code {
			t.Errorf("linking %s: %v, want %s", name, err, test.code)
		}
	}
	forgejo.Fail("GET", "/users/", http.StatusBadGateway, "", 1)
	if _, err := link(boss.User.ID, "forgejo.test", "ana"); codeOf(err) != connect.CodeUnavailable {
		t.Errorf("linking while Forgejo fails: %v, want UNAVAILABLE", err)
	}

	unlinked, err := unlink(dev.User.ID, "forgejo.test")
	if err != nil || !slices.Equal(accounts(unlinked), []string{"github.com 2 dev"}) {
		t.Fatalf("unlinked = %q, %v", accounts(unlinked), err)
	}
	if _, err := unlink(dev.User.ID, "forgejo.test"); codeOf(err) != connect.CodeNotFound {
		t.Errorf("unlinking twice: %v, want NOT_FOUND", err)
	}
	if _, err := unlink(dev.User.ID, "github.com"); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unlinking GitHub: %v, want INVALID_ARGUMENT", err)
	}
	// An account on a forge since taken out of config.yaml can still go.
	if _, err := f.identity.LinkForgeAccount(ctx, dev.User.ID, identity.ForgeAccount{Host: "old.example", ID: "9", Login: "dev"}); err != nil {
		t.Fatal(err)
	}
	if unlinked, err := unlink(dev.User.ID, "old.example"); err != nil || len(unlinked.Accounts) != 1 {
		t.Errorf("unlinking an account on a forge no longer configured = %v, %v", unlinked, err)
	}
	for _, action := range []string{`"action":"member.account_linked"`, `"action":"member.account_unlinked"`, `"account_id":"` + ana + `"`} {
		if !strings.Contains(logs.String(), action) {
			t.Errorf("no %s in the audit log %s", action, logs.String())
		}
	}
}
