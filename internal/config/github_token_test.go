package config

import (
	"testing"

	"github.com/LeonBerner/tsune/internal/forge"
)

func TestGitHubIssuesUseTheTokenThatGHUses(t *testing.T) {
	for name, test := range map[string]struct{ first, second, want string }{
		"both":                              {"one", "two", "one"},
		"only GITHUB_TOKEN":                 {"", "two", "two"},
		"a blank GH_TOKEN and no other":     {" ", "", ""},
		"a blank GH_TOKEN beside a token":   {" ", "two", ""},
		"a blank GITHUB_TOKEN and no other": {"", " ", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(forge.GitHubTokenEnv, test.first)
			t.Setenv("GITHUB_TOKEN", test.second)
			loaded, err := LoadConfig(writeTempConfig(t, "github:\n  repositories: [owner/one]\ngithub_issues: {}\n"))
			if err != nil {
				t.Fatal(err)
			}
			if got := loaded.GitHubIssues.Token; got != test.want {
				t.Errorf("the token is %q, want %q", got, test.want)
			}
			if err := loaded.GitHubIssues.CheckCredentials(false); (err == nil) != (test.want != "") {
				t.Errorf("err = %v, want an error only without a token", err)
			}
		})
	}
}
