package forge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// readForge is a permissionForge with a repository that may be public and an
// account that may be gone.
type readForge struct {
	*permissionForge
	public, gone    bool
	publics, exists int
}

func newReadForge() (*readForge, *Permissions) {
	f := &readForge{permissionForge: newPermissionForge()}
	p := f.permissions(time.Minute)
	p.Public = func(context.Context, RepoRef) (bool, error) {
		f.publics++
		return f.public, f.err
	}
	p.Exists = func(context.Context, RepoRef, string) (bool, error) {
		f.exists++
		return !f.gone, f.err
	}
	return f, p
}

func wantReads(t *testing.T, p *Permissions, want bool) {
	t.Helper()
	if got, err := p.Reads(t.Context(), permissionRepo, alice); err != nil || got != want {
		t.Fatalf("Reads = %v, %v; want %v", got, err, want)
	}
}

func TestReadsAsksOnceAnHourAndThenWhetherTheAnswerChanged(t *testing.T) {
	for _, may := range []Permission{PermissionNone, PermissionRead, PermissionWrite} {
		f, p := newReadForge()
		f.may = may
		// At 0, 25, 50 and 75 minutes.
		for range 4 {
			wantReads(t, p, may != PermissionNone)
			f.now = f.now.Add(25 * time.Minute)
		}
		if len(f.asked) != 2 || f.asked[0] != "alice " || f.asked[1] != "renamed "+string(may) || f.publics != 2 {
			t.Fatalf("%s: asked %q and %d times whether it is public, want twice each, the second with the ETag", may, f.asked, f.publics)
		}
	}
}

// Everyone may read a public repository, but for an account that is gone.
func TestReadsAsksNothingAboutAnAccountOnAPublicRepository(t *testing.T) {
	f, p := newReadForge()
	f.public, f.may = true, PermissionNone
	wantReads(t, p, true)
	other := permissionRepo
	other.Name = "other"
	if may, err := p.Reads(t.Context(), other, alice); err != nil || !may {
		t.Fatalf("Reads of another = %v, %v", may, err)
	}
	if len(f.asked) != 0 || f.exists != 1 {
		t.Fatalf("asked %q, and %d times for the account, want one question for it", f.asked, f.exists)
	}
	f.gone, f.now = true, f.now.Add(time.Hour)
	wantReads(t, p, false)
}

// The last answer stands for an hour more, and the failing forge is asked once a
// minute.
func TestReadsKeepsItsAnswerThroughAShortOutage(t *testing.T) {
	f, p := newReadForge()
	wantReads(t, p, true)
	f.err, f.now = Classify(Transient, errors.New("bad gateway")), f.now.Add(time.Hour)
	for range 3 {
		wantReads(t, p, true)
	}
	if f.publics != 2 {
		t.Fatalf("asked %d times, want one question a minute while the forge fails", f.publics)
	}
	f.now = f.now.Add(time.Hour)
	if may, err := p.Reads(t.Context(), permissionRepo, alice); may || !IsTransient(err) {
		t.Fatalf("Reads after two hours = %v, %v; want the failure", may, err)
	}
	f.err, f.now = nil, f.now.Add(time.Minute)
	wantReads(t, p, true)
}

func TestReadsForgetsItsAnswerWhenTheForgeRefusesForGood(t *testing.T) {
	f, p := newReadForge()
	wantReads(t, p, true)
	for _, kind := range []ErrorKind{NotFound, Transient} {
		f.now, f.err = f.now.Add(time.Hour), Classify(kind, errors.New("no answer"))
		if may, err := p.Reads(t.Context(), permissionRepo, alice); may || KindOf(err) != kind {
			t.Fatalf("Reads = %v, %v; want the %s failure and no older answer", may, err, kind)
		}
	}
}

// A write asks anew within seconds of a no, and what it finds counts for reading
// too, or someone could start a job they then cannot see.
func TestReadsGoesByWhatAWriteJustFound(t *testing.T) {
	f, p := newReadForge()
	f.may = PermissionNone
	wantReads(t, p, false)
	f.may, f.now = PermissionWrite, f.now.Add(time.Minute)
	wantReads(t, p, false)
	wantPermission(t, p, alice, PermissionWrite)
	wantReads(t, p, true)
	f.may, f.now = PermissionNone, f.now.Add(time.Minute)
	wantPermission(t, p, alice, PermissionNone)
	wantReads(t, p, false)
}

// Screens that open together share one question, which a caller who leaves does
// not end.
func TestReadsAtOnceAskOnce(t *testing.T) {
	f, p := newReadForge()
	ask := p.Ask
	p.Ask = func(ctx context.Context, repo RepoRef, account Account, etag string) (PermissionAnswer, error) {
		if err := ctx.Err(); err != nil {
			return PermissionAnswer{}, err
		}
		return ask(ctx, repo, account, etag)
	}
	left, leave := context.WithCancel(t.Context())
	leave()
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if may, err := p.Reads(left, permissionRepo, alice); err != nil || !may {
				t.Errorf("Reads = %v, %v", may, err)
			}
		})
	}
	all.Wait()
	if len(f.asked) != 1 || f.publics != 1 {
		t.Fatalf("asked %q and %d times whether it is public, want once each", f.asked, f.publics)
	}
}
