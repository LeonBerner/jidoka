// Package forgeauth gives a run's steps their forge credentials, scoped to the
// job's repository and to the repositories the run may read.
package forgeauth

import (
	"errors"
	"fmt"
	"slices"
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

// AgentTokenEnv holds the token the step's agents get for the job's
// repository, which only reads. A step has it only when there is one. ForAgent
// puts it in place of the step's own token.
const AgentTokenEnv = "JIDOKA_FORGE_AGENT_TOKEN"

// readTokenPrefix starts the variable of each token that reads one of the
// other repositories the run may read. The rest of the name is its position.
const readTokenPrefix = "JIDOKA_FORGE_READ_TOKEN_"

// ReadTokenVariable holds the token of the repository at index among those the
// run may read.
func ReadTokenVariable(index int) string { return readTokenPrefix + strconv.Itoa(index) }

// HoldsToken reports whether a step's variable holds a forge token: one of
// TokenVariables, the agents' token, or a token to read another repository.
func HoldsToken(name string) bool {
	return slices.Contains(TokenVariables, name) || name == AgentTokenEnv || strings.HasPrefix(name, readTokenPrefix)
}

// AgentEnvironment is the variable that gives a step the agents' token, or
// nothing when there is none.
func AgentEnvironment(token string) ([]string, error) {
	if token == "" {
		return nil, nil
	}
	if strings.ContainsAny(token, "\r\n\x00") {
		return nil, errors.New("the agents' forge token needs to be on one line")
	}
	return []string{AgentTokenEnv + "=" + token}, nil
}

// ForAgent is a step's environment as an agent gets it. Each of
// TokenVariables holds the token of AgentTokenEnv, which only reads. ForAgent
// removes AgentTokenEnv, so neither git nor gh nor the agent has the token
// that writes. The git credential helper reads TokenEnv, so it sends the
// token that reads too. ForAgent returns an environment without AgentTokenEnv,
// where the forge could make no such token, as it is.
func ForAgent(environment []string) []string {
	agent, found := "", false
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, AgentTokenEnv+"="); ok {
			agent, found = value, true
		}
	}
	if !found {
		return environment
	}
	swapped := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		switch {
		case name == AgentTokenEnv:
		case slices.Contains(TokenVariables, name):
			swapped = append(swapped, name+"="+agent)
		default:
			swapped = append(swapped, entry)
		}
	}
	return swapped
}

// Readable is a repository other than the job's own that a step may read, and
// the token that reads it.
type Readable struct {
	Repo  forge.RepoRef
	Token string
}

// StepEnvironment is the forge part of a step's environment. It holds the
// forge's host, kind, API root and token, and a git credential helper. The
// helper gives the token for the repository's own host and path, and the token
// of each repository in read for that one's. It gives nothing else.
// StepEnvironment writes no credential to Git configuration, command
// arguments, or remote URLs. On GitHub, it sets gh's own variables too, so
// factories that call gh keep working.
func StepEnvironment(token string, repo forge.RepoRef, endpoint forge.Endpoint, read ...Readable) ([]string, error) {
	kind := endpoint.Kind
	granted := []grant{{repo, TokenEnv}}
	env := []string{}
	for index, each := range append([]Readable{{repo, token}}, read...) {
		if each.Token == "" || strings.ContainsAny(each.Token, "\r\n\x00") {
			return nil, fmt.Errorf("forge credentials for %s need a token on one line", each.Repo)
		}
		// The host and path are written into the helper, so only a repository
		// ParseRepo would give back unchanged may reach it.
		if parsed, err := forge.ParseRepo(each.Repo.String()); err != nil || parsed != each.Repo {
			return nil, fmt.Errorf("invalid repository %q", each.Repo)
		}
		if index > 0 {
			variable := ReadTokenVariable(index - 1)
			granted = append(granted, grant{each.Repo, variable})
			env = append(env, variable+"="+each.Token)
		}
	}
	if kind == "" {
		return nil, fmt.Errorf("%s: %w", repo, forge.ErrNoForge)
	}
	settings := gitSettings(granted)
	env = append(env, HostEnv+"="+repo.Host, KindEnv+"="+kind, TokenEnv+"="+token)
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
// repository's own host and path over https, and nothing else. They are a
// credential helper that reads JIDOKA_FORGE_TOKEN, after resets of every
// broader helper and extra header. Steps get them as command-line config, and
// so does the runner's own git when it fetches a checkpoint's base. repo must
// be one ParseRepo gives back unchanged.
func GitSettings(repo forge.RepoRef) [][2]string { return gitSettings([]grant{{repo, TokenEnv}}) }

// grant is a repository, and the variable that holds the token for it.
type grant struct {
	repo     forge.RepoRef
	variable string
}

func gitSettings(granted []grant) [][2]string {
	answer := helper(granted)
	// An empty entry resets the list, so no broader helper from user config
	// answers instead.
	settings := [][2]string{{"credential.helper", ""}, {"credential.helper", answer}, {"credential.useHttpPath", "true"}, {"http.extraHeader", ""}}
	var hosts []string
	for _, each := range granted {
		host := each.repo.Host
		if slices.Contains(hosts, host) {
			continue
		}
		hosts = append(hosts, host)
		settings = append(settings,
			[2]string{"credential.https://" + host + ".helper", ""}, [2]string{"credential.https://" + host + ".helper", answer},
			[2]string{"http.https://" + host + "/.extraHeader", ""},
			[2]string{"url.https://" + host + "/.insteadOf", "git@" + host + ":"},
			[2]string{"url.https://" + host + "/.insteadOf", "ssh://git@" + host + "/"},
		)
	}
	return settings
}

// helper is a git credential helper that answers only for https on the host and
// path of each granted repository. It answers with the token in that
// repository's own variable, so a fresh token between steps reaches it.
// ParseRepo allows no quote in a host or path, so single quotes hold them
// safely.
func helper(granted []grant) string {
	var pick strings.Builder
	for _, each := range granted {
		host, path := each.repo.Host, each.repo.Path()
		pick.WriteString(`if test "$host" = '` + host + `' && { test "$path" = '` + path + `' || test "$path" = '` + path + `.git'; }; then token=$` + each.variable + `; el`)
	}
	return `!f() { test "$1" = get || exit 0; protocol= host= path= token=; while IFS= read -r line; do case "$line" in protocol=*) protocol=${line#protocol=} ;; host=*) host=${line#host=} ;; path=*) path=${line#path=} ;; esac; done; ` +
		`test "$protocol" = https || exit 1; ` + pick.String() + `se exit 1; fi; ` +
		`printf 'username=x-access-token\npassword=%s\n' "$token"; }; f`
}
