package config

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

const ForgeKindForgejo = forge.KindForgejo

type Forge struct {
	Host   string `yaml:"host"`
	Kind   string `yaml:"kind"`
	Handle string `yaml:"handle"`
	// Repositories are owner/name on Host. Loading stores them as
	// host/owner/name, the form jobs and projects use.
	Repositories []string     `yaml:"repositories"`
	APIURL       string       `yaml:"api_url"`
	TokenEnv     string       `yaml:"token_env"`
	Token        string       `yaml:"-"`
	ReviewBots   []string     `yaml:"review_bots"`
	Issues       *ForgeIssues `yaml:"issues"`
}

type ForgeIssues struct {
	Label           string `yaml:"label"`
	InProgressLabel string `yaml:"in_progress_label"`
	// Repositories is a subset of the forge's repositories to watch, stored
	// as host/owner/name. When omitted, all of them are watched.
	Repositories   []string `yaml:"repositories"`
	Pipeline       string   `yaml:"pipeline"`
	PollSeconds    int      `yaml:"poll_seconds"`
	MaxJobsPerHour int      `yaml:"max_jobs_per_hour"`
}

func (i ForgeIssues) PollInterval() time.Duration { return time.Duration(i.PollSeconds) * time.Second }

func (c Config) Repositories() []string {
	repositories := append([]string(nil), c.GitHub.Repositories...)
	for _, listed := range c.Forges {
		repositories = append(repositories, listed.Repositories...)
	}
	return repositories
}

func (c Config) CommentAccounts(host string) (handle string, reviewBots []string) {
	if host == forge.GitHubHost {
		return c.GitHub.Handle, c.GitHub.ReviewBots
	}
	for _, listed := range c.Forges {
		if listed.Host == host {
			return listed.Handle, listed.ReviewBots
		}
	}
	return "", nil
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

// Errors from applyForgeEntryDefaults start with the key they are about, so the
// caller puts the entry's index before them.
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
		// A bare owner/name reads as github.com. On a forge it means the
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
	if err := checkReviewBots(entry.ReviewBots, entry.Handle); err != nil {
		return Forge{}, fmt.Errorf(".review_bots: %w", err)
	}
	if entry.Issues != nil {
		issues, err := applyForgeIssuesDefaults(*entry.Issues, entry)
		if err != nil {
			return Forge{}, fmt.Errorf(".issues%w", err)
		}
		entry.Issues = &issues
	}
	return entry, nil
}

func checkReviewBots(bots []string, handle string) error {
	for index, login := range bots {
		login = strings.TrimSpace(login)
		switch {
		case !forge.ValidLogin(login) || strings.Contains(login, "*"):
			return fmt.Errorf("%q is not a login; list each bot by its own", login)
		case strings.EqualFold(login, strings.TrimSpace(handle)):
			return fmt.Errorf("%s is Jidoka's own account, whose comments never count", login)
		}
		bots[index] = login
	}
	return nil
}

func applyForgeIssuesDefaults(issues ForgeIssues, entry Forge) (ForgeIssues, error) {
	if issues.Label = strings.TrimSpace(issues.Label); issues.Label == "" {
		issues.Label = defaultGitHubIssuesLabel
	}
	issues.InProgressLabel = strings.TrimSpace(issues.InProgressLabel)
	if strings.EqualFold(issues.InProgressLabel, issues.Label) {
		return ForgeIssues{}, errors.New(".in_progress_label must differ from label")
	}
	issues.Pipeline = strings.TrimSpace(issues.Pipeline)
	switch {
	case issues.PollSeconds == 0:
		issues.PollSeconds = defaultGitHubIssuesPollSeconds
	case issues.PollSeconds < minGitHubIssuesPollSeconds:
		return ForgeIssues{}, fmt.Errorf(".poll_seconds must be at least %d", minGitHubIssuesPollSeconds)
	}
	switch {
	case issues.MaxJobsPerHour == 0:
		issues.MaxJobsPerHour = defaultGitHubIssuesJobsPerHour
	case issues.MaxJobsPerHour < 0:
		return ForgeIssues{}, errors.New(".max_jobs_per_hour must be positive")
	}
	if len(issues.Repositories) == 0 {
		if len(entry.Repositories) == 0 {
			return ForgeIssues{}, errors.New(": list the forge's repositories, whose issues Jidoka watches")
		}
		issues.Repositories = slices.Clone(entry.Repositories)
		return issues, nil
	}
	watched := make([]string, 0, len(issues.Repositories))
	for _, text := range issues.Repositories {
		text = strings.TrimSpace(text)
		name := text
		if !strings.Contains(text, "://") && strings.Count(strings.Trim(text, "/"), "/") == 1 {
			name = entry.Host + "/" + strings.Trim(text, "/")
		}
		index := slices.IndexFunc(entry.Repositories, func(listed string) bool { return strings.EqualFold(listed, name) })
		if index < 0 {
			return ForgeIssues{}, fmt.Errorf(".repositories: %s must also be listed in the forge's repositories", text)
		}
		if canonical := entry.Repositories[index]; !slices.Contains(watched, canonical) {
			watched = append(watched, canonical)
		}
	}
	issues.Repositories = watched
	return issues, nil
}
