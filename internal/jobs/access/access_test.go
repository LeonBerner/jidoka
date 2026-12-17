package access

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

type fakePeople map[string]Person

func (p fakePeople) Person(_ context.Context, id string) (Person, error) {
	if id == "broken" {
		return Person{}, errors.New("database is locked")
	}
	person, ok := p[id]
	if !ok {
		return Person{}, ErrNoPerson
	}
	return person, nil
}

func (p fakePeople) Holder(_ context.Context, host, accountID string) (Person, error) {
	if accountID == "500" {
		return Person{}, errors.New("database is locked")
	}
	for _, person := range p {
		if person.Accounts[host].ID == accountID {
			return person, nil
		}
	}
	return Person{}, ErrNoPerson
}

func member(id, accountID string) Person {
	person := Person{ID: id, Name: id, MayStartJobs: true, Accounts: map[string]forge.Account{}}
	if accountID != "" {
		person.Accounts[forge.GitHubHost] = forge.Account{ID: accountID, Login: id}
	}
	return person
}

type fixture struct {
	*Checker
	forge    *forgetest.Forge
	refusals []*Refusal
	now      time.Time
}

func newFixture() *fixture {
	f := &fixture{forge: forgetest.New(), now: time.Unix(1_800_000_000, 0)}
	off, admin, disabledAdmin := member("off", "5"), member("boss", ""), member("gone-boss", "6")
	off.MayStartJobs = false
	admin.Admin = true
	disabledAdmin.Admin, disabledAdmin.MayStartJobs = true, false
	people := fakePeople{"off": off, "boss": admin, "gone-boss": disabledAdmin, "writer": member("writer", "1"), "reader": member("reader", "2"), "stranger": member("stranger", "3"), "unlinked": member("unlinked", "")}
	f.forge.SetPermission("owner/repo", "1", forge.PermissionWrite)
	f.forge.SetPermission("owner/repo", "2", forge.PermissionRead)
	f.forge.SetPermission("owner/repo", "5", forge.PermissionWrite)
	f.Checker = &Checker{
		People:  people,
		Forges:  func() forge.Forges { return forge.Forges{forge.GitHubHost: f.forge} },
		Apps:    func(string) []string { return []string{"77"} },
		Refused: func(_ context.Context, refusal *Refusal) { f.refusals = append(f.refusals, refusal) },
		Now:     func() time.Time { return f.now },
	}
	return f
}

// Everyone who may not write is refused with the reason, and each refusal is
// told once.
func TestCheckLetsThroughOnlyWhoMayWrite(t *testing.T) {
	for _, test := range []struct {
		name      string
		actsFor   jobs.ActsFor
		repo      string
		reason    string
		transient bool
	}{
		{name: "write access", actsFor: jobs.ActsForUser("writer")},
		{name: "an admin with no account", actsFor: jobs.ActsForUser("boss")},
		{name: "the operator", actsFor: jobs.ActsForOperator},
		{name: "a tracker with its own list", actsFor: jobs.ActsForTracker("linear")},
		{name: "an allowed app", actsFor: jobs.ActsForApp(forge.GitHubHost, "77")},
		{name: "read access", actsFor: jobs.ActsForUser("reader"), reason: "may only read it on GitHub"},
		{name: "no access", actsFor: jobs.ActsForUser("stranger"), reason: "has no access to it on GitHub"},
		{name: "another repository", actsFor: jobs.ActsForUser("writer"), repo: "owner/other", reason: "has no access"},
		{name: "a repository no forge serves", actsFor: jobs.ActsForUser("writer"), repo: "git.example.com/owner/repo", reason: "cannot ask the forge"},
		{name: "no linked account", actsFor: jobs.ActsForUser("unlinked"), reason: "no linked account on github.com"},
		{name: "a role that starts no jobs", actsFor: jobs.ActsForUser("off"), reason: "may not start jobs"},
		{name: "an admin who was turned off", actsFor: jobs.ActsForUser("gone-boss"), reason: "may not start jobs"},
		{name: "a person who is gone", actsFor: jobs.ActsForUser("nobody"), reason: "no longer a member"},
		{name: "a team that cannot be read", actsFor: jobs.ActsForUser("broken"), reason: "database is locked", transient: true},
		{name: "another app", actsFor: jobs.ActsForApp(forge.GitHubHost, "78"), reason: "not in allowed_apps"},
		{name: "nobody known", actsFor: "", reason: "not known"},
		{name: "a user with no ID", actsFor: jobs.ActsForUser(""), reason: "not known"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture()
			if test.repo == "" {
				test.repo = "owner/repo"
			}
			err := f.Check(t.Context(), Request{ActsFor: test.actsFor, Repo: test.repo, Action: "start a job"})
			if test.reason == "" {
				if err != nil || len(f.refusals) != 0 {
					t.Fatalf("Check = %v with %d refusals told, want nil and none", err, len(f.refusals))
				}
				return
			}
			refusal := Refused(err)
			if refusal == nil || !strings.Contains(err.Error(), test.reason) || refusal.Transient != test.transient || Permanent(err) == test.transient {
				t.Fatalf("Check = %v (%+v), want a refusal with %q, transient %v", err, refusal, test.reason, test.transient)
			}
			if len(f.refusals) != 1 || f.refusals[0] != refusal || refusal.Target != test.repo {
				t.Fatalf("told %+v, want the one refusal with its target", f.refusals)
			}
		})
	}
}

