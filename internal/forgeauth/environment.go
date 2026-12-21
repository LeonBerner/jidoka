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

const (
	HostEnv   = "JIDOKA_FORGE_HOST"
	KindEnv   = "JIDOKA_FORGE_KIND"
	TokenEnv  = "JIDOKA_FORGE_TOKEN"
	APIURLEnv = "JIDOKA_FORGE_API_URL"
)

var TokenVariables = []string{TokenEnv, "GH_TOKEN", "GITHUB_TOKEN"}

const AgentTokenEnv = "JIDOKA_FORGE_AGENT_TOKEN"

const readTokenPrefix = "JIDOKA_FORGE_READ_TOKEN_"

func ReadTokenVariable(index int) string { return readTokenPrefix + strconv.Itoa(index) }

func HoldsToken(name string) bool {
	return slices.Contains(TokenVariables, name) || name == AgentTokenEnv || strings.HasPrefix(name, readTokenPrefix)
}

func AgentEnvironment(token string) ([]string, error) {
	if token == "" {
		return nil, nil
	}
	if strings.ContainsAny(token, "\r\n\x00") {
		return nil, errors.New("the agents' forge token needs to be on one line")
	}
	return []string{AgentTokenEnv + "=" + token}, nil
}

// ForAgent removes AgentTokenEnv, so neither git nor gh nor the agent has the
// token that writes.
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

type Readable struct {
	Repo  forge.RepoRef
	Token string
}

// StepEnvironment writes no credential to Git configuration, command arguments
// or remote URLs.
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

// repo must be one that ParseRepo gives back unchanged.
func GitSettings(repo forge.RepoRef) [][2]string { return gitSettings([]grant{{repo, TokenEnv}}) }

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
