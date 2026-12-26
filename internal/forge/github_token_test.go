package forge

import "testing"

func TestTheTokenIsTheOneThatGHUses(t *testing.T) {
	for name, test := range map[string]struct{ first, second, variable, token string }{
		"none":                    {},
		"both":                    {"one", "two", "GH_TOKEN", "one"},
		"only GITHUB_TOKEN":       {"", " two\n", "GITHUB_TOKEN", "two"},
		"a blank GH_TOKEN":        {" ", "two", "", ""},
		"a blank GITHUB_TOKEN":    {"", " ", "", ""},
		"a blank second variable": {"one", " ", "GH_TOKEN", "one"},
	} {
		t.Run(name, func(t *testing.T) {
			getenv := func(name string) string {
				return map[string]string{"GH_TOKEN": test.first, "GITHUB_TOKEN": test.second}[name]
			}
			if got := GitHubTokenVariable(getenv); got != test.variable {
				t.Errorf("the variable is %q, want %q", got, test.variable)
			}
			if got := GitHubToken(getenv); got != test.token {
				t.Errorf("the token is %q, want %q", got, test.token)
			}
		})
	}
}
