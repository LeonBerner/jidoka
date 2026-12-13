// Package forgeauth gives a run's steps their forge credentials, scoped to the
// job's repository.
package forgeauth

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// The variables every step gets for the job's forge. JIDOKA_REPO, the
// repository itself, comes from the job's vars.
const (
	HostEnv  = "JIDOKA_FORGE_HOST"
	KindEnv  = "JIDOKA_FORGE_KIND"
	TokenEnv = "JIDOKA_FORGE_TOKEN"
	// APIURLEnv is the forge's API root, for a kind of forge that has no
	// fixed one, such as Forgejo.
	APIURLEnv = "JIDOKA_FORGE_API_URL"
)

// TokenVariables are every variable that holds the step's forge token, so a
// new token replaces each and a script can strip them all.
var TokenVariables = []string{TokenEnv, "GH_TOKEN", "GITHUB_TOKEN"}

// StepEnvironment is the forge part of a step's environment: the forge's host,
// kind, API root and token, and a git credential helper that gives the token
// for the repository's own host and path and nothing else. No credential is
// written to Git configuration, command arguments, or remote URLs. On GitHub,
// gh's own variables are set too, so factories that call gh keep working.
func StepEnvironment(token string, repo forge.RepoRef, endpoint forge.Endpoint) ([]string, error) {
	kind := endpoint.Kind
	if token == "" || strings.ContainsAny(token, "\r\n\x00") {
		return nil, fmt.Errorf("forge credentials for %s need a token on one line", repo)
	}
	// The host and path are written into the helper, so only a repository
	// ParseRepo would give back unchanged may reach it.
	if parsed, err := forge.ParseRepo(repo.String()); err != nil || parsed != repo {
		return nil, fmt.Errorf("invalid repository %q", repo)
	}
	if kind == "" {
		return nil, fmt.Errorf("%s: %w", repo, forge.ErrNoForge)
	}
	settings := GitSettings(repo)
	env := []string{HostEnv + "=" + repo.Host, KindEnv + "=" + kind, TokenEnv + "=" + token}
	if endpoint.APIURL != "" {
		env = append(env, APIURLEnv+"="+endpoint.APIURL)
	}
	if kind == forge.KindGitHub {
		env = append(env, "GH_TOKEN="+token, "GITHUB_TOKEN="+token, "GH_HOST="+repo.Host)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_CONFIG_COUNT="+strconv.Itoa(len(settings)))
	for i, pair := range settings {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, pair[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, pair[1]))
	}
	return env, nil
}

// GitSettings are the git settings that give the forge token for the
// repository's own host and path over https, and nothing else: a credential
// helper reading JIDOKA_FORGE_TOKEN, after resets of every broader helper and
// extra header. Steps get them as command-line config, and so does the
// runner's own git when it fetches a checkpoint's base. repo must be one
// ParseRepo gives back unchanged.
func GitSettings(repo forge.RepoRef) [][2]string {
	return [][2]string{
		// An empty entry resets the list, so no broader helper from user
		// config answers instead.
		{"credential.helper", ""}, {"credential.helper", helper(repo)},
		{"credential.https://" + repo.Host + ".helper", ""}, {"credential.https://" + repo.Host + ".helper", helper(repo)},
		{"credential.useHttpPath", "true"},
		{"http.extraHeader", ""}, {"http.https://" + repo.Host + "/.extraHeader", ""},
		{"url.https://" + repo.Host + "/.insteadOf", "git@" + repo.Host + ":"},
		{"url.https://" + repo.Host + "/.insteadOf", "ssh://git@" + repo.Host + "/"},
	}
}

// helper is a git credential helper that answers only for https on the
// repository's host and path, with the token in JIDOKA_FORGE_TOKEN, so a
// fresh token between steps reaches it. ParseRepo allows no quote in a host
// or path, so single quotes hold them safely.
func helper(repo forge.RepoRef) string {
	return `!f() { test "$1" = get || exit 0; protocol= host= path=; while IFS= read -r line; do case "$line" in protocol=*) protocol=${line#protocol=} ;; host=*) host=${line#host=} ;; path=*) path=${line#path=} ;; esac; done; ` +
		`test "$protocol" = https && test "$host" = '` + repo.Host + `' && { test "$path" = '` + repo.Path() + `' || test "$path" = '` + repo.Path() + `.git'; } || exit 1; ` +
		`printf 'username=x-access-token\npassword=%s\n' "$` + TokenEnv + `"; }; f`
}
