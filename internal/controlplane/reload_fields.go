package controlplane

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
)

type pollers uint8

const (
	restartLinear pollers = 1 << iota
	restartGitHubIssues
	restartForgejoIssues
)

// field is a setting that a reload can change.
type field struct {
	// name is empty for a value that a poller has and that no report names.
	name string
	read func(*serverState) any
	// tell replaces "name: old -> new".
	tell func(name string, prev, next *serverState) []string
	// restarts are the pollers that hold a copy of the value.
	restarts pollers
}

// section is reported in one line when it has a name.
type section struct {
	name     string
	on       func(*serverState) bool
	restarts pollers
	fields   []field
}

// Slices and maps are read as text, so an empty one equals one that is not there.
var liveSections = []section{
	{fields: []field{
		{name: "server.factory", read: func(s *serverState) any { return s.config.Server.Factory }, tell: tellName},
		{name: "server.default_pipeline", read: func(s *serverState) any { return s.config.Server.EffectiveDefaultPipeline() }},
		{name: "server.run_timeout", read: func(s *serverState) any { return s.config.Server.RunDeadline() }},
		{name: "server.queue_timeout", read: func(s *serverState) any { return queueDeadline(s.config.Server) }},
		{name: "server.retention_days", read: func(s *serverState) any { return s.config.Server.EffectiveRetentionDays() }},
		{name: "server.output_retention_days", read: func(s *serverState) any { return s.config.Server.EffectiveOutputRetentionDays() }},
		{name: "server.checkpoint_retention_days", read: func(s *serverState) any { return s.config.Server.EffectiveCheckpointRetentionDays() }},
		{name: "github.handle", read: func(s *serverState) any { return s.config.GitHub.Handle }, restarts: restartGitHubIssues},
		{name: "github.steward_retries", read: func(s *serverState) any { return s.config.GitHub.StewardRetryLimit() }},
		{name: "github.review_bots", read: func(s *serverState) any { return listed(s.config.GitHub.ReviewBots) }},
		{name: "github.repositories", read: func(s *serverState) any { return s.config.GitHub.Repositories }, tell: tellRepositories},
		{name: "forges", read: func(s *serverState) any { return s.config.Forges }, tell: tellForges},
		{read: func(s *serverState) any { return forgejoIssues(s.config) }, restarts: restartForgejoIssues},
		{name: "projects", read: func(s *serverState) any { return s.config.Projects }, tell: tellProjects},
		{name: "github.app", read: func(s *serverState) any { return appKey{s.config.GitHub.App, s.appKeyHash} }, tell: tellGitHubApp, restarts: restartGitHubIssues},
	}},
	{name: "linear", on: func(s *serverState) bool { return s.config.Linear.Enabled() }, restarts: restartLinear, fields: []field{
		{name: "app_user_id", read: func(s *serverState) any { return s.config.Linear.AppUserID }},
		{name: "allowed_users", read: func(s *serverState) any { return listed(s.config.Linear.AllowedUsers) }},
		{name: "pipeline", read: func(s *serverState) any { return s.config.Linear.EffectivePipeline() }},
		{read: func(s *serverState) any { return pipelineOr(s.config, s.config.Linear.EffectivePipeline()) }},
		{name: "projects", read: func(s *serverState) any { return fmt.Sprint(s.config.Linear.Projects) }},
		{name: "teams", read: func(s *serverState) any { return fmt.Sprint(s.config.Linear.Teams) }},
		{name: "max_jobs_per_hour", read: func(s *serverState) any { return s.config.Linear.MaxJobsPerHour }},
		{name: "poll_interval", read: func(s *serverState) any { return s.config.Linear.Poll }},
		{name: "credentials", read: func(s *serverState) any {
			return [...]string{s.config.Linear.ClientID, s.config.Linear.ClientSecret, s.config.Linear.Token}
		}},
	}},
	{name: "github_issues", on: func(s *serverState) bool { return s.config.GitHubIssues.Enabled() }, restarts: restartGitHubIssues, fields: []field{
		{name: "label", read: func(s *serverState) any { return s.config.GitHubIssues.EffectiveLabel() }},
		{name: "in_progress_label", read: func(s *serverState) any { return s.config.GitHubIssues.InProgressLabel }},
		{name: "allowed_apps", read: func(s *serverState) any { return listed(s.config.GitHubIssues.AllowedApps) }},
		{name: "repositories", read: func(s *serverState) any { return listed(s.config.GitHubIssues.Repositories) }},
		{read: func(s *serverState) any {
			if own := s.config.GitHubIssues.Repositories; len(own) > 0 {
				return listed(own)
			}
			return listed(s.config.GitHub.Repositories)
		}},
		{name: "pipeline", read: func(s *serverState) any { return s.config.GitHubIssues.EffectivePipeline() }},
		{read: func(s *serverState) any { return pipelineOr(s.config, s.config.GitHubIssues.EffectivePipeline()) }},
		{name: "poll_seconds", read: func(s *serverState) any { return s.config.GitHubIssues.PollInterval() }},
		{name: "max_jobs_per_hour", read: func(s *serverState) any { return s.config.GitHubIssues.EffectiveMaxJobsPerHour() }},
		{name: "token", read: func(s *serverState) any { return s.config.GitHubIssues.Token }},
	}},
}

