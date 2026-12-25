package controlplane

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
)

var errReloadInvalid = errors.New("invalid reload")

type ReloadResult struct {
	Changed        []string
	RestartNeeded  []string
	FactoryWarning string
}

func invalidReload(err error) error {
	return fmt.Errorf("%w: %w", errReloadInvalid, err)
}

// If anything in the new config or factory is invalid, nothing changes.
func (s *Server) Reload(ctx context.Context) (ReloadResult, error) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()

	prev := s.state()
	if prev.config.Path() == "" {
		return ReloadResult{}, invalidReload(errors.New("control plane was not started from a configuration file"))
	}

	nextConfig, err := config.LoadConfig(prev.config.Path())
	if err != nil {
		return ReloadResult{}, invalidReload(err)
	}
	if nextConfig.GitHub.Handle == "" {
		return ReloadResult{}, invalidReload(errors.New("github.handle is required"))
	}

	restartNeeded := keepUntilRestart(prev.config, &nextConfig)
	nextFactory, err := factory.LoadFor(nextConfig.Server.Factory, nextConfig)
	if err != nil {
		return ReloadResult{}, invalidReload(fmt.Errorf("load factory: %w", err))
	}

	next, err := s.states.make(ctx, nextConfig, nextFactory)
	if err != nil {
		return ReloadResult{}, invalidReload(err)
	}
	changed, restarts := compare(prev, next)
	// A poller that nothing changed runs on.
	if restarts&restartLinear == 0 {
		next.linear = prev.linear
	}
	if restarts&restartGitHubIssues == 0 {
		next.githubIssues = prev.githubIssues
	}
	if restarts&restartForgejoIssues == 0 {
		next.forgejoIssues = prev.forgejoIssues
	}
	s.current.set(next)
	s.githubCache.clear()
	for restarted, changed := range map[pollers]chan struct{}{
		restartLinear:        s.linearChanged,
		restartGitHubIssues:  s.githubIssuesChanged,
		restartForgejoIssues: s.forgejoIssuesChanged,
	} {
		if restarts&restarted != 0 {
			notify(changed)
		}
	}

	warning := factory.WarningLine(nextFactory.Updates)
	if warning != "" {
		fmt.Fprintf(s.log, "jidoka: warning: %s\n", warning)
	}

	return ReloadResult{
		Changed:        changed,
		RestartNeeded:  restartNeeded,
		FactoryWarning: warning,
	}, nil
}

func diffFactory(prev, next *factory.Factory) []string {
	var changed []string
	if prev == nil {
		prev = &factory.Factory{}
	}
	if next == nil {
		next = &factory.Factory{}
	}

	for _, name := range sortedUnionKeys(prev.Pipelines, next.Pipelines) {
		oldPipeline, hadOld := prev.Pipelines[name]
		newPipeline, hasNew := next.Pipelines[name]
		switch {
		case !hadOld && hasNew:
			changed = append(changed, "pipeline added: "+name)
		case hadOld && !hasNew:
			changed = append(changed, "pipeline removed: "+name)
		case !oldPipeline.Equal(newPipeline):
			changed = append(changed, "pipeline updated: "+name)
		}
	}

	for _, name := range sortedUnionKeys(prev.Agents, next.Agents) {
		oldAgent, hadOld := prev.Agents[name]
		newAgent, hasNew := next.Agents[name]
		fileKey := "agents/" + name + ".md"
		switch {
		case !hadOld && hasNew:
			changed = append(changed, "agent added: "+name)
		case hadOld && !hasNew:
			changed = append(changed, "agent removed: "+name)
		case !reflect.DeepEqual(oldAgent, newAgent) || prev.Files[fileKey] != next.Files[fileKey]:
			changed = append(changed, "agent updated: "+name)
		}
	}

	for _, kind := range []struct {
		label      string
		prev, next map[string]string
	}{
		{"prompt", filterPrefix(prev.Files, "prompts/"), filterPrefix(next.Files, "prompts/")},
		{"script", filterPrefix(prev.Files, "scripts/"), filterPrefix(next.Files, "scripts/")},
		{"skill file", filterPrefix(prev.Files, "skills/"), filterPrefix(next.Files, "skills/")},
		{"project overlay file", filterPrefix(prev.Sources, "projects/"), filterPrefix(next.Sources, "projects/")},
	} {
		for _, name := range sortedUnionKeys(kind.prev, kind.next) {
			oldBody, hadOld := kind.prev[name]
			newBody, hasNew := kind.next[name]
			switch {
			case !hadOld && hasNew:
				changed = append(changed, kind.label+" added: "+name)
			case hadOld && !hasNew:
				changed = append(changed, kind.label+" removed: "+name)
			case oldBody != newBody:
				changed = append(changed, kind.label+" updated: "+name)
			}
		}
	}

	if !reflect.DeepEqual(prev.Prices, next.Prices) {
		changed = append(changed, "prices updated")
	}

	prevAutomations := indexAutomations(prev.Automations)
	nextAutomations := indexAutomations(next.Automations)
	for _, name := range sortedUnionKeys(prevAutomations, nextAutomations) {
		oldAuto, hadOld := prevAutomations[name]
		newAuto, hasNew := nextAutomations[name]
		switch {
		case !hadOld && hasNew:
			changed = append(changed, "automation added: "+name)
		case hadOld && !hasNew:
			changed = append(changed, "automation removed: "+name)
		case !automationsEqual(oldAuto, newAuto):
			changed = append(changed, "automation updated: "+name)
		}
	}

	return changed
}

func automationsEqual(a, b factory.Automation) bool {
	if a.Name != b.Name || a.Repo != b.Repo || a.Pipeline != b.Pipeline || a.Override != b.Override || a.Prompt != b.Prompt || !slices.Equal(a.RunsOn, b.RunsOn) || !maps.Equal(a.Vars, b.Vars) {
		return false
	}
	if !runnerv1.BudgetsEqual(a.Budget, b.Budget) || !runnerv1.BudgetsEqual(a.DailyBudget, b.DailyBudget) {
		return false
	}
	if (a.Cron == nil) != (b.Cron == nil) {
		return false
	}
	if a.Cron == nil {
		return true
	}
	return a.Cron.Expression() == b.Cron.Expression() && a.Cron.Timezone() == b.Cron.Timezone()
}

func indexAutomations(list []factory.Automation) map[string]factory.Automation {
	indexed := make(map[string]factory.Automation, len(list))
	for _, item := range list {
		indexed[item.Name] = item
	}
	return indexed
}

func filterPrefix(files map[string]string, prefix string) map[string]string {
	filtered := map[string]string{}
	for path, body := range files {
		if name, ok := strings.CutPrefix(path, prefix); ok {
			filtered[name] = body
		}
	}
	return filtered
}

func sortedUnionKeys[V any](a, b map[string]V) []string {
	seen := make(map[string]bool, len(a)+len(b))
	for key := range a {
		seen[key] = true
	}
	for key := range b {
		seen[key] = true
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
