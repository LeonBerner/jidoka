package forge

import (
	"errors"
	"fmt"
	"testing"
)

func TestParseRepo(t *testing.T) {
	for _, test := range []struct {
		input  string
		want   RepoRef
		string string
	}{
		{"owner/name", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"  Owner/Some.Repo_1-x  ", RepoRef{"github.com", "Owner", "Some.Repo_1-x"}, "Owner/Some.Repo_1-x"},
		{"github.com/owner/name", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"GitHub.com/owner/name", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"codeberg.org/o/n", RepoRef{"codeberg.org", "o", "n"}, "codeberg.org/o/n"},
		{"git.example.com:8443/team/app", RepoRef{"git.example.com:8443", "team", "app"}, "git.example.com:8443/team/app"},
		{"owner/name.git", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"codeberg.org/o/n.git", RepoRef{"codeberg.org", "o", "n"}, "codeberg.org/o/n"},
		{"https://github.com/owner/name", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"https://github.com/owner/name/", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"https://github.com/owner/name.git", RepoRef{"github.com", "owner", "name"}, "owner/name"},
		{"http://codeberg.org/o/n", RepoRef{"codeberg.org", "o", "n"}, "codeberg.org/o/n"},
	} {
		t.Run(test.input, func(t *testing.T) {
			got, err := ParseRepo(test.input)
			if err != nil {
				t.Fatalf("ParseRepo(%q): %v", test.input, err)
			}
			if got != test.want {
				t.Fatalf("ParseRepo(%q) = %#v, want %#v", test.input, got, test.want)
			}
			if got.String() != test.string {
				t.Fatalf("String() = %q, want %q", got.String(), test.string)
			}
			again, err := ParseRepo(got.String())
			if err != nil || again != got {
				t.Fatalf("String() %q does not round-trip: %#v, %v", got.String(), again, err)
			}
		})
	}
}

func TestParseRepoRejects(t *testing.T) {
	for _, input := range []string{
		"",
		"owner",
		"owner/",
		"/name",
		"owner/name/extra/more",
		"-owner/name",
		"owner/.name",
		"owner/na..me",
		"owner/..",
		"own er/name",
		"owner/name?x=1",
		"localhost/owner/name",
		"bad_host.com/owner/name",
		"ssh://git@github.com/owner/name",
		"https://user@github.com/owner/name",
		"https://github.com/owner/name?tab=readme",
		"https://github.com/owner",
		"https://github.com/owner/name/pull/1",
		"file:///owner/name",
	} {
		if got, err := ParseRepo(input); err == nil {
			t.Errorf("ParseRepo(%q) = %#v, want an error", input, got)
		}
	}
}

func TestParseGitHubRepoNeedsTheStoredForm(t *testing.T) {
	if _, err := ParseGitHubRepo("owner/name"); err != nil {
		t.Fatalf("owner/name: %v", err)
	}
	for _, input := range []string{" owner/name", "owner/name\n", "codeberg.org/o/n", "github.com/owner/name", "owner/name.git", "https://github.com/owner/name", "owner"} {
		if _, err := ParseGitHubRepo(input); err == nil {
			t.Errorf("ParseGitHubRepo(%q) accepted a non-canonical GitHub repository", input)
		}
	}
}

type hostForge struct {
	Forge
	host string
}

func (f hostForge) PRURL(repo RepoRef, number int) string {
	return fmt.Sprintf("https://%s/%s/pr/%d", f.host, repo.Path(), number)
}

func TestForgesResolveByHost(t *testing.T) {
	github, codeberg := hostForge{host: "github.com"}, hostForge{host: "codeberg.org"}
	forges := Forges{"github.com": github, "codeberg.org": codeberg}
	if got := forges.PRURL("owner/name", 4); got != "https://github.com/owner/name/pr/4" {
		t.Fatalf("github PR URL = %q", got)
	}
	if got := forges.PRURL("codeberg.org/o/n", 4); got != "https://codeberg.org/o/n/pr/4" {
		t.Fatalf("codeberg PR URL = %q", got)
	}
	if got := forges.PRURL("owner/name", 0); got != "" {
		t.Fatalf("PR URL without a number = %q", got)
	}
	if _, _, err := forges.Resolve("gitlab.com/o/n"); !errors.Is(err, ErrNoForge) {
		t.Fatalf("unknown host: %v, want ErrNoForge", err)
	}
	if got := forges.PRURL("gitlab.com/o/n", 4); got != "" {
		t.Fatalf("unknown host PR URL = %q, want empty", got)
	}
}