func compare(prev, next *serverState) (changed []string, restarts pollers) {
	changed = []string{}
	for _, part := range liveSections {
		if part.on != nil {
			before, after := part.on(prev), part.on(next)
			if before != after {
				changed = append(changed, part.name+": "+map[bool]string{true: "enabled", false: "disabled"}[after])
				restarts |= part.restarts
			}
			if !before || !after {
				continue
			}
		}
		var names []string
		for _, each := range part.fields {
			before, after := each.read(prev), each.read(next)
			if reflect.DeepEqual(before, after) {
				continue
			}
			restarts |= part.restarts | each.restarts
			switch {
			case each.name == "":
			case part.name != "":
				names = append(names, each.name)
			case each.tell != nil:
				changed = append(changed, each.tell(each.name, prev, next)...)
			default:
				changed = append(changed, fmt.Sprintf("%s: %v -> %v", each.name, before, after))
			}
		}
		if len(names) > 0 {
			changed = append(changed, fmt.Sprintf("%s: updated (%s)", part.name, strings.Join(names, ", ")))
		}
	}
	return append(changed, diffFactory(prev.live.Factory, next.live.Factory)...), restarts
}

// restartFields point at the settings that only a restart changes.
var restartFields = []struct {
	name string
	at   func(*config.Config) any
}{
	{"server.listen", func(c *config.Config) any { return &c.Server.Listen }},
	{"server.public_url", func(c *config.Config) any { return &c.Server.PublicURL }},
	{"server.trusted_proxies", func(c *config.Config) any { return &c.Server.TrustedProxies }},
	{"server.database", func(c *config.Config) any { return &c.Server.Database }},
	{"server.tls_cert", func(c *config.Config) any { return &c.Server.TLSCert }},
	{"server.tls_key", func(c *config.Config) any { return &c.Server.TLSKey }},
	{"auth", func(c *config.Config) any { return &c.Auth }},
	{"notify.webhook", func(c *config.Config) any { return &c.Notify.Webhook }},
	{"telemetry.otlp_endpoint", func(c *config.Config) any { return &c.Telemetry.OTLPEndpoint }},
	{"telemetry.metrics_listen", func(c *config.Config) any { return &c.Telemetry.MetricsListen }},
}

// keepUntilRestart puts the running values back into next, and names the ones that differ.
func keepUntilRestart(running config.Config, next *config.Config) []string {
	var needed []string
	for _, each := range restartFields {
		old, wanted := reflect.ValueOf(each.at(&running)).Elem(), reflect.ValueOf(each.at(next)).Elem()
		if reflect.DeepEqual(old.Interface(), wanted.Interface()) {
			continue
		}
		needed = append(needed, each.name)
		wanted.Set(old)
	}
	return needed
}

func tellName(name string, _, _ *serverState) []string { return []string{name} }

func tellRepositories(name string, prev, next *serverState) []string {
	return addedAndRemoved(name, prev.config.GitHub.Repositories, next.config.GitHub.Repositories)
}

