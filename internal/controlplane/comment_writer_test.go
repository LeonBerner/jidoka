package controlplane

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestWhoseCommentsCount(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	member := func(id, login, role string) {
		t.Helper()
		invite := ""
		if id != "1" {
			made, _, err := f.identity.CreateInvite(ctx, role, identity.GitHubAccount{ID: id, Login: login}, "", "boss")
			if err != nil {
				t.Fatal(err)
			}
			invite = made.ID
		}
		if _, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: id, Login: login}, "github-id:1", invite); err != nil {
			t.Fatal(err)
		}
	}
	member("1", "boss", "admin")
	member("2", "ana", "member")
	member("3", "vic", "viewer")
	member("4", "reader", "member")

	userID := func(accountID string) string {
		t.Helper()
		user, err := f.identity.UserByAccount(ctx, forge.GitHubHost, accountID)
		if err != nil {
			t.Fatal(err)
		}
		return user.ID
	}
	var refused []string
	f.server.access.Refused = func(_ context.Context, refusal *access.Refusal) {
		refused = append(refused, refusal.Who+" "+refusal.Target)
	}

	fake := forgetest.New()
	repo := forge.RepoRef{Host: forge.GitHubHost, Owner: "owner", Name: "repo"}
	asked := 0
	var down error
	fake.PermissionFunc = func(_ context.Context, _ forge.RepoRef, account forge.Account) (forge.Permission, error) {
		asked++
		if account.ID == "4" {
			return forge.PermissionRead, down
		}
		return forge.PermissionWrite, down
	}
	fake.IdentityFunc = func(context.Context) (forge.Identity, error) { return forge.Identity{Name: "jidoka-app[bot]"}, nil }
	f.server.mu.Lock()
	f.server.forges = fake.Forges()
	f.server.config.GitHub.ReviewBots = []string{"Lint[bot]", "jidoka-app[bot]"}
	handle := f.server.config.GitHub.Handle
	f.server.mu.Unlock()

	for _, test := range []struct {
		name    string
		account forge.Account
		want    ship.Writer
		asks    int
	}{
		{"a member who may write", forge.Account{ID: "2", Login: "ana"}, ship.Writer{By: "ana", User: userID("2")}, 1},
		{"a member under a new login", forge.Account{ID: "2", Login: "ana-new"}, ship.Writer{By: "ana", User: userID("2")}, 1},
		{"someone else under a member's login", forge.Account{ID: "99", Login: "ana"}, ship.Writer{}, 0},
		{"an admin, whom no forge is asked about", forge.Account{ID: "1", Login: "boss"}, ship.Writer{By: "boss", User: userID("1")}, 0},
		{"a viewer", forge.Account{ID: "3", Login: "vic"}, ship.Writer{}, 0},
		{"a member who may only read the repository", forge.Account{ID: "4", Login: "reader"}, ship.Writer{}, 1},
		{"an account that is gone", forge.Account{}, ship.Writer{}, 0},
		{"an allowed bot", forge.Account{ID: "7", Login: "lint[bot]", Bot: true}, ship.Writer{By: "lint[bot]", Bot: true}, 0},
		{"any other bot", forge.Account{ID: "2", Login: "other[bot]", Bot: true}, ship.Writer{}, 0},
		{"Jidoka's own handle", forge.Account{ID: "2", Login: handle}, ship.Writer{}, 0},
		{"Jidoka's own app, though listed", forge.Account{ID: "8", Login: "jidoka-app[bot]", Bot: true}, ship.Writer{}, 0},
	} {
		asked = 0
		got, err := f.server.commentWriter(ctx, repo, test.account, "job_1", false)
		if err != nil || got != test.want || asked != test.asks {
			t.Errorf("%s: %+v, %v after asking the forge %d times; want %+v after %d", test.name, got, err, asked, test.want, test.asks)
		}
	}
	if len(refused) != 0 {
		t.Errorf("the audit log has %q for comments that asked for nothing", refused)
	}
	for _, account := range []forge.Account{{ID: "4", Login: "reader"}, {ID: "99", Login: "ana"}, {ID: "2", Login: "ana"}} {
		if _, err := f.server.commentWriter(ctx, repo, account, "job_1", true); err != nil {
			t.Error(err)
		}
	}
	if want := []string{"reader job_1", "account 99 on github.com job_1"}; !slices.Equal(refused, want) {
		t.Errorf("the audit log has %q for refused commands, want %q", refused, want)
	}
	down = errors.New("bad gateway")
	if got, err := f.server.commentWriter(ctx, repo, forge.Account{ID: "2", Login: "ana"}, "job_1", false); err == nil || got != (ship.Writer{}) {
		t.Errorf("while the forge is down: %+v, %v; want the failure", got, err)
	}
}
