package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// ForgeKindForgejo is the one kind a forges entry may name today.
const ForgeKindForgejo = forge.KindForgejo

// Forge is one code host besides github.com, from the forges list. Its bot
// signs in with the access token in the environment variable TokenEnv, never
// with anything in this file.
type Forge struct {
	// Host is the forge's host name, such as git.example.com.
	Host string `yaml:"host"`
	// Kind is the software the forge runs: forgejo.
	Kind string `yaml:"kind"`
	// Handle is the bot account's login.
	Handle string `yaml:"handle"`
	// Repositories are owner/name on Host. Loading stores them as
	// host/owner/name, the form tickets and projects use.
	Repositories []string `yaml:"repositories"`
	// APIURL is the forge's API root. It defaults to https://<host>/api/v1.
	APIURL string `yaml:"api_url"`
	// TokenEnv names the environment variable that holds the bot's token.
	TokenEnv string `yaml:"token_env"`
	// Token is the bot's token, read from TokenEnv.
	Token string `yaml:"-"`
}

// Repositories are every repository listed in config.yaml: github.repositories,
// then each forge's, as host/owner/name.
func (c Config) Repositories() []string {
	repositories := append([]string(nil), c.GitHub.Repositories...)
	for _, listed := range c.Forges {
		repositories = append(repositories, listed.Repositories...)
	}
	return repositories
}

func applyForgeDefaults(forges []Forge, getenv func(string) string) ([]Forge, error) {
	seen := map[string]int{}
	for index := range forges {
		entry, err := applyForgeEntryDefaults(forges[index], getenv)
		if err != nil {
			return nil, fmt.Errorf("forges[%d]%w", index, err)
		}
		if first, ok := seen[entry.Host]; ok {
			return nil, fmt.Errorf("forges[%d].host %s is already forges[%d]", index, entry.Host, first)
		}
		seen[entry.Host] = index
		forges[index] = entry
	}
	return forges, nil
}

// applyForgeEntryDefaults checks one entry. Its errors start with the key
// they are about, so the caller puts the entry's index before them.
func applyForgeEntryDefaults(entry Forge, getenv func(string) string) (Forge, error) {
	entry.Host = strings.ToLower(strings.TrimSpace(entry.Host))
	switch {
	case entry.Host == "":
		return Forge{}, errors.New(".host is required")
	case !forge.ValidHost(entry.Host):
		return Forge{}, fmt.Errorf(".host %q is not a host name", entry.Host)
	case entry.Host == forge.GitHubHost:
		return Forge{}, fmt.Errorf(".host %s is the github section's forge; list its repositories in github.repositories", entry.Host)
	}
	if entry.Kind = strings.TrimSpace(entry.Kind); entry.Kind != ForgeKindForgejo {
		if entry.Kind == "" {
			return Forge{}, fmt.Errorf(".kind must be %q", ForgeKindForgejo)
		}
		return Forge{}, fmt.Errorf(".kind must be %q, not %q", ForgeKindForgejo, entry.Kind)
	}
	if entry.Handle = strings.TrimSpace(entry.Handle); entry.Handle == "" {
		return Forge{}, errors.New(".handle is required: the bot account's login")
	}
	repositories := make([]string, 0, len(entry.Repositories))
	for _, text := range entry.Repositories {
		text = strings.TrimSpace(text)
		ref, err := forge.ParseRepo(text)
		if err != nil {
			return Forge{}, fmt.Errorf(".repositories: %w", err)
		}
		// A bare owner/name reads as github.com; on a forge it means the
		// forge's own host.
		if bare := !strings.Contains(text, "://") && strings.Count(strings.Trim(text, "/"), "/") == 1; bare {
			ref.Host = entry.Host
		}
		if ref.Host != entry.Host {
			return Forge{}, fmt.Errorf(".repositories: %q is not on %s", text, entry.Host)
		}
		for _, listed := range repositories {
			if strings.EqualFold(listed, ref.String()) {
				return Forge{}, fmt.Errorf(".repositories lists %s twice", ref)
			}
		}
		repositories = append(repositories, ref.String())
	}
	entry.Repositories = repositories
	if entry.APIURL = strings.TrimRight(strings.TrimSpace(entry.APIURL), "/"); entry.APIURL == "" {
		entry.APIURL = "https://" + entry.Host + "/api/v1"
	}
	if parsed, err := url.Parse(entry.APIURL); err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return Forge{}, errors.New(".api_url must be an http or https URL")
	}
	if entry.TokenEnv = strings.TrimSpace(entry.TokenEnv); entry.TokenEnv == "" {
		return Forge{}, errors.New(".token_env is required: the environment variable that holds the bot's access token")
	}
	if entry.Token = strings.TrimSpace(getenv(entry.TokenEnv)); entry.Token == "" {
		return Forge{}, fmt.Errorf(": set %s to the bot's access token for %s", entry.TokenEnv, entry.Host)
	}
	return entry, nil
}
