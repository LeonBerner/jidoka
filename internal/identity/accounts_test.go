package identity

import (
	"errors"
	"slices"
	"testing"
)

// signIn bootstraps boss as the first admin and brings dev in through an
// invite, as GitHub sign-in does.
func signIn(t *testing.T, store *Store) (boss, dev User) {
	t.Helper()
	ctx := t.Context()
	bootstrapped, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.CreateInvite(ctx, UserRoleMember, GitHubAccount{ID: "2", Login: "dev"}, "", bootstrapped.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	invited, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "dev"}, "github-id:1", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	return bootstrapped.User, invited.User
}

func accountsOfEveryone(t *testing.T, store *Store) map[string][]ForgeAccount {
	t.Helper()
	users, err := store.ListUsers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	accounts := map[string][]ForgeAccount{}
	for _, user := range users {
		accounts[user.ID] = user.Accounts
	}
	return accounts
}

// Signing in, whether as the first admin or through an invite, gives a person
// their github.com account by its ID. Signing in again keeps its login
// current, so a rename on GitHub shows and the old login finds no one.
func TestSignInKeepsEachPersonsGitHubAccount(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	boss, dev := signIn(t, store)
	if want := []ForgeAccount{{Host: GitHubHost, ID: "1", Login: "boss"}}; !slices.Equal(boss.Accounts, want) {
		t.Fatalf("the first admin's accounts = %+v, want %+v", boss.Accounts, want)
	}
	if want := []ForgeAccount{{Host: GitHubHost, ID: "2", Login: "dev"}}; !slices.Equal(dev.Accounts, want) {
		t.Fatalf("the invited member's accounts = %+v, want %+v", dev.Accounts, want)
	}
	if everyone := accountsOfEveryone(t, store); len(everyone) != 2 || everyone[dev.ID][0].Login != "dev" {
		t.Fatalf("ListUsers accounts = %+v", everyone)
	}

	renamed, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "dev-renamed"}, "", "")
	if err != nil || renamed.Outcome != "existing" || renamed.User.ID != dev.ID || renamed.User.GitHubLogin() != "dev-renamed" {
		t.Fatalf("signing in after a rename = %+v, %v", renamed, err)
	}
	if found, err := store.FindUserByIDOrLogin(ctx, "@Dev-Renamed"); err != nil || found.ID != dev.ID || found.GitHubLogin() != "dev-renamed" {
		t.Fatalf("FindUserByIDOrLogin(new login) = %+v, %v", found, err)
	}
	if _, err := store.FindUserByIDOrLogin(ctx, "dev"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindUserByIDOrLogin(old login) = %v, want ErrNotFound", err)
	}
	secret, _, err := store.CreateUserSession(ctx, dev.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if session, err := store.AuthenticateSession(ctx, secret); err != nil || session.GitHubLogin != "dev-renamed" || session.Name != "dev-renamed" {
		t.Fatalf("session = %+v, %v", session, err)
	}

	// An invite for an account someone already signs in with is refused.
	if _, _, err := store.CreateInvite(ctx, UserRoleViewer, GitHubAccount{ID: "2", Login: "dev-renamed"}, "", boss.ID); !errors.Is(err, ErrInviteConflict) {
		t.Fatalf("an invite for a member's account = %v, want ErrInviteConflict", err)
	}
}

// An admin links a person to one account on each other forge, by its ID. A
// new link on a forge replaces the old one, and the person's accounts list
// github.com first, then the others by host.
func TestAnAdminLinksAndUnlinksAForgeAccount(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	_, dev := signIn(t, store)

	if _, err := store.LinkForgeAccount(ctx, dev.ID, ForgeAccount{Host: "forgejo.test", ID: "77", Login: "dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkForgeAccount(ctx, dev.ID, ForgeAccount{Host: "codeberg.org", ID: "5", Login: "devo"}); err != nil {
		t.Fatal(err)
	}
	linked, err := store.LinkForgeAccount(ctx, dev.ID, ForgeAccount{Host: "forgejo.test", ID: "78", Login: "dev2"})
	want := []ForgeAccount{
		{Host: GitHubHost, ID: "2", Login: "dev"},
		{Host: "codeberg.org", ID: "5", Login: "devo"},
		{Host: "forgejo.test", ID: "78", Login: "dev2"},
	}
	if err != nil || !slices.Equal(linked.Accounts, want) {
		t.Fatalf("accounts = %+v, %v; want %+v", linked.Accounts, err, want)
	}
	if everyone := accountsOfEveryone(t, store); !slices.Equal(everyone[dev.ID], want) {
		t.Fatalf("ListUsers accounts = %+v, want %+v", everyone[dev.ID], want)
	}
	// Linking the same account again changes nothing.
	if again, err := store.LinkForgeAccount(ctx, dev.ID, ForgeAccount{Host: "forgejo.test", ID: "78", Login: "dev2"}); err != nil || !slices.Equal(again.Accounts, want) {
		t.Fatalf("linking again = %+v, %v", again.Accounts, err)
	}

	unlinked, err := store.UnlinkForgeAccount(ctx, dev.ID, "forgejo.test")
	if err != nil || !slices.Equal(unlinked.Accounts, want[:2]) {
		t.Fatalf("after unlinking = %+v, %v; want %+v", unlinked.Accounts, err, want[:2])
	}
	if _, err := store.UnlinkForgeAccount(ctx, dev.ID, "forgejo.test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlinking twice = %v, want ErrNotFound", err)
	}
	if _, err := store.LinkForgeAccount(ctx, "usr_missing", ForgeAccount{Host: "forgejo.test", ID: "9", Login: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("linking no one = %v, want ErrNotFound", err)
	}
	if _, err := store.UnlinkForgeAccount(ctx, "usr_missing", "codeberg.org"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlinking no one = %v, want ErrNotFound", err)
	}
}

// One forge account belongs to one person, so nobody can act as another
// person's account.
func TestAForgeAccountBelongsToOnePerson(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	boss, dev := signIn(t, store)
	if _, err := store.LinkForgeAccount(ctx, dev.ID, ForgeAccount{Host: "forgejo.test", ID: "77", Login: "dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkForgeAccount(ctx, boss.ID, ForgeAccount{Host: "forgejo.test", ID: "77", Login: "dev"}); !errors.Is(err, ErrAccountTaken) {
		t.Fatalf("linking another person's account = %v, want ErrAccountTaken", err)
	}
	if everyone := accountsOfEveryone(t, store); len(everyone[boss.ID]) != 1 || len(everyone[dev.ID]) != 2 {
		t.Fatalf("accounts = %+v", everyone)
	}
}

// Only signing in sets a person's github.com account, so an admin can neither
// link nor unlink it.
func TestTheGitHubAccountComesOnlyFromSigningIn(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	_, dev := signIn(t, store)
	if _, err := store.LinkForgeAccount(ctx, dev.ID, ForgeAccount{Host: GitHubHost, ID: "3", Login: "someone"}); !errors.Is(err, ErrSignInAccount) {
		t.Fatalf("linking a github.com account = %v, want ErrSignInAccount", err)
	}
	if _, err := store.UnlinkForgeAccount(ctx, dev.ID, GitHubHost); !errors.Is(err, ErrSignInAccount) {
		t.Fatalf("unlinking the github.com account = %v, want ErrSignInAccount", err)
	}
	if signedIn, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "dev"}, "", ""); err != nil || signedIn.User.ID != dev.ID {
		t.Fatalf("signing in = %+v, %v", signedIn, err)
	}
}