// No answer from the forge is a refusal, and only one that may pass is worth
// asking again.
func TestNoAnswerFromTheForgeIsARefusal(t *testing.T) {
	for kind, transient := range map[forge.ErrorKind]bool{forge.Transient: true, forge.RateLimited: true, forge.Permanent: false, forge.NotFound: false} {
		f := newFixture()
		f.forge.PermissionFunc = func(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
			return forge.PermissionWrite, forge.Classify(kind, errors.New("no answer"))
		}
		err := f.Check(t.Context(), Request{ActsFor: jobs.ActsForUser("writer"), Repo: "owner/repo", Action: "start a job"})
		if refusal := Refused(err); refusal == nil || refusal.Transient != transient || !strings.Contains(err.Error(), "GitHub did not say") {
			t.Errorf("%s: Check = %v, want a refusal with transient %v", kind, err, transient)
		}
	}
}

func TestSenderIsTheLinkedMemberOrAnAllowedApp(t *testing.T) {
	for _, test := range []struct {
		name, id string
		app      bool
		want     jobs.ActsFor
		reason   string
	}{
		{name: "a member", id: "2", want: jobs.ActsForUser("reader")},
		{name: "an allowed app", id: "77", app: true, want: jobs.ActsForApp(forge.GitHubHost, "77")},
		{name: "an allowed app's ID on a person", id: "77", reason: "linked to no member"},
		{name: "a member's ID on an app", id: "1", app: true, reason: "not in allowed_apps"},
		{name: "nobody", id: "", reason: "not known"},
		{name: "a stranger", id: "404", reason: "linked to no member"},
		{name: "a team that cannot be read", id: "500", reason: "database is locked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture()
			got, err := f.Sender(t.Context(), forge.GitHubHost, test.id, test.app, Request{Repo: "owner/repo", Action: "start a job"})
			if got != test.want || (err == nil) != (test.reason == "") || err != nil && !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("Sender = %q, %v; want %q, %q", got, err, test.want, test.reason)
			}
			if told := len(f.refusals); (told == 1) != (test.reason != "") {
				t.Fatalf("%d refusals told", told)
			}
		})
	}
}

// A schedule asks every half minute, so its refusal is told once an hour, and
// what differs is told apart.
func TestARepeatedRefusalIsToldOnceAnHour(t *testing.T) {
	f := newFixture()
	ask := func(target string, repeats bool) {
		_ = f.Check(t.Context(), Request{ActsFor: jobs.ActsForUser("reader"), Repo: "owner/repo", Action: "start a job", Target: target, Repeats: repeats})
	}
	ask("nightly", true)
	ask("nightly", true)
	ask("weekly", true)
	if len(f.refusals) != 2 {
		t.Fatalf("%d refusals told, want one for each automation", len(f.refusals))
	}
	f.now = f.now.Add(repeatQuiet)
	ask("nightly", true)
	ask("nightly", false)
	ask("nightly", false)
	if len(f.refusals) != 5 {
		t.Fatalf("%d refusals told, want 5", len(f.refusals))
	}
}

// A person is named by the login their account has now, and nobody is named in
// place of someone who has none.
func TestCreditNamesOnlyALinkedMember(t *testing.T) {
	f := newFixture()
	f.forge.SetAccount(forge.Account{ID: "1", Login: "writer-renamed"})
	ask := func(actsFor jobs.ActsFor) (forge.Account, forge.Identity, error) {
		t.Helper()
		account, err := f.Account(t.Context(), actsFor, "owner/repo")
		if err != nil {
			return forge.Account{}, forge.Identity{}, err
		}
		credit, err := f.Credit(t.Context(), actsFor, "owner/repo")
		return account, credit, err
	}
	account, credit, err := ask(jobs.ActsForUser("writer"))
	if want := (forge.Identity{Name: "writer-renamed", Email: "1+writer-renamed@users.noreply.github.com"}); err != nil || account.ID != "1" || credit != want {
		t.Fatalf("writer = %+v, %+v, %v; want %+v", account, credit, err, want)
	}
	for _, nobody := range []jobs.ActsFor{"", jobs.ActsForOperator, jobs.ActsForTracker("linear"), jobs.ActsForApp(forge.GitHubHost, "77"), jobs.ActsForUser("unlinked"), jobs.ActsForUser("gone")} {
		if account, credit, err := ask(nobody); err != nil || account != (forge.Account{}) || credit != (forge.Identity{}) {
			t.Errorf("%q = %+v, %+v, %v; want nobody", nobody, account, credit, err)
		}
	}
	// The forge no longer has reader's account.
	if credit, err := f.Credit(t.Context(), jobs.ActsForUser("reader"), "owner/repo"); err != nil || credit != (forge.Identity{}) {
		t.Errorf("reader = %+v, %v; want nobody", credit, err)
	}
	if _, _, err := ask(jobs.ActsForUser("broken")); err == nil {
		t.Error("a team that cannot be read is taken for nobody")
	}
}

// A job whose project has a home repository asks to read it, which needs no
// write access.
func TestReadingNeedsOnlyReadAccess(t *testing.T) {
	f := newFixture()
	for actsFor, want := range map[jobs.ActsFor]string{
		jobs.ActsForUser("writer"):   "",
		jobs.ActsForUser("reader"):   "",
		jobs.ActsForUser("boss"):     "",
		jobs.ActsForUser("stranger"): "that reads owner/repo: ",
		jobs.ActsForUser("unlinked"): "no linked account",
	} {
		err := f.Check(t.Context(), Request{ActsFor: actsFor, Repo: "owner/repo", Action: "start a job", Reads: true})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("Check for %s = %v, want %q", actsFor, err, want)
		}
	}
}
