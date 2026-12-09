package identity

import (
	"errors"
	"testing"
)

// bootstrap_admin names the first admin's GitHub account by its ID, so the
// account that holds that ID becomes admin, whatever its login.
func TestTheBootstrapAdminIsTheAccountWithItsID(t *testing.T) {
	store := openStore(t)
	if _, err := store.ResolveGitHubLogin(t.Context(), GitHubProfile{ID: "999", Login: "octocat"}, "github-id:101", ""); !errors.Is(err, ErrNotInvited) {
		t.Fatalf("another account was let in: %v", err)
	}
	result, err := store.ResolveGitHubLogin(t.Context(), GitHubProfile{ID: "101", Login: "octo-renamed"}, "github-id:101", "")
	if err != nil || result.Outcome != "bootstrapped" || result.User.Role != UserRoleAdmin {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
