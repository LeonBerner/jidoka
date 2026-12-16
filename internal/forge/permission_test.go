package forge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// permissionForge is a forge with one repository, whose accounts and answers
// a test changes between questions. It gives each answer an ETag unless
// noETag is set.
type permissionForge struct {
	logins map[string]string // by ID
	may    map[string]Permission
	noETag bool
	err    error
	now    time.Time
	asked  []string
}

func (f *permissionForge) permissions(fresh time.Duration) *Permissions {
	return &Permissions{Ask: f.ask, AccountByID: f.accountByID, Fresh: fresh, Now: func() time.Time { return f.now }}
}

func (f *permissionForge) ask(_ context.Context, _ RepoRef, login, etag string) (PermissionAnswer, error) {
	f.asked = append(f.asked, login+" "+etag)
	if f.err != nil {
		return PermissionAnswer{}, f.err
	}
	for id, has := range f.logins {
		if has != login {
			continue
		}
		answer := PermissionAnswer{Permission: f.may[id], AccountID: id, ETag: fmt.Sprintf("%s-%s", id, f.may[id])}
		if f.noETag {
			answer.ETag = ""
		} else if answer.ETag == etag {
			return PermissionAnswer{Unchanged: true}, nil
		}
		return answer, nil
	}
	return PermissionAnswer{}, Classify(NotFound, errors.New("not a user"))
}

func (f *permissionForge) accountByID(_ context.Context, _ RepoRef, id string) (Account, error) {
	f.asked = append(f.asked, "ID "+id)
	if login, ok := f.logins[id]; ok {
		return Account{ID: id, Login: login}, nil
	}
	return Account{}, ErrNoAccount
}

var (
	permissionRepo = RepoRef{Host: GitHubHost, Owner: "owner", Name: "repo"}
	alice          = Account{ID: "1", Login: "alice"}
)

func newPermissionForge() *permissionForge {
	return &permissionForge{logins: map[string]string{"1": "alice"}, may: map[string]Permission{"1": PermissionWrite}, now: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)}
}

func wantPermission(t *testing.T, p *Permissions, account Account, want Permission) {
	t.Helper()
	if got, err := p.Of(t.Context(), permissionRepo, account); err != nil || got != want {
		t.Fatalf("permission of %+v = %q, %v; want %q", account, got, err, want)
	}
}

func TestAPermissionIsAskedForAgainOnlyOnceItIsNoLongerFresh(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	wantPermission(t, p, alice, PermissionWrite)
	f.now = f.now.Add(59 * time.Second)
	wantPermission(t, p, alice, PermissionWrite)
	f.now = f.now.Add(time.Second)
	wantPermission(t, p, alice, PermissionWrite)
	f.now, f.may["1"] = f.now.Add(time.Minute), PermissionRead
	wantPermission(t, p, alice, PermissionRead)
	if want := []string{"alice ", "alice 1-write", "alice 1-write"}; !slices.Equal(f.asked, want) {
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
	if want := []string{"alice ", "alice 1-write", "alice 1-write", "alice 1-write", "alice 1-write", "alice "}; !slices.Equal(f.asked, want) {
		t.Fatalf("asked %q, want %q", f.asked, want)
	}
}

func TestNoPermissionStandsForSeconds(t *testing.T) {
	f := newPermissionForge()
	f.noETag, f.may["1"] = true, PermissionNone
	p := f.permissions(5 * time.Minute)
	wantPermission(t, p, alice, PermissionNone)
	f.now, f.may["1"] = f.now.Add(maxNoneAge), PermissionWrite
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

// The account with the ID is the one asked about, whoever has its old login.
func TestAPermissionFollowsTheAccountNotTheLogin(t *testing.T) {
	f := newPermissionForge()
	f.logins = map[string]string{"1": "alice-renamed", "2": "alice"}
	f.may = map[string]Permission{"1": PermissionRead, "2": PermissionAdmin}
	p := f.permissions(time.Minute)
	wantPermission(t, p, alice, PermissionRead)
	// The login it has now is asked about next.
	f.now, f.asked = f.now.Add(time.Minute), nil
	wantPermission(t, p, alice, PermissionRead)
	if want := []string{"alice-renamed 1-read"}; !slices.Equal(f.asked, want) {
		t.Fatalf("asked %q, want %q", f.asked, want)
	}
	// A deleted account has none, though someone has its login.
	delete(f.logins, "1")
	f.now = f.now.Add(time.Minute)
	wantPermission(t, p, alice, PermissionNone)
}

func TestAnAccountTheForgeCannotNameHasNoPermission(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	wantPermission(t, p, Account{Login: "alice"}, PermissionNone)
	if len(f.asked) != 0 {
		t.Fatalf("asked %q about an account with no ID", f.asked)
	}
	// A login that would change the path asked for is never asked about.
	wantPermission(t, p, Account{ID: "1", Login: "../x"}, PermissionWrite)
	if want := []string{"ID 1", "alice "}; !slices.Equal(f.asked, want) {
		t.Fatalf("asked %q, want %q", f.asked, want)
	}
}

func TestAPermissionJidokaDoesNotKnowIsAnError(t *testing.T) {
	f := newPermissionForge()
	f.may["1"] = "maintain"
	if got, err := f.permissions(time.Minute).Of(t.Context(), permissionRepo, alice); err == nil || got != "" {
		t.Fatalf("permission = %q, %v; want an error", got, err)
	}
}

// A slow answer never replaces one asked for after it.
func TestASlowAnswerDoesNotReplaceANewerOne(t *testing.T) {
	f := newPermissionForge()
	p := f.permissions(time.Minute)
	ask, slow := p.Ask, true
	p.Ask = func(ctx context.Context, repo RepoRef, login, etag string) (PermissionAnswer, error) {
		answer, err := ask(ctx, repo, login, etag)
		if slow {
			slow = false
			f.now, f.may["1"] = f.now.Add(time.Second), PermissionRead
			wantPermission(t, p, alice, PermissionRead)
		}
		return answer, err
	}
	wantPermission(t, p, alice, PermissionWrite)
	wantPermission(t, p, alice, PermissionRead)
}
