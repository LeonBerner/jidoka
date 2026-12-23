package controlplane

import (
	"net/http"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
)

func TestReloadNamesChangedTrackerCredentialsAndNeverPrintsThem(t *testing.T) {
	t.Setenv(config.LinearClientIDEnv, "")
	t.Setenv(config.LinearClientSecretEnv, "")
	t.Setenv(config.LinearTokenEnv, "first-linear-token")
	t.Setenv(config.GitHubTokenEnv, "first-github-token")
	rf := newReloadFixture(t)
	rf.writeConfig(t, "linear:\n  app_user_id: app-1\n  allowed_users: [user-1]\n  teams:\n    ENG: owner/alpha\n", "github_issues:\n  label: bot-work\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("reload failed: %d %q", status, errMsg)
	}
	for _, step := range []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing", nil, []string{}},
		{"the Linear token", map[string]string{config.LinearTokenEnv: "second-linear-token"}, []string{"linear: updated (credentials)"}},
		{"client credentials in place of the token", map[string]string{config.LinearClientIDEnv: "linear-client-id", config.LinearClientSecretEnv: "first-linear-secret"}, []string{"linear: updated (credentials)"}},
		{"the client secret", map[string]string{config.LinearClientSecretEnv: "second-linear-secret"}, []string{"linear: updated (credentials)"}},
		{"the GitHub token", map[string]string{config.GitHubTokenEnv: "second-github-token"}, []string{"github_issues: updated (token)"}},
	} {
		for name, value := range step.env {
			t.Setenv(name, value)
		}
		before := rf.server.state()
		status, res, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusOK {
			t.Fatalf("%s: reload failed: %d %q", step.name, status, errMsg)
		}
		if !slices.Equal(res.Changed, step.want) {
			t.Errorf("%s: changed = %q, want %q", step.name, res.Changed, step.want)
		}
		after := rf.server.state()
		restarted := before.linear != after.linear || before.githubIssues != after.githubIssues
		if reported := len(res.Changed) > 0; restarted != reported {
			t.Errorf("%s: a poller restarted = %v, but the reload reported a change = %v", step.name, restarted, reported)
		}
	}
}