func addedAndRemoved(name string, prev, next []string) []string {
	without := func(all, others []string) []string {
		rest := slices.DeleteFunc(slices.Clone(all), func(one string) bool { return slices.Contains(others, one) })
		slices.Sort(rest)
		return slices.Compact(rest)
	}
	var parts []string
	if added := without(next, prev); len(added) > 0 {
		parts = append(parts, "added "+strings.Join(added, ", "))
	}
	if removed := without(prev, next); len(removed) > 0 {
		parts = append(parts, "removed "+strings.Join(removed, ", "))
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{name + ": " + strings.Join(parts, "; ")}
}

type appKey struct {
	app  *config.GitHubApp
	hash [32]byte
}

func tellGitHubApp(name string, prev, next *serverState) []string {
	switch {
	case prev.config.GitHub.App == nil:
		return []string{name + ": enabled"}
	case next.config.GitHub.App == nil:
		return []string{name + ": disabled"}
	}
	return []string{name + ": updated"}
}

// A token is never shown, only named.
var forgeFields = []struct {
	name string
	read func(config.Forge) any
}{
	{"kind", func(f config.Forge) any { return f.Kind }},
	{"handle", func(f config.Forge) any { return f.Handle }},
	{"api_url", func(f config.Forge) any { return f.APIURL }},
	{"token_env", func(f config.Forge) any { return f.TokenEnv }},
	{"token", func(f config.Forge) any { return f.Token }},
	{"review_bots", func(f config.Forge) any { return listed(f.ReviewBots) }},
	{"issues", func(f config.Forge) any { return f.Issues }},
}

func tellForges(name string, prev, next *serverState) []string {
	byHost := func(s *serverState) (hosts map[string]config.Forge, repositories []string) {
		hosts = map[string]config.Forge{}
		for _, entry := range s.config.Forges {
			hosts[entry.Host] = entry
			repositories = append(repositories, entry.Repositories...)
		}
		return hosts, repositories
	}
	before, had := byHost(prev)
	after, has := byHost(next)
	changed := addedAndRemoved(name, slices.Collect(maps.Keys(before)), slices.Collect(maps.Keys(after)))
	for _, host := range slices.Sorted(maps.Keys(after)) {
		old, both := before[host]
		if !both {
			continue
		}
		var names []string
		for _, each := range forgeFields {
			if !reflect.DeepEqual(each.read(old), each.read(after[host])) {
				names = append(names, each.name)
			}
		}
		if len(names) > 0 {
			changed = append(changed, fmt.Sprintf("%s: changed %s (%s)", name, host, strings.Join(names, ", ")))
		}
	}
	return append(changed, addedAndRemoved(name+".repositories", had, has)...)
}

type forgejoPoller struct {
	forge    config.Forge
	pipeline string
}

func forgejoIssues(cfg config.Config) []forgejoPoller {
	var all []forgejoPoller
	for _, entry := range cfg.Forges {
		if entry.Issues != nil {
			all = append(all, forgejoPoller{entry, forgeIssuesPipeline(cfg, *entry.Issues)})
		}
	}
	return all
}

var projectFields = []struct {
	name string
	show func(factory.ProjectSettings) string
}{
	{"max_running_jobs", func(p factory.ProjectSettings) string {
		if p.MaxRunningJobs == nil {
			return "none"
		}
		return fmt.Sprint(*p.MaxRunningJobs)
	}},
	{"home", func(p factory.ProjectSettings) string { return cmp.Or(p.Home, "none") }},
	{"auto_merge", func(p factory.ProjectSettings) string { return fmt.Sprint(p.AutoMerge) }},
	{"daily_budget", func(p factory.ProjectSettings) string { return p.DailyBudget.String() }},
}

func tellProjects(name string, prev, next *serverState) []string {
	var changed []string
	for _, repository := range sortedUnionKeys(prev.config.Projects, next.config.Projects) {
		for _, each := range projectFields {
			before, after := each.show(prev.config.Projects[repository]), each.show(next.config.Projects[repository])
			if before != after {
				changed = append(changed, fmt.Sprintf("%s.%s.%s: %s -> %s", name, repository, each.name, before, after))
			}
		}
	}
	return changed
}

func listed(names []string) string {
	return cmp.Or(strings.Join(names, ", "), "none")
}

func pipelineOr(cfg config.Config, own string) string {
	return cmp.Or(own, cfg.Server.EffectiveDefaultPipeline())
}

func queueDeadline(server config.Server) string {
	if server.QueueDeadline() == 0 {
		return "none"
	}
	return server.QueueDeadline().String()
}
