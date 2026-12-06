package identity

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConcurrentConsumeOAuthTransactionSingleUse(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	secret, err := store.CreateOAuthTransaction(ctx, "github", "state-1", "verifier-1", "/settings", "")
	if err != nil {
		t.Fatalf("CreateOAuthTransaction: %v", err)
	}
	var succeeded atomic.Int32
	var notFound atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.ConsumeOAuthTransaction(ctx, secret)
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ErrNotFound):
				notFound.Add(1)
			default:
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("ConsumeOAuthTransaction error: %v", err)
	}
	if succeeded.Load() != 1 || notFound.Load() != 7 {
		t.Fatalf("succeeded=%d notFound=%d, want 1 and 7", succeeded.Load(), notFound.Load())
	}
}

func TestConcurrentUpdateUserLastAdminPreserved(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	r1, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "1", Login: "admin1"}, "github:admin1", "")
	if err != nil {
		t.Fatalf("bootstrap admin1: %v", err)
	}
	if _, _, err := store.CreateInvite(ctx, UserRoleAdmin, "admin2", "", r1.User.ID); err != nil {
		t.Fatalf("invite admin2: %v", err)
	}
	r2, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "admin2"}, "github:admin1", "")
	if err != nil {
		t.Fatalf("accept admin2: %v", err)
	}

	memberRole := UserRoleMember
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = store.UpdateUser(ctx, r1.User.ID, &memberRole, nil)
	}()
	go func() {
		defer wg.Done()
		_, errs[1] = store.UpdateUser(ctx, r2.User.ID, &memberRole, nil)
	}()
	wg.Wait()

	// Exactly one demotion should succeed and the other must fail with ErrLastAdmin.
	successes := 0
	lastAdminErrs := 0
	for _, e := range errs {
		switch {
		case e == nil:
			successes++
		case errors.Is(e, ErrLastAdmin):
			lastAdminErrs++
		default:
			t.Fatalf("unexpected UpdateUser error: %v", e)
		}
	}
	if successes != 1 || lastAdminErrs != 1 {
		t.Fatalf("successes=%d lastAdminErrs=%d, want 1 and 1", successes, lastAdminErrs)
	}
	users, err := store.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	activeAdmins := 0
	for _, u := range users {
		if u.Role == UserRoleAdmin && u.DisabledAt == nil {
			activeAdmins++
		}
	}
	if activeAdmins != 1 {
		t.Fatalf("activeAdmins = %d, want 1", activeAdmins)
	}
}
