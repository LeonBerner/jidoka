package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadForges(t *testing.T, body string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, body)
	return LoadConfig(path)
}

func TestForgesReadEveryKeyAndApplyDefaults(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", " secret-token \n")
	t.Setenv("CODEBERG_TOKEN", "other")
	loaded, err := loadForges(t, `github:
  handle: jidoka-bot
  repositories: [octo/app]
forges:
  - host: Git.Example.com
    kind: forgejo
    handle: jidoka
    repositories: [team/app, team/site]
    token_env: FORGEJO_TOKEN
  - host: codeberg.org
    kind: forgejo
    handle: jidoka-codeberg
    api_url: https://codeberg.org/api/v1/
    token_env: CODEBERG_TOKEN
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Forges) != 2 {
		t.Fatalf("forges = %+v", loaded.Forges)
	}
	first := loaded.Forges[0]
	if first.Host != "git.example.com" || first.Kind != ForgeKindForgejo || first.Handle != "jidoka" {
		t.Fatalf("first forge = %+v", first)
	}
	if first.APIURL != "https://git.example.com/api/v1" {
		t.Fatalf("default api_url = %q", first.APIURL)
	}
	if first.Token != "secret-token" {
		t.Fatalf("token = %q, want it read from FORGEJO_TOKEN and trimmed", first.Token)
	}
	if want := []string{"git.example.com/team/app", "git.example.com/team/site"}; !slices.Equal(first.Repositories, want) {
		t.Fatalf("repositories = %q, want %q", first.Repositories, want)
	}
	if second := loaded.Forges[1]; second.APIURL != "https://codeberg.org/api/v1" || second.Token != "other" || len(second.Repositories) != 0 {
		t.Fatalf("second forge = %+v", second)
	}
	want := []string{"octo/app", "git.example.com/team/app", "git.example.com/team/site"}
	if got := loaded.Repositories(); !slices.Equal(got, want) {
		t.Fatalf("Repositories() = %q, want %q", got, want)
	}
}

func TestForgesAcceptHostQualifiedRepositoriesOnTheirOwnHost(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "token")
	loaded, err := loadForges(t, `forges:
  - host: git.example.com
    kind: forgejo
    handle: jidoka
    repositories: [git.example.com/team/app, https://git.example.com/team/site.git]
    token_env: FORGEJO_TOKEN
`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"git.example.com/team/app", "git.example.com/team/site"}; !slices.Equal(loaded.Forges[0].Repositories, want) {
		t.Fatalf("repositories = %q, want %q", loaded.Forges[0].Repositories, want)
	}
}

func TestNoForgesLeavesGitHubAlone(t *testing.T) {
	loaded, err := loadForges(t, "github:\n  handle: bot\n  repositories: [octo/app]\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Forges) != 0 || !slices.Equal(loaded.Repositories(), []string{"octo/app"}) {
		t.Fatalf("forges = %+v, repositories = %q", loaded.Forges, loaded.Repositories())
	}
}

func TestForgesRejectInvalidEntries(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "token")
	t.Setenv("EMPTY_TOKEN", "  ")
	entry := func(lines ...string) string {
		return "forges:\n  - " + strings.Join(lines, "\n    ") + "\n"
	}
	valid := []string{"host: git.example.com", "kind: forgejo", "handle: jidoka", "repositories: [team/app]", "token_env: FORGEJO_TOKEN"}
	without := func(key string) []string {
		var kept []string
		for _, line := range valid {
			if !strings.HasPrefix(line, key+":") {
				kept = append(kept, line)
			}
		}
		return kept
	}
	with := func(key, value string) []string { return append(without(key), key+": "+value) }
	for _, test := range []struct {
		name, body, want string
	}{
		{"no host", entry(without("host")...), "forges[0].host is required"},
		{"bad host", entry(with("host", "not a host")...), `forges[0].host "not a host" is not a host name`},
		{"github host", entry(with("host", "github.com")...), "forges[0].host github.com is the github section's forge"},
		{"no kind", entry(without("kind")...), `forges[0].kind must be "forgejo"`},
		{"unknown kind", entry(with("kind", "gitlab")...), `forges[0].kind must be "forgejo", not "gitlab"`},
		{"no handle", entry(without("handle")...), "forges[0].handle is required: the bot account's login"},
		{"bad repository", entry(with("repositories", "[app]")...), `forges[0].repositories: "app" is not a repository like owner/name`},
		{"repository on another host", entry(with("repositories", "[other.example.com/team/app]")...), `forges[0].repositories: "other.example.com/team/app" is not on git.example.com`},
		{"duplicate repository", entry(with("repositories", "[team/app, Team/App]")...), "forges[0].repositories lists git.example.com/Team/App twice"},
		{"bad api url", entry(with("api_url", "ftp://git.example.com/api")...), "forges[0].api_url must be an http or https URL"},
		{"no token env", entry(without("token_env")...), "forges[0].token_env is required: the environment variable that holds the bot's access token"},
		{"empty token", entry(with("token_env", "EMPTY_TOKEN")...), "forges[0]: set EMPTY_TOKEN to the bot's access token for git.example.com"},
		{"unset token", entry(with("token_env", "UNSET_JIDOKA_TOKEN")...), "forges[0]: set UNSET_JIDOKA_TOKEN to the bot's access token for git.example.com"},
		{"duplicate host", entry(valid...) + "  - " + strings.Join(with("host", "Git.Example.com"), "\n    ") + "\n", "forges[1].host git.example.com is already forges[0]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := loadForges(t, test.body)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
}

func TestForgesNeverReadATokenFromTheFile(t *testing.T) {
	_, err := loadForges(t, "forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: jidoka\n    token: secret\n")
	if err == nil || !strings.Contains(err.Error(), "unknown key token") {
		t.Fatalf("err = %v, want the token key refused", err)
	}
}
