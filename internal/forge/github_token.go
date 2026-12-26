package forge

import "strings"

// GitHubTokenVariable names the variable that has the token for gh, which falls back to a stored login without one.
func GitHubTokenVariable(getenv func(string) string) string {
	for _, name := range []string{GitHubTokenEnv, "GITHUB_TOKEN"} {
		value := getenv(name)
		if strings.TrimSpace(value) != "" {
			return name
		}
		// gh takes a blank value for a token and reads no other variable.
		if value != "" {
			return ""
		}
	}
	return ""
}

func GitHubToken(getenv func(string) string) string {
	variable := GitHubTokenVariable(getenv)
	if variable == "" {
		return ""
	}
	return strings.TrimSpace(getenv(variable))
}
