package controlplane

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/sources"
)

func TestReloadAppliesForgejoIssueSettingsLive(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "forgejo-token")
	rf := newReloadFixture(t)
	write := func(issues string) {
		rf.writeConfig(t, `forges:
  - host: forgejo.test
    kind: forgejo
    handle: jidoka
    repositories: [owner/app, owner/site]
    api_url: https://forgejo.test/api/v1
    token_env: FORGEJO_TOKEN
`+issues)
	}
	reload := func() ReloadResult {
		t.Helper()
		status, result, message := rf.postReload(t, rf.token)
		if status != http.StatusOK {
			t.Fatalf("reload = %d %q", status, message)
		}
		return result
	}

	write("")
	reload()
	if pollers := rf.server.state().forgejoIssues; len(pollers) != 0 {
		t.Fatalf("pollers with no issues block = %+v", pollers)
	}

	write("    issues:\n      repositories: [owner/site]\n      poll_seconds: 15\n")
	reload()
	pollers := rf.server.state().forgejoIssues
	if len(pollers) != 1 {
		t.Fatalf("pollers = %+v", pollers)
	}
	on := pollers[0]
	if on.Tracker.Name() != "forgejo" || on.Tracker.Scope() != "forgejo.test" || on.Interval != 15*time.Second || on.MaxJobsPerHour != 10 ||
		on.Rules.DefaultPipeline != "default" || !slices.Equal(on.Rules.Repositories, []string{"forgejo.test/owner/site"}) || on.Senders != (sources.ForgeSenders{Access: rf.server.access, Host: "forgejo.test"}) {
		t.Fatalf("poller = %+v, rules = %+v", on, on.Rules)
	}

	if reload(); rf.server.state().forgejoIssues[0] != on {
		t.Fatal("a reload with no change replaced the poller")
	}

	write("    issues:\n      label: agent\n      repositories: [owner/site]\n      poll_seconds: 15\n")
	result := reload()
	if !slices.Contains(result.Changed, "forges: changed forgejo.test (issues)") {
		t.Fatalf("changed = %q", result.Changed)
	}
	changed := rf.server.state().forgejoIssues
	if len(changed) != 1 || changed[0] == on {
		t.Fatalf("pollers after a change = %+v", changed)
	}

	write("    issues:\n      pipeline: missing\n")
	if status, _, message := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(message, `forges[0].issues.pipeline "missing" is not in the factory`) {
		t.Fatalf("reload with an unknown pipeline = %d %q", status, message)
	}
	if rf.server.state().forgejoIssues[0] != changed[0] {
		t.Fatal("a failed reload replaced the poller")
	}

	write("")
	reload()
	if pollers := rf.server.state().forgejoIssues; len(pollers) != 0 {
		t.Fatalf("pollers after removing the issues block = %+v", pollers)
	}
}
