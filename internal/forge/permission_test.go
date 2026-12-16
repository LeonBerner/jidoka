package forge

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// permissionForge gives one account's permission, which a test changes
// between questions, with an ETag unless noETag is set.
type permissionForge struct {
	may    Permission
	noETag bool
	err    error
	now    time.Time
	asked  []string
}

func (f *permissionForge) permissions(fresh time.Duration) *Permissions {
	return &Permissions{Ask: f.ask, Fresh: fresh, Now: func() time.Time { return f.now }}
}

func (f *permissionForge) ask(_ context.Context, _ RepoRef, account Account, etag string) (PermissionAnswer, error) {
	f.asked = append(f.asked, account.Login+" "+etag)
	if f.err != nil {
		return PermissionAnswer{}, f.err
	}
	if f.noETag {
		return PermissionAnswer{Permission: f.may, Login: "renamed"}, nil
	}
	if etag == string(f.may) {
		return PermissionAnswer{Unchanged: true}, nil
	}
	return PermissionAnswer{Permission: f.may, Login: "renamed", ETag: string(f.may)}, nil
}

func newPermissionForge() *permissionForge {
	return &permissionForge{may: PermissionWrite, now: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)}
}

var (
	permissionRepo = RepoRef{Host: GitHubHost, Owner: "owner", Name: "repo"}
	alice          = Account{ID: "1", Login: "alice"}
)

func wantPermission(t *testing.T, p *Permissions, account Account, want Permission) {
	t.Helper()
	if got, err := p.Of(t.Context(), permissionRepo, account); err != nil || got != want {
		t.Fatalf("permission of %+v = %q, %v; want %q", account, got, err, want)
	}
}

// The login the account has now goes with the ETag.
func TestAPermissionIsAskedForAgainOnlyOnceItIsNoLongerFresh(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	wantPermission(t, p, alice, PermissionWrite)
	f.now = f.now.Add(59 * time.Second)
	wantPermission(t, p, alice, PermissionWrite)
	f.now = f.now.Add(time.Second)
	wantPermission(t, p, alice, PermissionWrite)
	f.now, f.may = f.now.Add(time.Minute), PermissionRead
	wantPermission(t, p, alice, PermissionRead)
	if want := []string{"alice ", "renamed write", "renamed write"}; !slices.Equal(f.asked, want) {
		t.Fatalf("asked %q, want %q", f.asked, want)
	}
}

// An unchanged answer is still read again whole after five minutes.
func TestAnUnchangedPermissionIsReadAgainWhole(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	for range 6 {
		wantPermission(t, p, alice, PermissionWrite)
		f.now = f.now.Add(time.Minute)
	}
	if want := []string{"alice ", "renamed write", "renamed write", "renamed write", "renamed write", "alice "}; !slices.Equal(f.asked, want) {
		t.Fatalf("asked %q, want %q", f.asked, want)
	}
}

func TestNoPermissionStandsForSeconds(t *testing.T) {
	f := newPermissionForge()
	f.noETag, f.may = true, PermissionNone
	p := f.permissions(5 * time.Minute)
	wantPermission(t, p, alice, PermissionNone)
	f.now, f.may = f.now.Add(maxNoneAge), PermissionWrite
	wantPermission(t, p, alice, PermissionWrite)
}

// Once an answer is no longer fresh, a forge that fails leaves none, and the
// failure is not remembered.
func TestAFailingForgeGivesNoPermission(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	wantPermission(t, p, alice, PermissionWrite)
	f.now, f.err = f.now.Add(time.Minute), Classify(Transient, errors.New("bad gateway"))
	if got, err := p.Of(t.Context(), permissionRepo, alice); !IsTransient(err) || got != "" {
		t.Fatalf("permission while the forge fails = %q, %v; want none and the failure", got, err)
	}
	f.err = nil
	wantPermission(t, p, alice, PermissionWrite)
}

func TestAnAccountWithNoIDHasNoPermission(t *testing.T) {
	f := newPermissionForge()
	wantPermission(t, f.permissions(time.Minute), Account{Login: "alice"}, PermissionNone)
	if len(f.asked) != 0 {
		t.Fatalf("asked %q about an account with no ID", f.asked)
	}
}

func TestAPermissionJidokaDoesNotKnowIsAnError(t *testing.T) {
	f := newPermissionForge()
	f.may = "maintain"
	if got, err := f.permissions(time.Minute).Of(t.Context(), permissionRepo, alice); err == nil || got != "" {
		t.Fatalf("permission = %q, %v; want an error", got, err)
	}
}

// A slow answer never replaces one asked for after it.
func TestASlowAnswerDoesNotReplaceANewerOne(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	ask, slow := p.Ask, true
	p.Ask = func(ctx context.Context, repo RepoRef, account Account, etag string) (PermissionAnswer, error) {
		answer, err := ask(ctx, repo, account, etag)
		if slow {
			slow = false
			f.now, f.may = f.now.Add(time.Second), PermissionRead
			wantPermission(t, p, alice, PermissionRead)
		}
		return answer, err
	}
	wantPermission(t, p, alice, PermissionWrite)
	wantPermission(t, p, alice, PermissionRead)
}
