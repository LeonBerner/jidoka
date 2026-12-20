package identity

import (
	"errors"
	"testing"
)

// A member is found by the GitHub user ID they signed in with, and by the
// email GitHub verified when they last signed in. An address two active
// members hold names neither, and a member turned off holds none.
func TestAMemberIsFoundByGitHubIDOrByAnEmailNoOneElseHolds(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	admin, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "101", Login: "octocat", PrimaryEmail: "Octo@Example.com", VerifiedEmails: []string{"octo@example.com"}}, "github-id:101", "")
	if err != nil {
		t.Fatal(err)
	}

	byID, err := store.UserByAccount(ctx, GitHubHost, "101")
	if err != nil || byID.ID != admin.User.ID {
		t.Fatalf("UserByAccount(101) = %+v, %v, want %s", byID, err, admin.User.ID)
	}
	if _, err := store.UserByAccount(ctx, GitHubHost, "102"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UserByAccount(102) = %v, want ErrNotFound", err)
	}
	byEmail, err := store.UserByEmail(ctx, "OCTO@example.com")
	if err != nil || byEmail.ID != admin.User.ID {
		t.Fatalf("UserByEmail(OCTO@example.com) = %+v, %v, want %s", byEmail, err, admin.User.ID)
	}
	for _, address := range []string{"", "other@example.com"} {
		if _, err := store.UserByEmail(ctx, address); !errors.Is(err, ErrNotFound) {
			t.Fatalf("UserByEmail(%q) = %v, want ErrNotFound", address, err)
		}
	}

	// The address moves on GitHub to another account, which is invited and
	// signs in. The first member does not sign in again in that time.
	invite, _, err := store.CreateInvite(ctx, UserRoleViewer, GitHubAccount{ID: "202", Login: "hubot"}, "", admin.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	hubot, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "202", Login: "hubot", PrimaryEmail: "octo@example.com", VerifiedEmails: []string{"octo@example.com"}}, "", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UserByEmail(ctx, "octo@example.com"); !errors.Is(err, ErrSeveralUsers) {
		t.Fatalf("UserByEmail of an address two members hold = %v, want ErrSeveralUsers", err)
	}

	// Turning one of them off leaves the address to the other. Once no
	// member who holds it is active, it names one turned off, so the caller
	// can say so.
	off, on := true, false
	if _, err := store.UpdateUser(ctx, hubot.User.ID, nil, &off); err != nil {
		t.Fatal(err)
	}
	if found, err := store.UserByEmail(ctx, "octo@example.com"); err != nil || found.ID != admin.User.ID {
		t.Fatalf("UserByEmail with the other holder turned off = %+v, %v, want %s", found, err, admin.User.ID)
	}
	if _, err := store.UpdateUser(ctx, hubot.User.ID, nil, &on); err != nil {
		t.Fatal(err)
	}

	// Once the first member signs in with their new address, the old one
	// names only the account that holds it now.
	if _, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "101", Login: "octocat", PrimaryEmail: "octo@new.example", VerifiedEmails: []string{"octo@new.example"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	if found, err := store.UserByEmail(ctx, "octo@example.com"); err != nil || found.Accounts[0].ID != "202" {
		t.Fatalf("UserByEmail(octo@example.com) = %+v, %v, want the member with GitHub ID 202", found, err)
	}
	if _, err := store.UpdateUser(ctx, hubot.User.ID, nil, &off); err != nil {
		t.Fatal(err)
	}
	if found, err := store.UserByEmail(ctx, "octo@example.com"); err != nil || found.ID != hubot.User.ID || found.DisabledAt == nil {
		t.Fatalf("UserByEmail of an address only a member turned off holds = %+v, %v, want that member", found, err)
	}
}

// An email is the same address only with the same letters, whatever their
// case. A letter outside ASCII never stands for an ASCII one. If Unicode case
// rules folded them, İ (U+0130) would stand for i and the Kelvin sign (U+212A)
// for k. So kate@ is not \u212Aate@, on GitHub or at the proxy in front.
func TestAnEmailNamesOnlyTheAddressWithItsLetters(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	kate, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "101", Login: "kate", PrimaryEmail: "Kate@Example.com", VerifiedEmails: []string{"Kate@Example.com"}}, "github-id:101", "")
	if err != nil {
		t.Fatal(err)
	}
	kelvin := "\u212Aate@example.com"
	for _, address := range []string{kelvin, "\u212AATE@EXAMPLE.COM"} {
		if found, err := store.UserByEmail(ctx, address); !errors.Is(err, ErrNotFound) {
			t.Errorf("UserByEmail(%q) = %+v, %v, want ErrNotFound", address, found, err)
		}
	}

	// An invite to kim@example.com is not for an account whose address is
	// \u212Aim@example.com. A member who signs in with \u212Aate@example.com
	// keeps that address as it is.
	invite, _, err := store.CreateInvite(ctx, UserRoleViewer, GitHubAccount{}, "kim@example.com", kate.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	impostor := GitHubProfile{ID: "202", Login: "kelvin", PrimaryEmail: kelvin, VerifiedEmails: []string{kelvin, "\u212Aim@example.com"}}
	if _, err := store.ResolveGitHubLogin(ctx, impostor, "", invite.ID); !errors.Is(err, ErrNotInvited) {
		t.Fatalf("an invite to kim@example.com taken by \u212Aim@example.com = %v, want ErrNotInvited", err)
	}
	other, _, err := store.CreateInvite(ctx, UserRoleViewer, GitHubAccount{ID: "202", Login: "kelvin"}, "", kate.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	signedIn, err := store.ResolveGitHubLogin(ctx, impostor, "", other.ID)
	if err != nil || signedIn.User.Email != kelvin {
		t.Fatalf("a sign-in with %s = %+v, %v, want the address kept", kelvin, signedIn.User, err)
	}
	if found, err := store.UserByEmail(ctx, "KATE@example.com"); err != nil || found.ID != kate.User.ID {
		t.Fatalf("UserByEmail(KATE@example.com) = %+v, %v, want kate alone", found, err)
	}
}
