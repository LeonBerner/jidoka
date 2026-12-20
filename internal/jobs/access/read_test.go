package access

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func TestReadableIsWhatTheirOwnAccountMayRead(t *testing.T) {
	repos := []string{"owner/other", "owner/repo", "git.example.com/owner/repo", "not a repository"}
	for _, test := range []struct {
		name   string
		reader jobs.ActsFor
		every  bool
		want   []string
	}{
		{name: "write access", reader: jobs.ActsForUser("writer"), want: []string{"owner/repo"}},
		{name: "read access", reader: jobs.ActsForUser("reader"), want: []string{"owner/repo"}},
		{name: "no access", reader: jobs.ActsForUser("stranger")},
		{name: "no linked account", reader: jobs.ActsForUser("unlinked")},
		{name: "a person who is gone", reader: jobs.ActsForUser("nobody")},
		{name: "nobody known", reader: ""},
		{name: "an app", reader: jobs.ActsForApp(forge.GitHubHost, "77")},
		{name: "an admin with no account", reader: jobs.ActsForUser("boss"), every: true},
		{name: "the operator", reader: jobs.ActsForOperator, every: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture()
			readable, err := f.Readable(t.Context(), test.reader, repos)
			if err != nil || readable.Every() != test.every || !slices.Equal(readable.Names(), test.want) {
				t.Fatalf("Readable = %+v, %v; want every %v or %q", readable, err, test.every, test.want)
			}
			for _, repo := range repos[:2] {
				if may, err := f.MayRead(t.Context(), test.reader, repo); err != nil || may != readable.Has(repo) {
					t.Fatalf("MayRead %s = %v, %v", repo, may, err)
				}
			}
			if len(f.refusals) != 0 {
				t.Fatalf("told %+v, want nothing: hiding is no refusal", f.refusals)
			}
		})
	}
}

// What the forge does not answer about is left out and told once. To someone
// who asks for it, it is an error, not a no.
func TestARepositoryTheForgeDoesNotAnswerAboutIsHidden(t *testing.T) {
	f := newFixture()
	var unread []string
	f.Unread = func(repo string, _ error) { unread = append(unread, repo) }
	f.forge.PermissionFunc = func(_ context.Context, repo forge.RepoRef, _ forge.Account) (forge.Permission, error) {
		if repo.Name == "other" {
			return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
		}
		return forge.PermissionRead, nil
	}
	for range 2 {
		readable, err := f.Readable(t.Context(), jobs.ActsForUser("reader"), []string{"owner/other", "owner/repo"})
		if err != nil || !slices.Equal(readable.Names(), []string{"owner/repo"}) {
			t.Fatalf("Readable = %+v, %v; want owner/repo", readable, err)
		}
	}
	if may, err := f.MayRead(t.Context(), jobs.ActsForUser("reader"), "owner/other"); may || err == nil {
		t.Fatalf("MayRead = %v, %v; want an error", may, err)
	}
	if !slices.Equal(unread, []string{"owner/other"}) {
		t.Fatalf("told of %q, want owner/other once", unread)
	}
	if _, err := f.Readable(t.Context(), jobs.ActsForUser("broken"), []string{"owner/repo"}); err == nil {
		t.Fatal("a team that cannot be read gave an answer")
	}
}

// A job reads other repositories for whoever it acts for. It reads everything
// for those Check lets write without asking a forge. For a team member, it reads
// what their own account may read. For anyone Check would refuse outright, it
// reads nothing.
func TestReadForIsWhatAJobMayReadForWhoeverItActsFor(t *testing.T) {
	repos := []string{"owner/other", "owner/repo"}
	for _, test := range []struct {
		name    string
		actsFor jobs.ActsFor
		want    []string
	}{
		{name: "write access", actsFor: jobs.ActsForUser("writer"), want: []string{"owner/repo"}},
		{name: "read access", actsFor: jobs.ActsForUser("reader"), want: []string{"owner/repo"}},
		{name: "no access", actsFor: jobs.ActsForUser("stranger")},
		{name: "no linked account", actsFor: jobs.ActsForUser("unlinked")},
		{name: "a person who is gone", actsFor: jobs.ActsForUser("nobody")},
		{name: "a person who may not start jobs", actsFor: jobs.ActsForUser("off")},
		{name: "an admin who may not start jobs", actsFor: jobs.ActsForUser("gone-boss")},
		{name: "nobody known", actsFor: ""},
		{name: "an app that is not allowed", actsFor: jobs.ActsForApp(forge.GitHubHost, "78")},
		{name: "an allowed app", actsFor: jobs.ActsForApp(forge.GitHubHost, "77"), want: repos},
		{name: "a tracker", actsFor: jobs.ActsForTracker("linear"), want: repos},
		{name: "an admin with no account", actsFor: jobs.ActsForUser("boss"), want: repos},
		{name: "the operator", actsFor: jobs.ActsForOperator, want: repos},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture()
			may, err := f.ReadFor(t.Context(), test.actsFor, repos)
			if err != nil || !slices.Equal(may, test.want) {
				t.Fatalf("ReadFor = %q, %v; want %q", may, err, test.want)
			}
			if len(f.refusals) != 0 {
				t.Fatalf("told %+v, want nothing: leaving a project out is no refusal", f.refusals)
			}
		})
	}
	f := newFixture()
	if _, err := f.ReadFor(t.Context(), jobs.ActsForUser("broken"), repos); err == nil {
		t.Fatal("a team that cannot be read gave an answer")
	}
}
