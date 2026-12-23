package controlplane_test

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const forgejoHost = "forgejo.test"

func newForgejo(t *testing.T) *fakeforgejo.Server {
	t.Helper()
	forgejo := fakeforgejo.New(t, "forgejo-token", fakeforgejo.User{Login: "jidoka", Email: "jidoka@forgejo.test"})
	forgejo.AddRepo("owner", "app").Admin = true
	forgejo.AddRepo("owner", "other")
	return forgejo
}

func onForgejo(forgejo *fakeforgejo.Server) func(*config.Config) {
	return func(settings *config.Config) {
		settings.GitHub.Repositories, settings.Projects = nil, nil
		settings.Forges = []config.Forge{{Host: forgejoHost, Kind: config.ForgeKindForgejo, Handle: "jidoka", Repositories: []string{"forgejo.test/owner/app"}, APIURL: forgejo.APIURL(), Token: "forgejo-token"}}
	}
}

func TestTeamServiceManagesInvitesForAnAdminToken(t *testing.T) {
	github := planetest.NewGitHubAPI(t)
	github.AddAccount(7, "dev")
	p := planetest.Start(t, planetest.Options{GitHubAPI: github})
	team := p.Operator.Team

	created, err := team.CreateInvite(t.Context(), connect.NewRequest(&jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, GithubLogin: "dev"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planetest.Call(t, team.CreateInvite, &jidokav1.CreateInviteRequest{Role: jidokav1.UserRole_USER_ROLE_MEMBER, GithubLogin: "nobody"}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("an invite for a login GitHub does not know: %v", err)
	}
	if created.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(created.Msg.InviteUrl, "/#/invite#"+identity.InvitePrefix) {
		t.Fatalf("invite = %v, Cache-Control = %q", created.Msg, created.Header().Get("Cache-Control"))
	}
	invite := created.Msg.Invite
	if invite.Role != jidokav1.UserRole_USER_ROLE_MEMBER || invite.GithubLogin != "dev" || invite.CreatedBy == "" || invite.ExpiresAt == nil || invite.CreatedAt == nil {
		t.Fatalf("invite = %v", invite)
	}

	listed := planetest.Must(t, team.ListInvites, &jidokav1.ListInvitesRequest{})
	if len(listed.Invites) != 1 || listed.Invites[0].Id != invite.Id {
		t.Fatalf("invites = %v", listed)
	}
	if strings.Contains(listed.String(), created.Msg.InviteUrl) {
		t.Fatal("the list of invites leaked a link")
	}

	if regenerated := planetest.Must(t, team.RegenerateInvite, &jidokav1.RegenerateInviteRequest{Id: invite.Id}); regenerated.InviteUrl == created.Msg.InviteUrl {
		t.Fatalf("regenerated = %v", regenerated)
	}
	if _, err := planetest.Call(t, team.RegenerateInvite, &jidokav1.RegenerateInviteRequest{Id: "inv_missing"}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("regenerate a missing invite: %v", err)
	}
	planetest.Must(t, team.RevokeInvite, &jidokav1.RevokeInviteRequest{Id: invite.Id})
	if _, err := planetest.Call(t, team.RevokeInvite, &jidokav1.RevokeInviteRequest{Id: invite.Id}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("revoking twice: %v", err)
	}
	if after := planetest.Must(t, team.ListInvites, &jidokav1.ListInvitesRequest{}); len(after.Invites) != 0 {
		t.Fatalf("invites after revoking = %v", after)
	}

	for _, action := range []string{"invite.created", "invite.regenerated", "invite.revoked"} {
		if records := p.Log.Audit(action); len(records) == 0 || records[0].ActorName != planetest.OperatorName {
			t.Errorf("%s in the audit log = %v, want one that names the token", action, records)
		}
	}
}

func TestTeamServiceRefusesWhatItCannotDo(t *testing.T) {
	team := planetest.Start(t, planetest.Options{}).Operator.Team
	for name, request := range map[string]*jidokav1.CreateInviteRequest{
		"an invite with no role": {GithubLogin: "dev"},
		"an invite for nobody":   {Role: jidokav1.UserRole_USER_ROLE_MEMBER},
	} {
		if _, err := planetest.Call(t, team.CreateInvite, request); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, test := range map[string]struct {
		request *jidokav1.UpdateMemberRequest
		code    connect.Code
	}{
		"an update that changes nothing":         {&jidokav1.UpdateMemberRequest{Id: "usr_missing"}, connect.CodeInvalidArgument},
		"an update of a member who is not there": {withRole("usr_missing", jidokav1.UserRole_USER_ROLE_VIEWER), connect.CodeNotFound},
		"an update to no role":                   {withRole("usr_missing", jidokav1.UserRole_USER_ROLE_UNSPECIFIED), connect.CodeInvalidArgument},
	} {
		if _, err := planetest.Call(t, team.UpdateMember, test.request); planetest.CodeOf(err) != test.code {
			t.Errorf("%s: %v, want %s", name, err, test.code)
		}
	}
	members, err := team.ListMembers(t.Context(), connect.NewRequest(&jidokav1.ListMembersRequest{}))
	if err != nil || len(members.Msg.Members) != 0 || members.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("members = %v, err = %v", members, err)
	}
}

func TestAnAdminLinksAndUnlinksAMembersForgejoAccount(t *testing.T) {
	forgejo := newForgejo(t)
	p := planetest.Start(t, planetest.Options{Config: onForgejo(forgejo)})
	people := p.NewTeam(t)
	boss, dev := people.Admin.User.ID, people.Member.User.ID
	ana := strconv.FormatInt(forgejo.AddAccount("ana"), 10)
	team := p.Operator.Team
	link := func(member, host, login string) (*jidokav1.Member, error) {
		t.Helper()
		reply, err := planetest.Call(t, team.LinkForgeAccount, &jidokav1.LinkForgeAccountRequest{MemberId: member, Host: host, Login: login})
		return reply.GetMember(), err
	}
	unlink := func(member, host string) (*jidokav1.Member, error) {
		t.Helper()
		reply, err := planetest.Call(t, team.UnlinkForgeAccount, &jidokav1.UnlinkForgeAccountRequest{MemberId: member, Host: host})
		return reply.GetMember(), err
	}
	accounts := func(member *jidokav1.Member) []string {
		var each []string
		for _, account := range member.GetAccounts() {
			each = append(each, account.Host+" "+account.AccountId+" "+account.Login)
		}
		return each
	}

	listed := planetest.Must(t, team.ListMembers, &jidokav1.ListMembersRequest{})
	if !slices.Equal(listed.LinkableHosts, []string{forgejoHost}) {
		t.Fatalf("linkable hosts = %v", listed.LinkableHosts)
	}
	index := slices.IndexFunc(listed.Members, func(member *jidokav1.Member) bool { return member.Id == dev })
	if index < 0 || !slices.Equal(accounts(listed.Members[index]), []string{"github.com 2 dev"}) || listed.Members[index].GithubLogin != "dev" {
		t.Fatalf("members = %v", listed.Members)
	}

	linked, err := link(dev, forgejoHost, " @ANA ")
	if err != nil || !slices.Equal(accounts(linked), []string{"github.com 2 dev", "forgejo.test " + ana + " ana"}) {
		t.Fatalf("linked = %q, %v", accounts(linked), err)
	}
	for name, test := range map[string]struct {
		member, host, login string
		code                connect.Code
	}{
		"GitHub, whose account comes from signing in": {dev, "github.com", "dev", connect.CodeInvalidArgument},
		"a forge Jidoka does not know":                {dev, "codeberg.org", "ana", connect.CodeInvalidArgument},
		"a login the forge does not have":             {dev, forgejoHost, "nobody", connect.CodeNotFound},
		"a member who is not there":                   {"usr_missing", forgejoHost, "ana", connect.CodeNotFound},
		"an account another member has":               {boss, forgejoHost, "ana", connect.CodeAlreadyExists},
	} {
		if _, err := link(test.member, test.host, test.login); planetest.CodeOf(err) != test.code {
			t.Errorf("linking %s: %v, want %s", name, err, test.code)
		}
	}
	forgejo.Fail("GET", "/users/", http.StatusBadGateway, "", 1)
	if _, err := link(boss, forgejoHost, "ana"); planetest.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("linking while Forgejo fails: %v, want UNAVAILABLE", err)
	}

	unlinked, err := unlink(dev, forgejoHost)
	if err != nil || !slices.Equal(accounts(unlinked), []string{"github.com 2 dev"}) {
		t.Fatalf("unlinked = %q, %v", accounts(unlinked), err)
	}
	if _, err := unlink(dev, forgejoHost); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unlinking twice: %v, want NOT_FOUND", err)
	}
	if _, err := unlink(dev, "github.com"); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unlinking GitHub: %v, want INVALID_ARGUMENT", err)
	}
	if _, err := p.Stores.Identity.LinkForgeAccount(t.Context(), dev, identity.ForgeAccount{Host: "old.example", ID: "9", Login: "dev"}); err != nil {
		t.Fatal(err)
	}
	if unlinked, err := unlink(dev, "old.example"); err != nil || len(unlinked.Accounts) != 1 {
		t.Errorf("unlinking an account on a forge no longer configured = %v, %v", unlinked, err)
	}
	if len(p.Log.Audit("member.account_linked")) == 0 || len(p.Log.Audit("member.account_unlinked")) == 0 || !strings.Contains(p.Log.String(), `"account_id":"`+ana+`"`) {
		t.Errorf("the audit log misses a link, an unlink or the account: %s", p.Log)
	}
}
