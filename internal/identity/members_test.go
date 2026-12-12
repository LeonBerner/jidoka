package identity

import (
	"errors"
	"testing"
)

// A member is found by the GitHub user ID they signed in with, and by the
// email GitHub verified when they last signed in. An address two members hold
// names neither.
func TestAMemberIsFoundByGitHubIDOrByAnEmailNoOneElseHolds(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	admin, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "101", Login: "octocat", PrimaryEmail: "Octo@Example.com", VerifiedEmails: []string{"octo@example.com"}}, "github-id:101", "")
	if err != nil {
		t.Fatal(err)
	}

	byID, err := store.UserByGitHubID(ctx, "101")
	if err != nil || byID.ID != admin.User.ID {
		t.Fatalf("UserByGitHubID(101) = %+v, %v, want %s", byID, err, admin.User.ID)
	}
	if _, err := store.UserByGitHubID(ctx, "102"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UserByGitHubID(102) = %v, want ErrNotFound", err)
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
	// signs in, while the first member has not signed in since.
	invite, _, err := store.CreateInvite(ctx, UserRoleViewer, GitHubAccount{ID: "202", Login: "hubot"}, "", admin.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "202", Login: "hubot", PrimaryEmail: "octo@example.com", VerifiedEmails: []string{"octo@example.com"}}, "", invite.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UserByEmail(ctx, "octo@example.com"); !errors.Is(err, ErrSeveralUsers) {
		t.Fatalf("UserByEmail of an address two members hold = %v, want ErrSeveralUsers", err)
	}

	// Once the first member signs in with their new address, the old one
	// names only the account that holds it now.
	if _, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "101", Login: "octocat", PrimaryEmail: "octo@new.example", VerifiedEmails: []string{"octo@new.example"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	if found, err := store.UserByEmail(ctx, "octo@example.com"); err != nil || found.GitHubID != "202" {
		t.Fatalf("UserByEmail(octo@example.com) = %+v, %v, want the member with GitHub ID 202", found, err)
	}
}
